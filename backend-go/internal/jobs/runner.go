package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

// Runner drives jobs from the database to the Telegram worker and mirrors
// progress back into SQLite.
//
// Forwarding is network bound, so a single job at a time leaves every core but
// the ones servicing sockets idle. The runner therefore keeps several jobs in
// flight at once, up to one per core (bounded), and never runs two jobs that
// share an account: Telegram flood limits and the single Telethon client are
// per account.
type Runner struct {
	db        *store.DB
	worker    *tgworker.Client
	log       *slog.Logger
	pollEvery time.Duration
	maxPerMin int
	maxJobs   int

	mu      sync.Mutex
	running map[int64]context.CancelFunc
	wake    chan struct{}
}

// NewRunner builds a runner. maxPerMinute of 0 disables the worker-side budget.
func NewRunner(db *store.DB, worker *tgworker.Client, logger *slog.Logger, maxPerMinute int) *Runner {
	maxJobs := runtime.NumCPU()
	if maxJobs < 2 {
		maxJobs = 2
	}
	if maxJobs > 8 {
		maxJobs = 8
	}
	// DEVYN_MAX_JOBS tunes how many accounts forward at the same time.
	if raw := os.Getenv("DEVYN_MAX_JOBS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 64 {
			maxJobs = n
		}
	}
	return &Runner{
		db:        db,
		worker:    worker,
		log:       logger,
		pollEvery: 1200 * time.Millisecond,
		maxPerMin: maxPerMinute,
		maxJobs:   maxJobs,
		running:   make(map[int64]context.CancelFunc),
		wake:      make(chan struct{}, 1),
	}
}

// Notify wakes the runner so a fresh job starts without waiting a full tick.
func (r *Runner) Notify() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run loops until ctx is canceled.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			r.stopAll()
			return
		case <-ticker.C:
		case <-r.wake:
		}
		if err := r.tick(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.log.Error("job runner tick failed", "error", err)
		}
	}
}

func (r *Runner) tick(ctx context.Context) error {
	active := r.ActiveJobs()
	if len(active) >= r.maxJobs {
		return nil
	}
	jobs, err := r.db.PendingJobs(ctx, pendingScan(len(active), r.maxJobs))
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return nil
	}
	busy := make(map[int64]bool, len(active))
	for _, id := range active {
		if job, err := r.db.GetJob(ctx, id); err == nil {
			busy[job.AccountID] = true
		}
	}
	scheduled := len(active)
	for _, job := range jobs {
		if scheduled >= r.maxJobs {
			return nil
		}
		// One job per account keeps the worker's single client and its flood
		// budget coherent; the next job for that account waits its turn.
		if busy[job.AccountID] {
			continue
		}
		jobCtx, ok := r.reserve(job.ID, ctx)
		if !ok {
			continue
		}
		busy[job.AccountID] = true
		scheduled++
		go r.process(jobCtx, job)
	}
	return nil
}

// pendingScan over-fetches pending jobs so several accounts can be matched
// even when the oldest pending jobs all belong to one busy account.
func pendingScan(active, maxJobs int) int {
	n := (maxJobs - active) * 4
	if n < 8 {
		n = 8
	}
	if n > 100 {
		n = 100
	}
	return n
}

// reserve claims a job id for this process before its goroutine starts, so the
// next tick cannot launch the same job twice while it is still marked pending
// in SQLite.
func (r *Runner) reserve(jobID int64, ctx context.Context) (context.Context, bool) {
	jobCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.running[jobID]; taken {
		cancel()
		return nil, false
	}
	if len(r.running) >= r.maxJobs {
		cancel()
		return nil, false
	}
	r.running[jobID] = cancel
	return jobCtx, true
}

// Active returns the id of one job being processed, or 0.
func (r *Runner) Active() int64 {
	ids := r.ActiveJobs()
	if len(ids) == 0 {
		return 0
	}
	return ids[0]
}

// ActiveJobs returns the ids of every job currently being processed.
func (r *Runner) ActiveJobs() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]int64, 0, len(r.running))
	for id := range r.running {
		ids = append(ids, id)
	}
	return ids
}

func (r *Runner) stopAll() {
	r.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(r.running))
	for _, cancel := range r.running {
		cancels = append(cancels, cancel)
	}
	r.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// Cancel aborts a job if it is currently running.
func (r *Runner) Cancel(jobID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cancel, ok := r.running[jobID]
	if !ok {
		return false
	}
	cancel()
	return true
}

