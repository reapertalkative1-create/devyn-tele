package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

// Runner drives jobs from the database to the Telegram worker, one at a time,
// and mirrors progress back into SQLite.
type Runner struct {
	db       *store.DB
	worker   *tgworker.Client
	log      *slog.Logger
	pollEvery time.Duration
	maxPerMin int

	mu      sync.Mutex
	current int64
	cancel  context.CancelFunc
	wake    chan struct{}
}

// NewRunner builds a runner. maxPerMinute of 0 disables the worker-side budget.
func NewRunner(db *store.DB, worker *tgworker.Client, logger *slog.Logger, maxPerMinute int) *Runner {
	return &Runner{
		db:        db,
		worker:    worker,
		log:       logger,
		pollEvery: 1200 * time.Millisecond,
		maxPerMin: maxPerMinute,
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
			r.stopCurrent()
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
	if r.Active() != 0 {
		return nil
	}
	job, err := r.db.NextPendingJob(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	r.process(ctx, job)
	return nil
}

// Active returns the id of the job being processed, or 0.
func (r *Runner) Active() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

func (r *Runner) stopCurrent() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Cancel aborts a job if it is the one currently running.
func (r *Runner) Cancel(jobID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current != jobID || r.cancel == nil {
		return false
	}
	r.cancel()
	return true
}

func (r *Runner) process(ctx context.Context, job store.Job) {
	jobCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.current = job.ID
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		r.current = 0
		r.cancel = nil
		r.mu.Unlock()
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
