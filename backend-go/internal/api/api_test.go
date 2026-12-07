package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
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
	for _, path := range []string{"/api/overview", "/api/accounts", "/api/jobs", "/api/logs", "/api/settings"} {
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
		"source":    "@src",
		"targets":   []string{"@a", "@b", "@a"},
		"mode":      "last",
		"fetchLast": 3,
		"options":   map[string]any{"delaySeconds": 2},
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

func TestCheckProxyValidation(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	cases := []struct {
		name    string
		payload map[string]any
		want    int
	}{
		{"no proxy", map[string]any{}, http.StatusBadRequest},
		{"bad scheme", map[string]any{"proxy": "ftp://x:21"}, http.StatusBadRequest},
		{"bad host", map[string]any{"proxy": "socks5://:1080"}, http.StatusBadRequest},
		{"unknown account", map[string]any{"accountId": 9999}, http.StatusNotFound},
	}
	for _, tc := range cases {
		if status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/proxy/check", tc.payload); status != tc.want {
			t.Fatalf("%s: status = %d (want %d) body=%v", tc.name, status, tc.want, body)
		}
	}
}

func TestCheckProxyUnreachableReportsResult(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	// Reserve a port, then close it so nothing is listening.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := listener.Addr().String()
	listener.Close()

	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/proxy/check",
		map[string]any{"proxy": "socks5://" + deadAddr})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	result := body["result"].(map[string]any)
	if result["ok"].(bool) {
		t.Fatalf("result should be ok=false: %v", result)
	}
	if msg, _ := result["message"].(string); !strings.Contains(msg, "Không kết nối được proxy") {
		t.Fatalf("message = %q", msg)
	}
}

func TestCheckProxySuccessIsPersistedOnAccount(t *testing.T) {
	srv, db := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	account, err := db.CreateAccount(context.Background(), store.Account{
		Name: "Proxy user", Phone: "+84900000001", Status: "pending",
	})
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSOCKSOk(conn)
		}
	}()

	proxyURL := "socks5://" + listener.Addr().String()
	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/proxy/check",
		map[string]any{"accountId": account.ID, "proxy": proxyURL})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	result := body["result"].(map[string]any)
	if !result["ok"].(bool) {
		t.Fatalf("result not ok: %v", result)
	}

	stored, err := db.GetAccount(context.Background(), account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Proxy != proxyURL || stored.ProxyStatus != "online" || stored.ProxyCheckedAt == 0 {
		t.Fatalf("stored proxy state = %+v", stored)
	}

	// The stored proxy can be re-checked without resending it.
	status, body = doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/proxy/check",
		map[string]any{"accountId": account.ID})
	if status != http.StatusOK {
		t.Fatalf("recheck status = %d body=%v", status, body)
	}
}

// serveSOCKSOk answers a SOCKS5 handshake and CONNECT with success.
func serveSOCKSOk(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	if _, err := io.ReadFull(conn, make([]byte, int(header[1]))); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil {
		return
	}
	switch request[3] {
	case 0x01:
		io.ReadFull(conn, make([]byte, 6))
	case 0x03:
		length := make([]byte, 1)
		io.ReadFull(conn, length)
		io.ReadFull(conn, make([]byte, int(length[0])+2))
	case 0x04:
		io.ReadFull(conn, make([]byte, 18))
	}
	conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x1F, 0x90})
	time.Sleep(30 * time.Millisecond)
}

func TestParseProxiesDedupesAndCounts(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	text := "1.1.1.1:1080\nsocks5://1.1.1.1:1080\n2.2.2.2:1080\njunk\n"
	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/proxies/parse",
		map[string]any{"text": text})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	stats := body["stats"].(map[string]any)
	if stats["total"].(float64) != 4 || stats["unique"].(float64) != 2 ||
		stats["duplicates"].(float64) != 1 || stats["invalid"].(float64) != 1 {
		t.Fatalf("stats = %v", stats)
	}
	entries := body["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %v", entries)
	}
	first := entries[0].(map[string]any)
	if first["url"] != "socks5://1.1.1.1:1080" || first["original"] != "1.1.1.1:1080" {
		t.Fatalf("first entry = %v", first)
	}

	// Every line is returned with validity and duplicate flags for the UI.
	lines := body["lines"].([]any)
	if len(lines) != 4 {
		t.Fatalf("lines = %d, want 4", len(lines))
	}
	second := lines[1].(map[string]any)
	if second["valid"] != true || second["duplicate"] != true || second["url"] != "socks5://1.1.1.1:1080" {
		t.Fatalf("duplicate line = %v", second)
	}
	junk := lines[3].(map[string]any)
	if junk["valid"] != false || junk["error"] == nil {
		t.Fatalf("invalid line = %v", junk)
	}
}

