package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"devyn/backend/internal/api"
	"devyn/backend/internal/config"
	"devyn/backend/internal/jobs"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

func newServer(t *testing.T, workerURL string) (*httptest.Server, *store.DB) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		Env:                 "test",
		Addr:                "127.0.0.1:0",
		DataDir:             filepath.Join(dir, "data"),
		FrontendDir:         filepath.Join(dir, "frontend"),
		WorkerURL:           workerURL,
		WorkerToken:         "worker-token",
		WorkerTimeout:       2 * time.Second,
		AdminUser:           "admin",
		AdminPassword:       "devyn-test-password",
		SessionSecret:       "test-session-secret-value-1234",
		SessionTTL:          time.Hour,
		DefaultDelaySeconds: 4,
		MaxPerMinute:        20,
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := tgworker.New(cfg.WorkerURL, cfg.WorkerToken, cfg.WorkerTimeout)
	runner := jobs.NewRunner(db, worker, logger, cfg.MaxPerMinute)
	srv := httptest.NewServer(api.New(cfg, db, worker, runner, logger).Handler())
	t.Cleanup(func() {
		srv.Close()
		db.Close()
	})
	return srv, db
}

func login(t *testing.T, base string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	body := bytes.NewBufferString(`{"username":"admin","password":"devyn-test-password"}`)
	resp, err := client.Post(base+"/api/auth/login", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", resp.StatusCode)
	}
	return client
}

func doJSON(t *testing.T, client *http.Client, method, url string, payload any) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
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

func TestHealthIsPublic(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestProtectedRoutesNeedSession(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	for _, path := range []string{"/api/overview", "/api/accounts", "/api/channels", "/api/jobs", "/api/logs", "/api/settings"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s status = %d, want 401", path, resp.StatusCode)
		}
	}
}

func TestLoginRejectsBadPassword(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := &http.Client{}
	resp, err := client.Post(srv.URL+"/api/auth/login", "application/json",
		bytes.NewBufferString(`{"username":"admin","password":"nope"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestChannelCRUDWithoutWorker(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/channels",
		map[string]any{"name": "IT", "ref": "@itviet", "kind": "group"})
	if status != http.StatusOK {
		t.Fatalf("create status = %d body=%v", status, body)
	}
	id := int64(body["id"].(float64))

	status, body = doJSON(t, client, http.MethodGet, srv.URL+"/api/channels", nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d", status)
	}
	channels := body["channels"].([]any)
	if len(channels) != 1 {
		t.Fatalf("channels = %v", channels)
	}

	status, _ = doJSON(t, client, http.MethodDelete, srv.URL+"/api/channels/"+itoa(id), nil)
	if status != http.StatusOK {
		t.Fatalf("delete status = %d", status)
	}
	status, _ = doJSON(t, client, http.MethodDelete, srv.URL+"/api/channels/"+itoa(id), nil)
	if status != http.StatusNotFound {
		t.Fatalf("second delete status = %d", status)
	}
}

func TestDuplicateChannelRef(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	payload := map[string]any{"name": "A", "ref": "@dup"}
	if status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/channels", payload); status != http.StatusOK {
		t.Fatalf("first create = %d %v", status, body)
	}
	if status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/channels", payload); status != http.StatusConflict {
		t.Fatalf("duplicate create = %d, want 409", status)
	}
}

func TestCreateJobValidation(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	cases := []struct {
		name    string
		payload map[string]any
		want    int
	}{
		{"missing source", map[string]any{"targets": []string{"@a"}}, http.StatusBadRequest},
		{"missing targets", map[string]any{"source": "@s", "targets": []string{}}, http.StatusBadRequest},
		{"no account", map[string]any{"source": "@s", "targets": []string{"@a"}}, http.StatusConflict},
	}
	for _, tc := range cases {
		if status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/jobs", tc.payload); status != tc.want {
			t.Fatalf("%s: status = %d (want %d) body=%v", tc.name, status, tc.want, body)
		}
	}
}

func TestCreateJobWithAccount(t *testing.T) {
	srv, db := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	if _, err := db.CreateAccount(context.Background(), store.Account{
		Name: "Main", Phone: "+84900000000", Status: "online", SessionID: "sess-1",
	}); err != nil {
		t.Fatal(err)
	}

	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/jobs", map[string]any{
		"source":  "@src",
		"targets": []string{"@a", "@b", "@a"},
		"mode":    "last",
		"fetchLast": 3,
		"options": map[string]any{"delaySeconds": 2},
	})
	if status != http.StatusOK {
		t.Fatalf("create job = %d %v", status, body)
	}
	if body["total"].(float64) != 2 {
		t.Fatalf("total = %v, want 2 (deduped)", body["total"])
	}
	jobID := int64(body["id"].(float64))

	status, detail := doJSON(t, client, http.MethodGet, srv.URL+"/api/jobs/"+itoa(jobID), nil)
	if status != http.StatusOK {
		t.Fatalf("get job = %d", status)
	}
	if detail["status"] != store.JobPending {
		t.Fatalf("status = %v", detail["status"])
	}

	status, _ = doJSON(t, client, http.MethodPost, srv.URL+"/api/jobs/"+itoa(jobID)+"/cancel", nil)
	if status != http.StatusOK {
		t.Fatalf("cancel = %d", status)
	}
	status, detail = doJSON(t, client, http.MethodGet, srv.URL+"/api/jobs/"+itoa(jobID), nil)
	if status != http.StatusOK || detail["status"] != store.JobCanceled {
		t.Fatalf("after cancel: %d %v", status, detail)
	}
	status, _ = doJSON(t, client, http.MethodPost, srv.URL+"/api/jobs/"+itoa(jobID)+"/cancel", nil)
	if status != http.StatusConflict {
		t.Fatalf("second cancel = %d, want 409", status)
	}
}

func TestSettingsUpdateValidation(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	status, body := doJSON(t, client, http.MethodPut, srv.URL+"/api/settings", map[string]any{"defaultDelay": 7})
	if status != http.StatusOK || body["defaultDelay"].(float64) != 7 {
		t.Fatalf("update = %d %v", status, body)
	}
	if status, _ := doJSON(t, client, http.MethodPut, srv.URL+"/api/settings", map[string]any{"defaultDelay": -1}); status != http.StatusBadRequest {
		t.Fatalf("negative delay = %d, want 400", status)
	}
	if status, _ := doJSON(t, client, http.MethodPut, srv.URL+"/api/settings", map[string]any{"maxPerMinute": 0}); status != http.StatusBadRequest {
		t.Fatalf("zero rate = %d, want 400", status)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	if status, _ := doJSON(t, client, http.MethodGet, srv.URL+"/api/overview", nil); status != http.StatusOK {
		t.Fatalf("overview = %d", status)
	}
	if status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/auth/logout", nil); status != http.StatusOK {
		t.Fatalf("logout = %d", status)
	}
	if status, _ := doJSON(t, client, http.MethodGet, srv.URL+"/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("after logout = %d, want 401", status)
	}
}

func TestLoginEventsRecorded(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	status, body := doJSON(t, client, http.MethodGet, srv.URL+"/api/logs", nil)
	if status != http.StatusOK {
		t.Fatalf("logs = %d", status)
	}
	logs := body["logs"].([]any)
	if len(logs) == 0 {
		t.Fatal("expected auth log after login")
	}
	found := false
	for _, raw := range logs {
		entry := raw.(map[string]any)
		if entry["kind"] == "auth" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no auth log: %v", logs)
	}
}

func TestStaticSPAFallback(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	resp, err := http.Get(srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusOK {
		t.Fatalf("spa fallback status = %d", resp.StatusCode)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
