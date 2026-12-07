package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"devyn/backend/internal/proxycheck"
	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request, _ string) {
	accounts, err := s.db.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "accounts_failed", err.Error())
		return
	}
	live := s.liveSessions(r)
	out := make([]map[string]any, 0, len(accounts))
	for _, a := range accounts {
		item := map[string]any{
			"id":             a.ID,
			"name":           a.Name,
			"phone":          a.Phone,
			"status":         a.Status,
			"username":       a.Username,
			"tgUserId":       a.TGUserID,
			"lastError":      a.LastError,
			"proxy":          a.Proxy,
			"proxyStatus":    a.ProxyStatus,
			"proxyCheckedAt": a.ProxyCheckedAt,
			"createdAt":      a.CreatedAt,
			"updatedAt":      a.UpdatedAt,
			"live":           false,
		}
		if sess, ok := live[a.SessionID]; ok && a.SessionID != "" && sess.Known {
			item["live"] = true
			item["connected"] = sess.Connected
			item["authorized"] = sess.Authorized
			if sess.Username != "" {
				item["username"] = sess.Username
			}
			if sess.Connected && sess.Authorized {
				item["status"] = "online"
			} else if !sess.Authorized {
				item["status"] = "offline"
			}
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// liveSessions fetches the worker's per-session state, tolerating a down worker.
func (s *Server) liveSessions(r *http.Request) map[string]tgworker.Session {
	ctx, cancel := s.workerCtx(r)
	defer cancel()
	sessions, err := s.worker.Sessions(ctx)
	if err != nil {
		return map[string]tgworker.Session{}
	}
	out := make(map[string]tgworker.Session, len(sessions))
	for _, sess := range sessions {
		out[sess.SessionID] = sess
	}
	return out
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
	}
	account, getErr := s.db.GetAccount(r.Context(), id)
	if getErr == nil && account.SessionID != "" {
		ctx, cancel := s.workerCtx(r)
		if err := s.worker.Logout(ctx, account.SessionID); err != nil {
			s.log.Warn("cannot logout worker session", "account", id, "session", account.SessionID, "error", err)
		}
		cancel()
	}
	if err := s.db.DeleteAccount(r.Context(), id); err != nil {
		if err == store.ErrNotFound {
			writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy tài khoản")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	s.db.Log(r.Context(), "info", "account", "Đã xóa tài khoản", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleImportSession imports one or more Telethon session strings, creating a
// separate account/session for each so many Telegram accounts can be added at
// once. Each line of the payload is one session string.
func (s *Server) handleImportSession(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Name          string   `json:"name"`
		SessionString string   `json:"sessionString"`
		Sessions      []string `json:"sessions"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	raw := append([]string{}, payload.Sessions...)
	if payload.SessionString != "" {
		raw = append(raw, payload.SessionString)
	}
	var lines []string
	for _, item := range raw {
		for _, line := range strings.Split(item, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	if len(lines) == 0 {
		writeError(w, http.StatusBadRequest, "missing_session", "Chưa nhập session string")
		return
	}
	if len(lines) > 500 {
		writeError(w, http.StatusBadRequest, "too_many_sessions", "Tối đa 500 session mỗi lần")
		return
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	baseName := strings.TrimSpace(payload.Name)
	imported := make([]map[string]any, 0, len(lines))
	failed := make([]map[string]any, 0)
	for i, line := range lines {
		sessionID := newSessionID()
		state, err := s.worker.AddSession(ctx, line, sessionID)
		if err != nil {
			failed = append(failed, map[string]any{"index": i + 1, "error": err.Error()})
			continue
		}
		name := baseName
		if name != "" && len(lines) > 1 {
			name = fmt.Sprintf("%s %d", baseName, i+1)
		}
		if name == "" {
			name = state.Username
		}
		if name == "" {
			name = fmt.Sprintf("Tài khoản %d", i+1)
		}
		account, err := s.db.CreateAccount(r.Context(), store.Account{
			Name: name, Phone: state.Phone, Status: "online",
			SessionID: state.Session, Username: state.Username, TGUserID: state.UserID,
		})
		if err != nil {
			failed = append(failed, map[string]any{"index": i + 1, "error": err.Error()})
			continue
		}
		imported = append(imported, map[string]any{
			"accountId": account.ID, "sessionId": state.Session,
			"username": state.Username, "userId": state.UserID,
		})
	}
	s.db.Log(r.Context(), "info", "account", "Đã nhập session Telegram", map[string]any{
		"imported": len(imported), "failed": len(failed),
	})
	status := http.StatusOK
	if len(imported) == 0 {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]any{
		"imported": imported,
		"failed":   failed,
		"total":    len(lines),
	})
}

// handleImportSessionDir starts a bulk .session import on the worker. Verifying
// each file opens a Telegram connection, so the worker runs it in the
// background; the client polls handleImportSessionDirResult for progress.
func (s *Server) handleImportSessionDir(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Directory string `json:"directory"`
		Limit     int    `json:"limit"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	directory := strings.TrimSpace(payload.Directory)
	if directory == "" {
		writeError(w, http.StatusBadRequest, "missing_directory", "Chưa nhập đường dẫn thư mục")
		return
	}
	if payload.Limit <= 0 || payload.Limit > 1000 {
		payload.Limit = 1000
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	job, err := s.worker.ImportSessionFiles(ctx, directory, payload.Limit)
	if err != nil {
		s.workerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobId": job.JobID, "status": job.Status, "total": job.Total, "done": 0,
	})
}

// handleImportSessionUpload accepts an uploaded archive (.zip, .7z, .rar, .tar,
// .gz, .bz2, .xz, .zst, .br) or .txt of session strings, forwards it to the
// worker, and starts the same background job used by directory imports.
func (s *Server) handleImportSessionUpload(w http.ResponseWriter, r *http.Request, _ string) {
	// Uploads can be large, so the body is not buffered in memory: the
	// multipart reader is streamed straight to the worker.
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing_file", "Chưa chọn tệp để nhập")
		return
	}
	defer file.Close()

	name := filepath.Base(header.Filename)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "upload.bin"
	}
	ctx, cancel := s.uploadCtx(r)
	defer cancel()
	job, err := s.worker.UploadSessionImport(ctx, name, file, header.Header.Get("Content-Type"))
	if err != nil {
		s.workerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobId": job.JobID, "status": job.Status, "total": job.Total, "done": 0, "fileName": name,
	})
}

// handleImportSessionDirResult polls a bulk import job and turns each finished
// file into an account once the worker reports progress.
func (s *Server) handleImportSessionDirResult(w http.ResponseWriter, r *http.Request, _ string) {
	jobID := r.PathValue("jobId")
	if jobID == "" {
		writeError(w, http.StatusBadRequest, "missing_job", "Thiếu mã tiến trình")
		return
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	result, err := s.worker.ImportSessionFilesStatus(ctx, jobID)
	if err != nil {
		s.workerError(w, err)
		return
	}

	existing, err := s.db.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "accounts_failed", err.Error())
		return
	}
	bySession := make(map[string]struct{}, len(existing))
	for _, a := range existing {
		if a.SessionID != "" {
			bySession[a.SessionID] = struct{}{}
		}
	}

	imported := make([]map[string]any, 0, len(result.Results))
	failed := make([]map[string]any, 0)
	for _, item := range result.Results {
		if !item.OK {
			failed = append(failed, map[string]any{
				"sessionId": item.SessionID, "source": item.Source, "error": item.Error,
				"sessionString": item.SessionString,
			})
			continue
		}
		if _, seen := bySession[item.SessionID]; seen {
			// Idempotent: polls repeat the same results, and re-importing a
			// folder must not report a valid session as a failure.
			imported = append(imported, map[string]any{
				"sessionId": item.SessionID, "username": item.Username, "userId": item.UserID,
				"phone": item.Phone, "sessionString": item.SessionString, "existing": true,
			})
			continue
		}
		name := item.Phone
		if name == "" {
			name = item.Username
		}
		if name == "" {
			name = item.SessionID
		}
		account, err := s.db.CreateAccount(r.Context(), store.Account{
			Name: name, Phone: item.Phone, Status: "online",
			SessionID: item.SessionID, Username: item.Username, TGUserID: item.UserID,
		})
		if err != nil {
			failed = append(failed, map[string]any{
				"sessionId": item.SessionID, "source": item.Source, "error": err.Error(),
				"sessionString": item.SessionString,
			})
			continue
		}
		bySession[item.SessionID] = struct{}{}
		imported = append(imported, map[string]any{
			"accountId": account.ID, "sessionId": item.SessionID,
			"username": item.Username, "userId": item.UserID, "phone": item.Phone,
			"sessionString": item.SessionString,
		})
	}
	s.db.Log(r.Context(), "info", "account", "Đã nhập session từ thư mục", map[string]any{
		"job": jobID, "imported": len(imported), "failed": len(failed),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"jobId":    jobID,
		"status":   result.Status,
		"done":     result.Done,
		"total":    result.Total,
		"imported": imported,
		"failed":   failed,
	})
}

