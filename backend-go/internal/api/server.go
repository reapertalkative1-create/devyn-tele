package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"devyn/backend/internal/auth"
	"devyn/backend/internal/config"
	"devyn/backend/internal/jobs"
	"devyn/backend/internal/proxycheck"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

// Server wires HTTP handlers around the store, worker client and job runner.
type Server struct {
	cfg     *config.Config
	db      *store.DB
	worker  *tgworker.Client
	runner  *jobs.Runner
	auth    *auth.Service
	log     *slog.Logger
	start   time.Time
	checker *proxycheck.DefaultChecker
}

// New builds the API server.
func New(cfg *config.Config, db *store.DB, worker *tgworker.Client, runner *jobs.Runner, logger *slog.Logger) *Server {
	timeout := 8 * time.Second
	if cfg.WorkerTimeout > 0 && cfg.WorkerTimeout < timeout {
		timeout = cfg.WorkerTimeout
	}
	return &Server{
		cfg:     cfg,
		db:      db,
		worker:  worker,
		runner:  runner,
		auth:    auth.NewService(cfg.SessionSecret, cfg.AdminUser, cfg.AdminPassword, cfg.SessionTTL),
		log:     logger,
		start:   time.Now(),
		checker: proxycheck.NewChecker(timeout, proxycheck.NewGeoClient()),
	}
}

// Handler returns the root mux including static frontend serving.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/overview", s.withUser(s.handleOverview))

	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/auth/session", s.handleSession)

	mux.HandleFunc("GET /api/accounts", s.withUser(s.handleListAccounts))
	mux.HandleFunc("DELETE /api/accounts/{id}", s.withUser(s.handleDeleteAccount))
	mux.HandleFunc("POST /api/accounts/login/start", s.withUser(s.handleLoginStart))
	mux.HandleFunc("POST /api/accounts/login/code", s.withUser(s.handleLoginCode))
	mux.HandleFunc("POST /api/accounts/login/password", s.withUser(s.handleLoginPassword))
	mux.HandleFunc("POST /api/accounts/session/import", s.withUser(s.handleImportSession))
	mux.HandleFunc("POST /api/accounts/session/import-dir", s.withUser(s.handleImportSessionDir))
	mux.HandleFunc("GET /api/accounts/session/import-dir/{jobId}", s.withUser(s.handleImportSessionDirResult))
	mux.HandleFunc("POST /api/accounts/session/import-upload", s.withUser(s.handleImportSessionUpload))
	mux.HandleFunc("POST /api/accounts/proxy/check", s.withUser(s.handleCheckAccountProxy))
	mux.HandleFunc("POST /api/proxies/parse", s.withUser(s.handleParseProxies))
	mux.HandleFunc("POST /api/proxies/check", s.withUser(s.handleCheckProxies))

	mux.HandleFunc("GET /api/jobs", s.withUser(s.handleListJobs))
	mux.HandleFunc("POST /api/jobs", s.withUser(s.handleCreateJob))
	mux.HandleFunc("GET /api/jobs/{id}", s.withUser(s.handleGetJob))
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.withUser(s.handleCancelJob))

	mux.HandleFunc("GET /api/logs", s.withUser(s.handleLogs))
	mux.HandleFunc("GET /api/settings", s.withUser(s.handleGetSettings))
	mux.HandleFunc("PUT /api/settings", s.withUser(s.handleUpdateSettings))

	mux.HandleFunc("GET /api/worker/status", s.withUser(s.handleWorkerStatus))
	mux.HandleFunc("GET /api/worker/config", s.withUser(s.handleWorkerConfig))
	mux.HandleFunc("POST /api/worker/credentials", s.withUser(s.handleSaveCredentials))

	static := http.FileServer(http.Dir(s.cfg.FrontendDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy endpoint")
			return
		}
		clean := strings.TrimPrefix(r.URL.Path, "/")
		if clean != "" && !strings.Contains(clean, ".") {
			r.URL.Path = "/index.html"
		}
		// Source edits must show up on the next reload during normal use, so
		// browsers revalidate instead of serving a stale cached module.
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})

	return s.recoverer(s.logger(mux))
}

type userKey struct{}

func (s *Server) withUser(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(auth.CookieName)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Cần đăng nhập")
			return
		}
		user, err := s.auth.Read(cookie.Value)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Phiên đã hết hạn")
			return
		}
		next(w, r, user)
	}
}

func (s *Server) logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic in handler", "path", r.URL.Path, "panic", rec)
				writeError(w, http.StatusInternalServerError, "internal_error", "Lỗi hệ thống")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}

func decodeJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("empty body")
	}
	return json.Unmarshal(body, dst)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"app":     "Devyn",
		"version": "1.0.0",
		"uptime":  int(time.Since(s.start).Seconds()),
	})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request, _ string) {
	stats, err := s.db.Stats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "stats_failed", err.Error())
		return
	}
	logs, _ := s.db.ListLogs(r.Context(), 8)
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":      stats,
		"logs":       logs,
		"activeJob":  s.runner.Active(),
		"activeJobs": s.runner.ActiveJobs(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	if !s.auth.VerifyCredentials(strings.TrimSpace(payload.Username), payload.Password) {
		s.db.Log(r.Context(), "warn", "auth", "Đăng nhập thất bại", map[string]any{"username": payload.Username})
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Sai tên đăng nhập hoặc mật khẩu")
		return
	}
	token := s.auth.Issue(payload.Username)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.Env == "production",
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
	s.db.Log(r.Context(), "info", "auth", "Đăng nhập bảng điều khiển", map[string]any{"username": payload.Username})
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      payload.Username,
		"environment":   s.cfg.Env,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	s.db.Log(r.Context(), "info", "auth", "Đăng xuất dashboard", nil)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false, "environment": s.cfg.Env})
		return
	}
	user, err := s.auth.Read(cookie.Value)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false, "environment": s.cfg.Env})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "username": user, "environment": s.cfg.Env})
}

func (s *Server) workerError(w http.ResponseWriter, err error) {
	var apiErr *tgworker.Error
	if errors.As(err, &apiErr) {
		status := apiErr.Status
		if status == 0 {
			status = http.StatusBadGateway
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]any{"error": map[string]any{
			"code": apiErr.Code, "message": apiErr.Message, "retryAfter": apiErr.RetryAfter,
		}})
		return
	}
	writeError(w, http.StatusBadGateway, "worker_error", err.Error())
}

func (s *Server) workerCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), s.cfg.WorkerTimeout)
}

// uploadCtx allows a large upload plus archive extraction to finish without the
// short worker timeout cutting the request.
func (s *Server) uploadCtx(r *http.Request) (context.Context, context.CancelFunc) {
	timeout := 10 * time.Minute
	if s.cfg.WorkerTimeout > timeout {
		timeout = s.cfg.WorkerTimeout
	}
	return context.WithTimeout(r.Context(), timeout)
}