func TestCheckProxiesBulk(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSOCKSOk(conn)
		}
	}()

	alive := "socks5://" + listener.Addr().String()
	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/proxies/check",
		map[string]any{"proxies": []string{alive, "socks5://127.0.0.1:1", "junk", alive}})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	if body["total"].(float64) != 4 {
		t.Fatalf("total = %v", body["total"])
	}
	if body["alive"].(float64) != 2 || body["dead"].(float64) != 2 {
		t.Fatalf("alive/dead = %v/%v", body["alive"], body["dead"])
	}

	rows := body["results"].([]any)
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	first := rows[0].(map[string]any)
	if first["strength"] != "strong" && first["strength"] != "medium" {
		t.Fatalf("strength = %v", first["strength"])
	}
	result := first["result"].(map[string]any)
	if !result["ok"].(bool) {
		t.Fatalf("first result not ok: %v", result)
	}
	if result["geo"] == nil {
		t.Fatalf("expected geo on successful check: %v", result)
	}
	geo := result["geo"].(map[string]any)
	if geo["countryCode"] != "LO" {
		t.Fatalf("loopback geo = %v", geo)
	}

	deadRow := rows[1].(map[string]any)
	if deadRow["strength"] != "dead" {
		t.Fatalf("dead row strength = %v", deadRow["strength"])
	}
	junkRow := rows[2].(map[string]any)
	if junkRow["strength"] != "dead" {
		t.Fatalf("invalid row strength = %v", junkRow["strength"])
	}
	if result := junkRow["result"].(map[string]any); result["kind"] != "invalid" {
		t.Fatalf("junk kind = %v", result["kind"])
	}
}

func TestCheckProxiesRejectsEmptyAndOversized(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)

	if status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/proxies/check",
		map[string]any{"proxies": []string{}}); status != http.StatusBadRequest {
		t.Fatalf("empty status = %d, want 400", status)
	}

	many := make([]string, 10001)
	for i := range many {
		many[i] = "1.1.1.1:1080"
	}
	if status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/proxies/check",
		map[string]any{"proxies": many}); status != http.StatusBadRequest {
		t.Fatalf("oversized status = %d body=%v, want 400", status, body)
	}
}

func TestSaveCredentialsValidatesAndPersists(t *testing.T) {
	var gotPath, gotBody string
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.Method + " " + r.URL.Path
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method == http.MethodPut {
			raw, _ := json.Marshal(body)
			gotBody = string(raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"configured": true, "apiId": body["apiId"], "apiHash": "abcd****wxyz",
			"source": "saved", "fromEnv": false,
		})
	}))
	defer worker.Close()

	srv, db := newServer(t, worker.URL)
	client := login(t, srv.URL)

	cases := []struct {
		name    string
		payload map[string]any
		want    int
	}{
		{"zero id", map[string]any{"apiId": 0, "apiHash": "0123456789abcdef0123456789abcdef"}, http.StatusBadRequest},
		{"short hash", map[string]any{"apiId": 123, "apiHash": "abcd"}, http.StatusBadRequest},
		{"non hex", map[string]any{"apiId": 123, "apiHash": "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"}, http.StatusBadRequest},
		{"ok", map[string]any{"apiId": 123, "apiHash": "0123456789ABCDEF0123456789abcdef"}, http.StatusOK},
	}
	for _, tc := range cases {
		status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/worker/credentials", tc.payload)
		if status != tc.want {
			t.Fatalf("%s: status = %d (want %d) body=%v", tc.name, status, tc.want, body)
		}
	}

	if gotPath != "PUT /config" {
		t.Fatalf("worker path = %q", gotPath)
	}
	if !strings.Contains(gotBody, "0123456789ABCDEF0123456789abcdef") {
		t.Fatalf("worker body missing hash: %s", gotBody)
	}

	id, ok, err := db.GetSetting(context.Background(), "telegram_api_id")
	if err != nil || !ok || id != "123" {
		t.Fatalf("stored api id = %q ok=%v err=%v", id, ok, err)
	}
	hash, ok, err := db.GetSetting(context.Background(), "telegram_api_hash")
	if err != nil || !ok || hash == "" {
		t.Fatalf("stored api hash = %q ok=%v err=%v", hash, ok, err)
	}
}