// handleLoginStart registers (or reuses) an account and asks the worker to
// send a login code. The secret phone number is stored, never returned raw
// except masked.
func (s *Server) handleLoginStart(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Name  string `json:"name"`
		Phone string `json:"phone"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	payload.Name = strings.TrimSpace(payload.Name)
	payload.Phone = strings.TrimSpace(payload.Phone)
	if len(payload.Phone) < 6 {
		writeError(w, http.StatusBadRequest, "invalid_phone", "Số điện thoại không hợp lệ")
		return
	}
	if payload.Name == "" {
		payload.Name = payload.Phone
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	sessionID := newSessionID()
	state, err := s.worker.SendCode(ctx, payload.Phone, sessionID)
	if err != nil {
		s.workerError(w, err)
		return
	}
	if state.Session != "" {
		sessionID = state.Session
	}

	account, err := s.db.CreateAccount(r.Context(), store.Account{
		Name: payload.Name, Phone: payload.Phone, Status: "pending", SessionID: sessionID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "account_failed", err.Error())
		return
	}
	s.db.Log(r.Context(), "info", "account", "Đã gửi mã đăng nhập Telegram", map[string]any{
		"accountId": account.ID, "phone": maskPhone(payload.Phone),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"accountId": account.ID,
		"sessionId": state.Session,
		"stage":     state.Stage,
	})
}

func (s *Server) handleLoginCode(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		AccountID int64  `json:"accountId"`
		SessionID string `json:"sessionId"`
		Code      string `json:"code"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	ctx, cancel := s.workerCtx(r)
	defer cancel()
	state, err := s.worker.SignIn(ctx, strings.TrimSpace(payload.Code), payload.SessionID)
	if err != nil {
		s.db.Log(r.Context(), "error", "account", "Xác thực mã thất bại", map[string]any{"accountId": payload.AccountID})
		s.workerError(w, err)
		return
	}
	s.finishLogin(w, r, payload.AccountID, state, "Đăng nhập Telegram thành công")
}

