package api

import (
	"net/http"
	"strconv"
	"strings"

	"devyn/backend/internal/store"
	"devyn/backend/internal/tgworker"
)

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request, _ string) {
	accounts, err := s.db.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "accounts_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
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
	state, err := s.worker.SendCode(ctx, payload.Phone, "")
	if err != nil {
		s.workerError(w, err)
		return
	}

	account, err := s.db.CreateAccount(r.Context(), store.Account{
		Name: payload.Name, Phone: payload.Phone, Status: "pending", SessionID: state.Session,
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

func maskPhone(phone string) string {
	if len(phone) <= 4 {
		return "***"
	}
	return strings.Repeat("*", len(phone)-4) + phone[len(phone)-4:]
}
