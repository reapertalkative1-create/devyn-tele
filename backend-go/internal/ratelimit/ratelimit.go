package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limiter enforces a minimum interval between operations and a rolling
// per-minute budget. It is safe for concurrent use.
type Limiter struct {
	mu        sync.Mutex
	minGap    time.Duration
	perMinute int
	last      time.Time
	window    []time.Time
	now       func() time.Time
}

// New creates a limiter. perMinute <= 0 disables the minute budget.
func New(minGap time.Duration, perMinute int) *Limiter {
	return &Limiter{minGap: minGap, perMinute: perMinute, now: time.Now}
}

// Wait blocks until the next operation is allowed or ctx is done.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		delay := l.reserve()
		if delay <= 0 {
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			l.release()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// reserve books a slot and returns how long the caller must wait. If the slot
// cannot be reserved yet it returns the remaining delay and does not record it.
func (l *Limiter) reserve() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()

	if l.minGap > 0 && !l.last.IsZero() {
		if wait := l.last.Add(l.minGap).Sub(now); wait > 0 {
			return wait
		}
	}

	if l.perMinute > 0 {
		cutoff := now.Add(-time.Minute)
		kept := l.window[:0]
		for _, t := range l.window {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		l.window = kept
		if len(l.window) >= l.perMinute {
			return l.window[0].Add(time.Minute).Sub(now)
		}
		l.window = append(l.window, now)
	}

	l.last = now
	return 0
}

// release removes the most recent booking after a canceled wait so a
// cancellation does not consume budget.
func (l *Limiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.perMinute > 0 && len(l.window) > 0 {
		l.window = l.window[:len(l.window)-1]
	}
}

// Snapshot reports the current rolling usage; useful for the dashboard.
func (l *Limiter) Snapshot() (used int, limit int, nextAllowed time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().Add(-time.Minute)
	used = 0
	for _, t := range l.window {
		if t.After(cutoff) {
			used++
		}
	}
	if l.minGap > 0 && !l.last.IsZero() {
		nextAllowed = l.last.Add(l.minGap)
	}
	return used, l.perMinute, nextAllowed
}
