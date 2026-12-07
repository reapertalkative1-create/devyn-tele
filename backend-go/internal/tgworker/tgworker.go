package tgworker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Client talks to the Python Telegram worker over HTTP.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New creates a worker client. token is sent as a Bearer credential.
func New(base, token string, timeout time.Duration) *Client {
	return &Client{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConns:        8,
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

// Error is an error returned by the worker API.
type Error struct {
	Status     int    `json:"-"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int    `json:"retryAfter"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// Unreachable reports whether the error means the worker is down.
func (e *Error) Unreachable() bool { return e.Status == 0 || e.Status == 503 }

type Status struct {
	OK                bool   `json:"ok"`
	Configured        bool   `json:"configured"`
	Connected         bool   `json:"connected"`
	Authorized        bool   `json:"authorized"`
	ActiveSessions    int    `json:"activeSessions"`
	ConnectedSessions int    `json:"connectedSessions"`
	Username          string `json:"username"`
	UserID            int64  `json:"userId"`
	Error             string `json:"lastError"`
}

// Config is the Telegram API credential state reported by the worker.
type Config struct {
	Configured bool   `json:"configured"`
	APIID      int64  `json:"apiId"`
	APIHash    string `json:"apiHash"`
	Source     string `json:"source"`
	FromEnv    bool   `json:"fromEnv"`
}

// Session describes one stored Telegram login on the worker side.
type Session struct {
	SessionID  string `json:"sessionId"`
	Known      bool   `json:"known"`
	Connected  bool   `json:"connected"`
	Authorized bool   `json:"authorized"`
	Username   string `json:"username"`
	UserID     int64  `json:"userId"`
	Phone      string `json:"phone"`
}

type AuthState struct {
	Stage    string `json:"stage"`
	Phone    string `json:"phone"`
	NeedCode bool   `json:"needCode"`
	NeedPass bool   `json:"needPassword"`
	Session  string `json:"sessionId"`
	Username string `json:"username"`
	UserID   int64  `json:"userId"`
	Error    string `json:"lastError"`
}

// SessionFileResult reports the outcome of importing one .session file.
type SessionFileResult struct {
	SessionID     string `json:"sessionId"`
	Source        string `json:"source"`
	OK            bool   `json:"ok"`
	Authorized    bool   `json:"authorized"`
	Username      string `json:"username"`
	UserID        int64  `json:"userId"`
	Phone         string `json:"phone"`
	SessionString string `json:"sessionString"`
	Error         string `json:"error"`
}

// ImportSessionFilesResult aggregates the worker's bulk import response.
type ImportSessionFilesResult struct {
	JobID    string              `json:"jobId"`
	Status   string              `json:"status"`
	Total    int                 `json:"total"`
	Done     int                 `json:"done"`
	Imported int                 `json:"imported"`
	Failed   int                 `json:"failed"`
	Error    string              `json:"error"`
	Results  []SessionFileResult `json:"results"`
}

type ForwardRequest struct {
	JobID      string   `json:"jobId"`
	SessionID  string   `json:"sessionId"`
	Source     string   `json:"source"`
	FetchLast  int      `json:"fetchLast"`
	MessageIDs []int    `json:"messageIds"`
	Targets    []string `json:"targets"`
	Join       bool     `json:"joinTargets"`
	DropAuthor bool     `json:"dropAuthor"`
	Silent     bool     `json:"silent"`
	StopOnErr  bool     `json:"stopOnError"`
	DelayMs    int      `json:"delayMs"`
	MaxPerMin  int      `json:"maxPerMinute"`
}

type ForwardResult struct {
	JobID   string          `json:"jobId"`
	Status  string          `json:"status"`
	Done    int             `json:"done"`
	Failed  int             `json:"failed"`
	Targets []TargetOutcome `json:"targets"`
}

type TargetOutcome struct {
	Target    string `json:"target"`
	Status    string `json:"status"`
	Forwarded int    `json:"forwarded"`
	Error     string `json:"error"`
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return &Error{Status: 0, Code: "worker_unreachable", Message: fmt.Sprintf("telegram worker unreachable: %v", err)}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return &Error{Status: 0, Code: "worker_read_error", Message: err.Error()}
	}
	if resp.StatusCode >= 400 {
		apiErr := &Error{Status: resp.StatusCode}
		var parsed struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			Error      string `json:"error"`
			RetryAfter int    `json:"retryAfter"`
		}
		if json.Unmarshal(payload, &parsed) == nil {
			apiErr.Code, apiErr.RetryAfter = parsed.Code, parsed.RetryAfter
			apiErr.Message = firstNonEmpty(parsed.Message, parsed.Error)
		}
		if apiErr.Code == "" {
			apiErr.Code = "worker_error"
		}
		if apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(payload))
		}
		return apiErr
	}
	if out != nil && len(payload) > 0 {
		return json.Unmarshal(payload, out)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Health checks worker liveness.
func (c *Client) Health(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/health", nil, nil)
}

// Status reports the current Telegram session state.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, http.MethodGet, "/status", nil, &s)
	return s, err
}

// Config reports the Telegram API credential state.
func (c *Client) Config(ctx context.Context) (Config, error) {
	var cfg Config
	err := c.do(ctx, http.MethodGet, "/config", nil, &cfg)
	return cfg, err
}

