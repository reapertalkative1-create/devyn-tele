package api

import (
	"net/http"

	"devyn/backend/internal/store"
)

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, _ string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"environment":  s.cfg.Env,
		"defaultDelay": s.cfg.DefaultDelaySeconds,
		"maxPerMinute": s.cfg.MaxPerMinute,
		"workerUrl":    s.cfg.WorkerURL,
		"sessionTtl":   int(s.cfg.SessionTTL.Seconds()),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		DefaultDelay *int `json:"defaultDelay"`
		MaxPerMinute *int `json:"maxPerMinute"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	if payload.DefaultDelay != nil {
		if *payload.DefaultDelay < 0 || *payload.DefaultDelay > 600 {
			writeError(w, http.StatusBadRequest, "invalid_delay", "Thời gian nghỉ phải trong khoảng 0-600 giây")
			return
		}
		s.cfg.DefaultDelaySeconds = *payload.DefaultDelay
	}
	if payload.MaxPerMinute != nil {
		if *payload.MaxPerMinute < 1 || *payload.MaxPerMinute > 120 {
			writeError(w, http.StatusBadRequest, "invalid_rate", "Giới hạn mỗi phút phải trong khoảng 1-120")
			return
		}
		s.cfg.MaxPerMinute = *payload.MaxPerMinute
	}
	s.db.Log(r.Context(), "info", "settings", "Đã cập nhật cấu hình", map[string]any{
		"defaultDelay": s.cfg.DefaultDelaySeconds, "maxPerMinute": s.cfg.MaxPerMinute,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"environment":  s.cfg.Env,
		"defaultDelay": s.cfg.DefaultDelaySeconds,
		"maxPerMinute": s.cfg.MaxPerMinute,
		"workerUrl":    s.cfg.WorkerURL,
	})
}

func (s *Server) handleWorkerStatus(w http.ResponseWriter, r *http.Request, _ string) {
	ctx, cancel := s.workerCtx(r)
	defer cancel()
	status, err := s.worker.Status(ctx)
	if err != nil {
		s.workerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"worker": status})
}

var _ = store.JobPending