func TestSaveCredentialsFailsWhenWorkerDown(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/worker/credentials",
		map[string]any{"apiId": 123, "apiHash": "0123456789abcdef0123456789abcdef"})
	if status != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", status)
	}
}

func TestImportSessionsCreatesAccounts(t *testing.T) {
	var calls int
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/sessions/import":
			calls++
			ss, _ := body["sessionString"].(string)
			if ss == "BAD" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": "bad_request", "message": "Session không hợp lệ"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stage": "ready", "sessionId": body["sessionId"], "username": "user1", "userId": 5,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer worker.Close()

	srv, db := newServer(t, worker.URL)
	client := login(t, srv.URL)

	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/session/import",
		map[string]any{"name": "acc", "sessionString": "GOODSS1\nBAD\nGOODSS2"})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	if calls != 3 {
		t.Fatalf("worker calls = %d, want 3", calls)
	}
	if got := len(body["imported"].([]any)); got != 2 {
		t.Fatalf("imported = %d, want 2", got)
	}
	if got := len(body["failed"].([]any)); got != 1 {
		t.Fatalf("failed = %d, want 1", got)
	}

	accounts, err := db.ListAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(accounts))
	}
	for _, a := range accounts {
		if a.SessionID == "" || a.Status != "online" {
			t.Fatalf("account not linked: %+v", a)
		}
	}
}

func TestImportSessionsRejectsEmpty(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/session/import",
		map[string]any{"sessionString": "   \n  "})
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
}

func TestImportSessionDirCreatesAccounts(t *testing.T) {
	var calls, polls int
	var seenDir string
	pending := true
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.URL.Path == "/sessions/import-files":
			calls++
			seenDir, _ = body["directory"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId": "import-1", "status": "running", "total": 2, "done": 0,
			})
		case r.URL.Path == "/sessions/import-files/import-1":
			polls++
			status, done := "running", 0
			if !pending {
				status, done = "completed", 2
			}
			results := []map[string]any{}
			if pending {
				results = append(results, map[string]any{
					"sessionId": "acct-a", "source": "C:/x/84900000001.session", "ok": true,
					"authorized": true, "username": "alpha", "userId": 11, "phone": "84900000001",
					"sessionString": "1AAA", "error": "",
				})
				pending = false
			} else {
				results = append(results,
					map[string]any{
						"sessionId": "acct-a", "source": "C:/x/84900000001.session", "ok": true,
						"authorized": true, "username": "alpha", "userId": 11, "phone": "84900000001",
						"sessionString": "1AAA", "error": "",
					},
					map[string]any{
						"sessionId": "acct-b", "source": "C:/x/84900000002.session", "ok": false,
						"authorized": false, "username": "", "userId": 0, "phone": "84900000002",
						"sessionString": "1BBB", "error": "Phiên không còn hiệu lực",
					},
				)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId": "import-1", "status": status, "done": done, "total": 2,
				"imported": len(results), "failed": 0, "results": results,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer worker.Close()

	srv, db := newServer(t, worker.URL)
	client := login(t, srv.URL)

	status, body := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/session/import-dir",
		map[string]any{"directory": "C:/x"})
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v", status, body)
	}
	if calls != 1 || seenDir != "C:/x" {
		t.Fatalf("calls=%d dir=%q", calls, seenDir)
	}
	if body["jobId"] != "import-1" {
		t.Fatalf("jobId = %v", body["jobId"])
	}

	status, body = doJSON(t, client, http.MethodGet, srv.URL+"/api/accounts/session/import-dir/import-1", nil)
	if status != http.StatusOK {
		t.Fatalf("poll status = %d body=%v", status, body)
	}
	if body["status"] != "running" {
		t.Fatalf("first poll status = %v", body["status"])
	}
	if got := len(body["imported"].([]any)); got != 1 {
		t.Fatalf("first poll imported = %d, want 1", got)
	}

	status, body = doJSON(t, client, http.MethodGet, srv.URL+"/api/accounts/session/import-dir/import-1", nil)
	if status != http.StatusOK {
		t.Fatalf("second poll status = %d body=%v", status, body)
	}
	if body["status"] != "completed" {
		t.Fatalf("second poll status = %v", body["status"])
	}
	if got := len(body["imported"].([]any)); got != 1 {
		t.Fatalf("imported = %d, want 1", got)
	}
	if got := len(body["failed"].([]any)); got != 1 {
		t.Fatalf("failed = %d, want 1", got)
	}
	if polls != 2 {
		t.Fatalf("polls = %d, want 2", polls)
	}

	accounts, err := db.ListAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
	if accounts[0].Name != "84900000001" || accounts[0].SessionID != "acct-a" || accounts[0].Status != "online" {
		t.Fatalf("unexpected account: %+v", accounts[0])
	}

	// Polling again must not duplicate the account, and a session already in
	// the list still counts as imported so the summary is not misleading.
	status, body = doJSON(t, client, http.MethodGet, srv.URL+"/api/accounts/session/import-dir/import-1", nil)
	if status != http.StatusOK {
		t.Fatalf("third poll status = %d body=%v", status, body)
	}
	imported := body["imported"].([]any)
	if len(imported) != 1 {
		t.Fatalf("third poll imported = %d, want 1", len(imported))
	}
	if existing, _ := imported[0].(map[string]any)["existing"].(bool); !existing {
		t.Fatalf("re-polled entry not flagged existing: %v", imported[0])
	}
	accounts, _ = db.ListAccounts(context.Background())
	if len(accounts) != 1 {
		t.Fatalf("accounts after repoll = %d, want 1", len(accounts))
	}
}

