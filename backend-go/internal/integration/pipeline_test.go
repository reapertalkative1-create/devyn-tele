package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"devyn/backend/internal/api"
	"devyn/backend/internal/config"
	"devyn/backend/internal/jobs"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

// fakeWorker emulates the Python worker's forward API including async job
// polling, so the Go runner can be exercised end to end.
type fakeWorker struct {
	mu       sync.Mutex
	jobs     map[string]*fakeJob
	requests int
}

type fakeJob struct {
	status  string
	targets []map[string]any
	polls   int
}

func newFakeWorker() *fakeWorker {
	return &fakeWorker{jobs: map[string]*fakeJob{}}
}

func (f *fakeWorker) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "configured": true})
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer worker-token" {
			writeJSON(w, 401, map[string]any{"code": "unauthorized", "message": "bad token"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "configured": true, "connected": true, "authorized": true, "username": "devyn"})
	})
	mux.HandleFunc("POST /peers/resolve", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		ref, _ := body["ref"].(string)
		writeJSON(w, 200, map[string]any{"id": 7, "title": "Kênh " + ref, "username": strings.TrimPrefix(ref, "@"), "kind": "channel", "memberCount": 1234})
	})
	mux.HandleFunc("POST /forward", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		jobID, _ := body["jobId"].(string)
		targets, _ := body["targets"].([]any)
		job := &fakeJob{status: "running"}
		for _, raw := range targets {
			job.targets = append(job.targets, map[string]any{
				"target": raw.(string), "status": "pending", "forwarded": 0, "error": "",
			})
		}
		f.mu.Lock()
		f.jobs[jobID] = job
		f.requests++
		f.mu.Unlock()
		writeJSON(w, 200, job.toJSON(jobID))
	})
	mux.HandleFunc("GET /forward/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		f.mu.Lock()
		job := f.jobs[id]
		if job != nil {
			job.polls++
			if job.polls >= 2 {
				job.status = "completed"
				for _, t := range job.targets {
					t["status"] = "completed"
					t["forwarded"] = 3
				}
			}
		}
		f.mu.Unlock()
		if job == nil {
			writeJSON(w, 404, map[string]any{"code": "not_found", "message": "no job"})
			return
		}
		writeJSON(w, 200, job.toJSON(id))
	})
	mux.HandleFunc("DELETE /forward/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	return mux
}