// SetConfig saves new API credentials on the worker and returns the new state.
func (c *Client) SetConfig(ctx context.Context, apiID int64, apiHash string) (Config, error) {
	var cfg Config
	err := c.do(ctx, http.MethodPut, "/config", map[string]any{"apiId": apiID, "apiHash": apiHash}, &cfg)
	return cfg, err
}

// Sessions lists the Telegram sessions the worker knows about.
func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	var payload struct {
		Sessions []Session `json:"sessions"`
	}
	if err := c.do(ctx, http.MethodGet, "/sessions", nil, &payload); err != nil {
		return nil, err
	}
	return payload.Sessions, nil
}

// SendCode starts a phone login.
func (c *Client) SendCode(ctx context.Context, phone, sessionID string) (AuthState, error) {
	var s AuthState
	err := c.do(ctx, http.MethodPost, "/auth/send-code", map[string]any{"phone": phone, "sessionId": sessionID}, &s)
	return s, err
}

// AddSession imports a Telethon session string as a new logged-in session.
func (c *Client) AddSession(ctx context.Context, sessionString, sessionID string) (AuthState, error) {
	var s AuthState
	err := c.do(ctx, http.MethodPost, "/sessions/import", map[string]any{"sessionString": sessionString, "sessionId": sessionID}, &s)
	return s, err
}

// ImportSessionFiles starts a background bulk import on the worker and returns
// the job snapshot to poll (verifying many sessions outlives one request).
func (c *Client) ImportSessionFiles(ctx context.Context, directory string, limit int) (ImportSessionFilesResult, error) {
	var r ImportSessionFilesResult
	err := c.do(ctx, http.MethodPost, "/sessions/import-files", map[string]any{"directory": directory, "limit": limit}, &r)
	return r, err
}

// ImportSessionFilesStatus polls a bulk import job started by ImportSessionFiles.
func (c *Client) ImportSessionFilesStatus(ctx context.Context, jobID string) (ImportSessionFilesResult, error) {
	var r ImportSessionFilesResult
	err := c.do(ctx, http.MethodGet, "/sessions/import-files/"+jobID, nil, &r)
	return r, err
}

// UploadSessionImport streams an archive or .txt file to the worker, which
// extracts it and starts a bulk import job. The body is consumed once, so no
// request timeouts are applied here beyond the context.
func (c *Client) UploadSessionImport(ctx context.Context, fileName string, src io.Reader, contentType string) (ImportSessionFilesResult, error) {
	var r ImportSessionFilesResult
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	go func() {
		part, err := writer.CreateFormFile("file", fileName)
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(part, src); err != nil {
			pw.CloseWithError(err)
			return
		}
		if err := writer.Close(); err != nil {
			pw.CloseWithError(err)
			return
		}
		pw.Close()
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/sessions/import-upload", pr)
	if err != nil {
		return r, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	// Uploads and decompression can take minutes; the shared client timeout
	// would cut the transfer, so use a transport-only client here.
	upload := &http.Client{Transport: c.http.Transport}
	resp, err := upload.Do(req)
	if err != nil {
		return r, &Error{Status: 0, Code: "worker_unreachable", Message: fmt.Sprintf("telegram worker unreachable: %v", err)}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return r, &Error{Status: 0, Code: "worker_read_error", Message: err.Error()}
	}
	if resp.StatusCode >= 400 {
		apiErr := &Error{Status: resp.StatusCode}
		var parsed struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(payload, &parsed) == nil {
			apiErr.Code, apiErr.Message = parsed.Code, parsed.Message
		}
		if apiErr.Code == "" {
			apiErr.Code = "worker_error"
		}
		return r, apiErr
	}
	if err := json.Unmarshal(payload, &r); err != nil {
		return r, err
	}
	return r, nil
}

// SignIn submits the login code.
func (c *Client) SignIn(ctx context.Context, code, sessionID string) (AuthState, error) {
	var s AuthState
	err := c.do(ctx, http.MethodPost, "/auth/sign-in", map[string]any{"code": code, "sessionId": sessionID}, &s)
	return s, err
}

// Password submits the 2FA password.
func (c *Client) Password(ctx context.Context, password, sessionID string) (AuthState, error) {
	var s AuthState
	err := c.do(ctx, http.MethodPost, "/auth/password", map[string]any{"password": password, "sessionId": sessionID}, &s)
	return s, err
}

// Logout drops a worker session. An empty sessionID logs out every session.
func (c *Client) Logout(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodPost, "/auth/logout", map[string]any{"sessionId": sessionID}, nil)
}

// StartForward asks the worker to start a forward job in the background.
// The worker returns immediately with the job id to poll.
func (c *Client) StartForward(ctx context.Context, req ForwardRequest) (ForwardResult, error) {
	var r ForwardResult
	if err := c.do(ctx, http.MethodPost, "/forward", req, &r); err != nil {
		return ForwardResult{}, err
	}
	if r.JobID == "" && r.Status != "failed" {
		r.JobID = req.JobID
	}
	return r, nil
}

// ForwardStatus polls a running forward job.
func (c *Client) ForwardStatus(ctx context.Context, jobID string) (ForwardResult, error) {
	var r ForwardResult
	err := c.do(ctx, http.MethodGet, "/forward/"+jobID, nil, &r)
	return r, err
}

// CancelForward requests cancellation of a running job.
func (c *Client) CancelForward(ctx context.Context, jobID string) error {
	return c.do(ctx, http.MethodDelete, "/forward/"+jobID, nil, nil)
}
