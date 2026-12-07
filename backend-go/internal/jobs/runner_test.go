package jobs_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"devyn/backend/internal/jobs"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

// countWorker is a fake Telegram worker that reports how many forward jobs it
// is running at the same time, then completes each job after a short delay.
type countWorker struct {
	mu        sync.Mutex
	jobs      map[string]string
	started   int32
	peak      int32
	accounts  map[string]string
	releaseAt time.Time
}

func newCountWorker() *countWorker {
	return &countWorker{jobs: map[string]string{}, accounts: map[string]string{}}
}

func (w *countWorker) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /forward", func(rw http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		jobID, _ := body["jobId"].(string)
		session, _ := body["sessionId"].(string)
		w.mu.Lock()
		w.jobs[jobID] = session
		w.accounts[session] = jobID
		active := len(w.jobs)
		if int32(active) > w.peak {
			w.peak = int32(active)
			atomic.StoreInt32(&w.started, int32(active))
		}
		w.mu.Unlock()
		writeJSON(rw, http.StatusOK, map[string]any{
			"jobId": jobID, "status": "running", "done": 0, "failed": 0,
			"targets": []map[string]any{{"target": "@a", "status": "pending"}},
		})
	})
	mux.HandleFunc("GET /forward/{id}", func(rw http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		w.mu.Lock()
		_, ok := w.jobs[id]
		if ok && time.Since(w.releaseAt) > 0 {
			delete(w.jobs, id)
		}
		w.mu.Unlock()
		if !ok {
			writeJSON(rw, http.StatusOK, map[string]any{
				"jobId": id, "status": "completed", "done": 1, "failed": 0,
				"targets": []map[string]any{{"target": "@a", "status": "completed", "forwarded": 1}},
			})
			return
		}
		writeJSON(rw, http.StatusOK, map[string]any{
			"jobId": id, "status": "running", "done": 0, "failed": 0,
			"targets": []map[string]any{{"target": "@a", "status": "pending"}},
		})
	})
	mux.HandleFunc("DELETE /forward/{id}", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, http.StatusOK, map[string]any{"ok": true})
	})
	return mux
}

func (w *countWorker) peakConcurrent() int {
	return int(atomic.LoadInt32(&w.started))
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func newRunner(t *testing.T) (*store.DB, *jobs.Runner, *countWorker) {
	t.Helper()
	worker := newCountWorker()
	worker.releaseAt = time.Now().Add(1500 * time.Millisecond)
	srv := httptest.NewServer(worker.handler())
	t.Cleanup(srv.Close)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgworker.New(srv.URL, "", 5*time.Second)
	runner := jobs.NewRunner(db, client, logger, 60)
	return db, runner, worker
}

func TestRunnerRunsSeparateAccountsInParallel(t *testing.T) {
	db, runner, worker := newRunner(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go runner.Run(ctx)

	first, err := db.CreateAccount(ctx, store.Account{Name: "A", SessionID: "s1", Status: "online"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.CreateAccount(ctx, store.Account{Name: "B", SessionID: "s2", Status: "online"})
	if err != nil {
		t.Fatal(err)
	}

	for _, acc := range []store.Account{first, second} {
		if _, err := db.CreateJob(ctx, store.Job{
			AccountID: acc.ID, Source: "@src", Mode: "last", FetchLast: 1,
			Targets: []store.JobTarget{{Target: "@a"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	runner.Notify()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if worker.peakConcurrent() >= 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := worker.peakConcurrent(); got < 2 {
		t.Fatalf("peak concurrent jobs = %d, want 2 (jobs ran serially)", got)
	}
	if got := len(runner.ActiveJobs()); got < 2 {
		t.Fatalf("ActiveJobs = %d, want >= 2", got)
	}
}

func TestRunnerKeepsOneJobPerAccount(t *testing.T) {
	db, runner, worker := newRunner(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go runner.Run(ctx)

	acc, err := db.CreateAccount(ctx, store.Account{Name: "A", SessionID: "s1", Status: "online"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := db.CreateJob(ctx, store.Job{
			AccountID: acc.ID, Source: "@src", Mode: "last", FetchLast: 1,
			Targets: []store.JobTarget{{Target: "@a"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	runner.Notify()

	time.Sleep(3 * time.Second)
	if got := worker.peakConcurrent(); got > 1 {
		t.Fatalf("peak concurrent jobs = %d, want 1 for a single account", got)
	}
	if got := len(runner.ActiveJobs()); got > 1 {
		t.Fatalf("ActiveJobs = %d, want <= 1 for a single account", got)
	}
}

func TestRunnerCancelStopsRunningJob(t *testing.T) {
	db, runner, worker := newRunner(t)
	worker.releaseAt = time.Now().Add(time.Hour) // keep jobs running
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go runner.Run(ctx)

	acc, err := db.CreateAccount(ctx, store.Account{Name: "A", SessionID: "s1", Status: "online"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := db.CreateJob(ctx, store.Job{
		AccountID: acc.ID, Source: "@src", Mode: "last", FetchLast: 1,
		Targets: []store.JobTarget{{Target: "@a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runner.Notify()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && runner.Active() != job.ID {
		time.Sleep(50 * time.Millisecond)
	}
	if runner.Active() != job.ID {
		t.Fatalf("job %d never started (active=%d)", job.ID, runner.Active())
	}
	if !runner.Cancel(job.ID) {
		t.Fatal("Cancel returned false for a running job")
	}

	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, err := db.GetJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == store.JobCanceled || got.Status == store.JobFailed {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %d was not cancelled", job.ID)
}