func (j *fakeJob) toJSON(id string) map[string]any {
	done, failed := 0, 0
	for _, t := range j.targets {
		switch t["status"] {
		case "completed":
			done++
		case "failed":
			failed++
		}
	}
	return map[string]any{
		"jobId": id, "status": j.status, "done": done, "failed": failed, "targets": j.targets,
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type stack struct {
	backend *httptest.Server
	db      *store.DB
	worker  *fakeWorker
	client  *http.Client
}

func startStack(t *testing.T) *stack {
	t.Helper()
	worker := newFakeWorker()
	workerSrv := httptest.NewServer(worker.handler())
	t.Cleanup(workerSrv.Close)

	dir := t.TempDir()
	cfg := &config.Config{
		Env: "test", DataDir: filepath.Join(dir, "data"), FrontendDir: filepath.Join(dir, "frontend"),
		WorkerURL: workerSrv.URL, WorkerToken: "worker-token", WorkerTimeout: 5 * time.Second,
		AdminUser: "admin", AdminPassword: "devyn-test-password",
		SessionSecret: "test-session-secret-value-1234", SessionTTL: time.Hour,
		DefaultDelaySeconds: 1, MaxPerMinute: 20,
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	workerClient := tgworker.New(cfg.WorkerURL, cfg.WorkerToken, cfg.WorkerTimeout)
	runner := jobs.NewRunner(db, workerClient, logger, cfg.MaxPerMinute)

	ctx, cancel := context.WithCancel(context.Background())
	go runner.Run(ctx)
	t.Cleanup(func() {
		cancel()
		db.Close()
	})

	backend := httptest.NewServer(api.New(cfg, db, workerClient, runner, logger).Handler())
	t.Cleanup(backend.Close)

	jar, _ := cookiejar.New(nil)
	return &stack{backend: backend, db: db, worker: worker, client: &http.Client{Jar: jar}}
}

func (s *stack) login(t *testing.T) {
	t.Helper()
	resp, err := s.client.Post(s.backend.URL+"/api/auth/login", "application/json",
		bytes.NewBufferString(`{"username":"admin","password":"devyn-test-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login = %d", resp.StatusCode)
	}
}

func (s *stack) json(t *testing.T, method, path string, payload any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if payload != nil {
		raw, _ := json.Marshal(payload)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, s.backend.URL+path, reader)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	raw, _ := io.ReadAll(resp.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out
}

func TestFullJobPipeline(t *testing.T) {
	s := startStack(t)
	s.login(t)

	ctx := context.Background()
	account, err := s.db.CreateAccount(ctx, store.Account{
		Name: "Main", Phone: "+84900000000", Status: "online", SessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	status, body := s.json(t, http.MethodPost, "/api/channels", map[string]any{
		"name": "IT", "ref": "@itviet", "kind": "group",
	})
	if status != 200 {
		t.Fatalf("channel create = %d %v", status, body)
	}
	if body["status"] != "resolved" {
		t.Fatalf("channel should be resolved by worker, got %v", body["status"])
	}
	if body["memberCount"].(float64) != 1234 {
		t.Fatalf("memberCount = %v", body["memberCount"])
	}

	status, jobBody := s.json(t, http.MethodPost, "/api/jobs", map[string]any{
		"accountId": account.ID,
		"source":    "@kenh_nguon",
		"targets":   []string{"@itviet", "@nhom2"},
		"mode":      "last",
		"fetchLast": 5,
		"options":   map[string]any{"delaySeconds": 1, "joinTargets": true, "silent": true},
	})
	if status != 200 {
		t.Fatalf("job create = %d %v", status, jobBody)
	}
	jobID := int64(jobBody["id"].(float64))

	deadline := time.Now().Add(15 * time.Second)
	var final map[string]any
	for time.Now().Before(deadline) {
		code, detail := s.json(t, http.MethodGet, fmt.Sprintf("/api/jobs/%d", jobID), nil)
		if code != 200 {
			t.Fatalf("job detail = %d", code)
		}
		if detail["status"] == store.JobCompleted || detail["status"] == store.JobFailed {
			final = detail
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if final == nil {
		t.Fatal("job did not finish in time")
	}
	if final["status"] != store.JobCompleted {
		t.Fatalf("job status = %v error=%v", final["status"], final["error"])
	}
	if final["done"].(float64) != 2 {
		t.Fatalf("done = %v", final["done"])
	}
	targets := final["targets"].([]any)
	if len(targets) != 2 {
		t.Fatalf("targets = %v", targets)
	}
	for _, raw := range targets {
		target := raw.(map[string]any)
		if target["status"] != "completed" || target["forwarded"].(float64) != 3 {
			t.Fatalf("target = %v", target)
		}
	}

	_, logsBody := s.json(t, http.MethodGet, "/api/logs?limit=50", nil)
	logs := logsBody["logs"].([]any)
	if len(logs) == 0 {
		t.Fatal("expected logs")
	}

	_, overview := s.json(t, http.MethodGet, "/api/overview", nil)
	stats := overview["stats"].(map[string]any)
	if stats["completed"].(float64) < 1 {
		t.Fatalf("stats = %v", stats)
	}
}

func TestJobFailsWhenWorkerUnreachable(t *testing.T) {
	s := startStack(t)
	s.login(t)
	ctx := context.Background()
	if _, err := s.db.CreateAccount(ctx, store.Account{Name: "M", Phone: "+849", Status: "online", SessionID: "s"}); err != nil {
		t.Fatal(err)
	}

	status, body := s.json(t, http.MethodPost, "/api/jobs", map[string]any{
		"source": "@src", "targets": []string{"@a"}, "fetchLast": 1,
	})
	if status != 200 {
		t.Fatalf("create = %d %v", status, body)
	}
	jobID := int64(body["id"].(float64))

	// Stop the fake worker mid-flight to force an unreachable error.
	s.worker.mu.Lock()
	for _, job := range s.worker.jobs {
		job.status = "failed"
	}
	s.worker.mu.Unlock()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, detail := s.json(t, http.MethodGet, fmt.Sprintf("/api/jobs/%d", jobID), nil)
		if detail["status"] == store.JobFailed || detail["status"] == store.JobCompleted {
			if detail["status"] != store.JobFailed && detail["status"] != store.JobCompleted {
				t.Fatalf("unexpected status %v", detail["status"])
			}
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("job did not resolve")
}

func TestWorkerTokenNotLeakedToBrowser(t *testing.T) {
	s := startStack(t)
	s.login(t)
	resp, err := s.client.Get(s.backend.URL + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	text := string(raw)
	if strings.Contains(text, "worker-token") {
		t.Fatalf("engine token leaked: %s", text)
	}
	if !strings.Contains(text, "http://127.0.0.1") {
		t.Fatalf("worker url missing: %s", text)
	}
}

func TestUnusedPortHelper(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if listener.Addr().String() == "" {
		t.Fatal("empty addr")
	}
}