func (r *Runner) process(jobCtx context.Context, job store.Job) {
	defer func() {
		r.mu.Lock()
		if cancel, ok := r.running[job.ID]; ok {
			cancel()
			delete(r.running, job.ID)
		}
		r.mu.Unlock()
		r.Notify()
	}()

	targets := make([]string, 0, len(job.Targets))
	for _, t := range job.Targets {
		targets = append(targets, t.Target)
	}

	var account store.Account
	accounts, err := r.db.ListAccounts(jobCtx)
	if err == nil {
		for _, a := range accounts {
			if a.ID == job.AccountID {
				account = a
				break
			}
		}
		if account.ID == 0 && len(accounts) > 0 {
			account = accounts[0]
		}
	}
	if account.SessionID == "" {
		r.fail(jobCtx, job, "Chưa có tài khoản Telegram đã đăng nhập")
		return
	}

	req := tgworker.ForwardRequest{
		JobID:      fmt.Sprintf("devyn-%d", job.ID),
		SessionID:  account.SessionID,
		Source:     job.Source,
		FetchLast:  job.FetchLast,
		MessageIDs: job.MessageIDs,
		Targets:    targets,
		Join:       job.Options.JoinTargets,
		DropAuthor: job.Options.DropAuthor,
		Silent:     job.Options.Silent,
		StopOnErr:  job.Options.StopOnError,
		DelayMs:    job.Options.DelaySecs * 1000,
		MaxPerMin:  r.maxPerMin,
	}

	if err := r.db.MarkJobRunning(jobCtx, job.ID, req.JobID); err != nil {
		r.log.Error("cannot mark job running", "job", job.ID, "error", err)
		return
	}
	r.db.Log(jobCtx, "info", "job", fmt.Sprintf("Bắt đầu tác vụ #%d", job.ID), map[string]any{
		"source": job.Source, "targets": len(targets),
	})

	start, err := r.worker.StartForward(jobCtx, req)
	if err != nil {
		var apiErr *tgworker.Error
		msg := err.Error()
		if errors.As(err, &apiErr) && apiErr.Code == "unauthorized" {
			_ = r.db.UpdateAccountAuth(context.Background(), account.ID, account.SessionID, "offline", account.Username, account.TGUserID, msg)
		}
		r.fail(jobCtx, job, msg)
		return
	}

	lastDone, lastFailed := 0, 0
	for {
		if jobCtx.Err() != nil {
			_ = r.worker.CancelForward(context.Background(), req.JobID)
			_ = r.db.MarkJobFinished(context.Background(), job.ID, store.JobCanceled, "đã hủy")
			r.db.Log(context.Background(), "warn", "job", fmt.Sprintf("Đã hủy tác vụ #%d", job.ID), nil)
			return
		}

		if start.Done != lastDone || start.Failed != lastFailed || start.Status != "" {
			lastDone, lastFailed = start.Done, start.Failed
			_ = r.db.SetJobProgress(jobCtx, job.ID, start.Done, start.Failed)
			for _, t := range start.Targets {
				_ = r.db.UpdateTarget(jobCtx, job.ID, t.Target, t.Status, t.Error, t.Forwarded)
			}
		}

		switch start.Status {
		case "completed", "failed", "canceled":
			status := store.JobCompleted
			if start.Status == "failed" {
				status = store.JobFailed
			} else if start.Status == "canceled" {
				status = store.JobCanceled
			}
			_ = r.db.MarkJobFinished(context.Background(), job.ID, status, "")
			level := "info"
			if status != store.JobCompleted {
				level = "warn"
			}
			r.db.Log(context.Background(), level, "job",
				fmt.Sprintf("Tác vụ #%d kết thúc: %s (%d/%d)", job.ID, status, start.Done, len(targets)), nil)
			return
		}

		select {
		case <-jobCtx.Done():
		case <-time.After(r.pollEvery):
		}

		next, err := r.worker.ForwardStatus(jobCtx, req.JobID)
		if err != nil {
			if jobCtx.Err() != nil {
				continue
			}
			var apiErr *tgworker.Error
			if errors.As(err, &apiErr) && apiErr.Unreachable() {
				r.fail(jobCtx, job, "Mất kết nối tới telegram worker")
				return
			}
			r.log.Warn("worker status poll failed", "job", job.ID, "error", err)
			continue
		}
		start = next
	}
}

func (r *Runner) fail(ctx context.Context, job store.Job, message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "lỗi không xác định"
	}
	_ = r.db.MarkJobFinished(context.Background(), job.ID, store.JobFailed, message)
	r.db.Log(context.Background(), "error", "job", fmt.Sprintf("Tác vụ #%d thất bại", job.ID), map[string]any{"error": message})
	r.log.Warn("job failed", "job", job.ID, "error", message)
}
