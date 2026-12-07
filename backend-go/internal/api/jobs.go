package api

import (
	"net/http"
	"strconv"
	"strings"

	"devyn/backend/internal/store"
)

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request, _ string) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			limit = parsed
		}
	}
	list, err := s.db.ListJobs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "jobs_failed", err.Error())
		return
	}
	active := s.runner.ActiveJobs()
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs":       list,
		"activeJob":  s.runner.Active(),
		"activeJobs": active,
	})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
	}
	job, err := s.db.GetJob(r.Context(), id)
	if err != nil {
		if err == store.ErrNotFound {
			writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy tác vụ")
			return
		}
		writeError(w, http.StatusInternalServerError, "job_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

type createJobPayload struct {
	AccountID  int64    `json:"accountId"`
	Source     string   `json:"source"`
	Targets    []string `json:"targets"`
	Mode       string   `json:"mode"`
	FetchLast  int      `json:"fetchLast"`
	MessageIDs []int    `json:"messageIds"`
	Options    struct {
		JoinTargets bool `json:"joinTargets"`
		DropAuthor  bool `json:"dropAuthor"`
		Silent      bool `json:"silent"`
		StopOnError bool `json:"stopOnError"`
		DelaySecs   int  `json:"delaySeconds"`
	} `json:"options"`
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request, _ string) {
	var payload createJobPayload
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	payload.Source = strings.TrimSpace(payload.Source)
	if payload.Source == "" {
		writeError(w, http.StatusBadRequest, "invalid_source", "Cần nhập nguồn tin nhắn")
		return
	}

	seen := map[string]bool{}
	targets := make([]string, 0, len(payload.Targets))
	for _, t := range payload.Targets {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_targets", "Cần ít nhất một nhóm đích")
		return
	}
	if len(targets) > 200 {
		writeError(w, http.StatusBadRequest, "too_many_targets", "Tối đa 200 nhóm mỗi tác vụ")
		return
	}

	mode := payload.Mode
	if mode != "ids" {
		mode = "last"
	}
	fetchLast := payload.FetchLast
	if mode == "ids" {
		if len(payload.MessageIDs) == 0 {
			writeError(w, http.StatusBadRequest, "invalid_ids", "Danh sách ID tin nhắn trống")
			return
		}
		fetchLast = 0
	} else {
		if fetchLast < 1 {
			fetchLast = 1
		}
		if fetchLast > 100 {
			fetchLast = 100
		}
	}

	delay := payload.Options.DelaySecs
	if delay <= 0 {
		delay = s.cfg.DefaultDelaySeconds
	}
	if delay > 600 {
		delay = 600
	}

	accounts, err := s.db.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "accounts_failed", err.Error())
		return
	}
	if len(accounts) == 0 {
		writeError(w, http.StatusConflict, "no_account", "Chưa có tài khoản Telegram. Hãy đăng nhập ở trang Accounts.")
		return
	}
	accountID := payload.AccountID
	if accountID == 0 {
		for _, a := range accounts {
			if a.Status == "online" && a.SessionID != "" {
				accountID = a.ID
				break
			}
		}
		if accountID == 0 {
			accountID = accounts[0].ID
		}
	}
	var account *store.Account
	for i := range accounts {
		if accounts[i].ID == accountID {
			account = &accounts[i]
			break
		}
	}
	if account == nil {
		writeError(w, http.StatusBadRequest, "unknown_account", "Tài khoản không tồn tại")
		return
	}
	if account.SessionID == "" {
		writeError(w, http.StatusConflict, "account_offline", "Tài khoản chưa đăng nhập Telegram")
		return
	}

	jobTargets := make([]store.JobTarget, 0, len(targets))
	for _, t := range targets {
		jobTargets = append(jobTargets, store.JobTarget{Target: t})
	}
	job, err := s.db.CreateJob(r.Context(), store.Job{
		AccountID:  accountID,
		Source:     payload.Source,
		Mode:       mode,
		FetchLast:  fetchLast,
		MessageIDs: payload.MessageIDs,
		Options: store.JobOptions{
			JoinTargets: payload.Options.JoinTargets,
			DropAuthor:  payload.Options.DropAuthor,
			Silent:      payload.Options.Silent,
			StopOnError: payload.Options.StopOnError,
			DelaySecs:   delay,
		},
		Targets: jobTargets,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "job_failed", err.Error())
		return
	}
	s.db.Log(r.Context(), "info", "job", "Đã tạo tác vụ", map[string]any{
		"jobId": job.ID, "source": job.Source, "targets": len(targets),
	})
	s.runner.Notify()
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
	}
	job, err := s.db.GetJob(r.Context(), id)
	if err != nil {
		if err == store.ErrNotFound {
			writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy tác vụ")
			return
		}
		writeError(w, http.StatusInternalServerError, "job_failed", err.Error())
		return
	}
	switch job.Status {
	case store.JobPending:
		if err := s.db.MarkJobFinished(r.Context(), id, store.JobCanceled, "đã hủy trước khi chạy"); err != nil {
			writeError(w, http.StatusInternalServerError, "cancel_failed", err.Error())
			return
		}
	case store.JobRunning:
		if !s.runner.Cancel(id) {
			writeError(w, http.StatusConflict, "not_running", "Tác vụ không do tiến trình này quản lý")
			return
		}
	default:
		writeError(w, http.StatusConflict, "already_finished", "Tác vụ đã kết thúc")
		return
	}
	s.db.Log(r.Context(), "warn", "job", "Yêu cầu hủy tác vụ", map[string]any{"jobId": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, _ string) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil {
			limit = parsed
		}
	}
	logs, err := s.db.ListLogs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "logs_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}