func (s *Server) handleLoginPassword(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		AccountID int64  `json:"accountId"`
		SessionID string `json:"sessionId"`
		Password  string `json:"password"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	ctx, cancel := s.workerCtx(r)
	defer cancel()
	state, err := s.worker.Password(ctx, payload.Password, payload.SessionID)
	if err != nil {
		s.db.Log(r.Context(), "error", "account", "Xác thực 2FA thất bại", map[string]any{"accountId": payload.AccountID})
		s.workerError(w, err)
		return
	}
	s.finishLogin(w, r, payload.AccountID, state, "Đã vượt qua xác thực 2FA")
}

func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, accountID int64, state tgworker.AuthState, message string) {
	status := "pending"
	if state.Stage == "ready" {
		status = "online"
	}
	if accountID > 0 {
		if err := s.db.UpdateAccountAuth(r.Context(), accountID, state.Session, status, state.Username, state.UserID, state.Error); err != nil {
			s.log.Warn("cannot update account", "account", accountID, "error", err)
		}
	}
	s.db.Log(r.Context(), "info", "account", message, map[string]any{
		"accountId": accountID, "stage": state.Stage, "username": state.Username,
	})
	writeJSON(w, http.StatusOK, state)
}

// handleCheckAccountProxy verifies that a proxy can reach Telegram.
//
// The request may carry either an accountId (use the stored proxy), a raw
// proxy URL, or both — a raw proxy is checked first and then saved when an
// account is referenced. The check performs a real SOCKS5/HTTP CONNECT to
// api.telegram.org:443, so it reflects whether forwarding would work.
func (s *Server) handleCheckAccountProxy(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		AccountID int64  `json:"accountId"`
		Proxy     string `json:"proxy"`
		Target    string `json:"target"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}

	raw := strings.TrimSpace(payload.Proxy)
	var account store.Account
	if payload.AccountID > 0 {
		found, err := s.db.GetAccount(r.Context(), payload.AccountID)
		if err != nil {
			if err == store.ErrNotFound {
				writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy tài khoản")
				return
			}
			writeError(w, http.StatusInternalServerError, "account_failed", err.Error())
			return
		}
		account = found
		if raw == "" {
			raw = found.Proxy
		}
	}
	if raw == "" {
		writeError(w, http.StatusBadRequest, "missing_proxy", "Chưa nhập địa chỉ proxy")
		return
	}

	cfg, err := proxycheck.Parse(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_proxy", err.Error())
		return
	}

	timeout := 8 * time.Second
	if s.cfg.WorkerTimeout > 0 && s.cfg.WorkerTimeout < timeout {
		timeout = s.cfg.WorkerTimeout
	}
	result := proxycheck.Check(r.Context(), cfg, payload.Target, timeout)
	if result.OK && s.checker != nil && s.checker.Geo != nil {
		result.Geo = s.checker.Geo.Lookup(r.Context(), cfg.Host)
	}

	if account.ID > 0 {
		status := "offline"
		if result.OK {
			status = "online"
		}
		if err := s.db.SetAccountProxy(r.Context(), account.ID, cfg.Raw, status, time.Now().Unix()); err != nil {
			s.log.Warn("cannot save proxy state", "account", account.ID, "error", err)
		}
		level := "info"
		if !result.OK {
			level = "warn"
		}
		s.db.Log(r.Context(), level, "proxy", "Kiểm tra proxy "+cfg.Raw, map[string]any{
			"accountId": account.ID, "ok": result.OK, "latencyMs": result.LatencyMs,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"result": result})
}

func maskPhone(phone string) string {
	if len(phone) <= 4 {
		return "***"
	}
	return strings.Repeat("*", len(phone)-4) + phone[len(phone)-4:]
}

// newSessionID builds a unique per-account session name so several accounts
// can stay logged in at once without clobbering each other.
func newSessionID() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "acct-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "acct-" + hex.EncodeToString(buf)
}