func TestImportSessionDirRejectsEmptyDirectory(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/session/import-dir",
		map[string]any{"directory": "   "})
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
}

func TestImportSessionUploadStartsJob(t *testing.T) {
	var (
		calls   int
		seen    string
		gotFile bool
	)
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sessions/import-upload" && r.Method == http.MethodPost:
			calls++
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != "multipart/form-data" {
				http.Error(w, "bad content type", http.StatusBadRequest)
				return
			}
			reader := multipart.NewReader(r.Body, params["boundary"])
			part, err := reader.NextPart()
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			seen = part.FileName()
			if raw, _ := io.ReadAll(part); len(raw) > 0 {
				gotFile = true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId": "import-up-1", "status": "running", "total": 3, "done": 0,
			})
		case r.URL.Path == "/sessions/import-files/import-up-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobId": "import-up-1", "status": "completed", "done": 3, "total": 3,
				"imported": 1, "failed": 0, "results": []map[string]any{{
					"sessionId": "acct-txt", "source": "SS #1", "ok": true, "authorized": true,
					"username": "txt_user", "userId": 21, "phone": "",
					"sessionString": "1CCC", "error": "",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer worker.Close()

	srv, db := newServer(t, worker.URL)
	client := login(t, srv.URL)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "sessions.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("PK\x03\x04fake-zip")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/accounts/session/import-upload", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out["jobId"] != "import-up-1" {
		t.Fatalf("jobId = %v", out["jobId"])
	}
	if out["fileName"] != "sessions.zip" {
		t.Fatalf("fileName = %v", out["fileName"])
	}
	if calls != 1 || seen != "sessions.zip" || !gotFile {
		t.Fatalf("calls=%d name=%q gotFile=%v", calls, seen, gotFile)
	}

	status, polled := doJSON(t, client, http.MethodGet, srv.URL+"/api/accounts/session/import-dir/import-up-1", nil)
	if status != http.StatusOK {
		t.Fatalf("poll status = %d body=%v", status, polled)
	}
	if got := len(polled["imported"].([]any)); got != 1 {
		t.Fatalf("imported = %d, want 1", got)
	}
	accounts, err := db.ListAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 || accounts[0].SessionID != "acct-txt" {
		t.Fatalf("unexpected accounts: %+v", accounts)
	}
}

func TestImportSessionUploadRejectsMissingFile(t *testing.T) {
	srv, _ := newServer(t, "http://127.0.0.1:1")
	client := login(t, srv.URL)
	status, _ := doJSON(t, client, http.MethodPost, srv.URL+"/api/accounts/session/import-upload",
		map[string]any{"directory": "x"})
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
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
