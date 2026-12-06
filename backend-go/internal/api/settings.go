package api

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const (
	settingAPIID   = "telegram_api_id"
	settingAPIHash = "telegram_api_hash"
)

var apiHashPattern = regexp.MustCompile(`^[0-9a-fA-F]{16,64}$`)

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

// handleWorkerConfig returns the worker's Telegram API credential state.
func (s *Server) handleWorkerConfig(w http.ResponseWriter, r *http.Request, _ string) {
	ctx, cancel := s.workerCtx(r)
	defer cancel()
	cfg, err := s.worker.Config(ctx)
	if err != nil {
		s.workerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

// handleSaveCredentials validates API ID/Hash, stores them, pushes them to the
// worker and returns the new state. The hash is only ever echoed masked.
func (s *Server) handleSaveCredentials(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		APIID   int64  `json:"apiId"`
		APIHash string `json:"apiHash"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	apiHash := strings.TrimSpace(payload.APIHash)
	if payload.APIID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_api_id", "API ID phải là số dương")
		return
	}
	if !apiHashPattern.MatchString(apiHash) {
		writeError(w, http.StatusBadRequest, "invalid_api_hash", "API Hash phải là chuỗi hex 32 ký tự (my.telegram.org)")
		return
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	cfg, err := s.worker.SetConfig(ctx, payload.APIID, apiHash)
	if err != nil {
		s.workerError(w, err)
		return
	}
	if err := s.db.SetSetting(r.Context(), settingAPIID, strconv.FormatInt(payload.APIID, 10)); err != nil {
		s.log.Warn("cannot persist api id", "error", err)
	}
	if err := s.db.SetSetting(r.Context(), settingAPIHash, apiHash); err != nil {
		s.log.Warn("cannot persist api hash", "error", err)
	}
	s.db.Log(r.Context(), "info", "settings", "Đã lưu API ID/Hash Telegram", map[string]any{"apiId": payload.APIID})
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

// SyncCredentials pushes any credentials saved in the database back to the
// worker at boot, so a wiped worker session directory still works.
func (s *Server) SyncCredentials(base context.Context) {
	idRaw, ok, err := s.db.GetSetting(base, settingAPIID)
	if err != nil || !ok {
		return
	}
	hash, ok, err := s.db.GetSetting(base, settingAPIHash)
	if err != nil || !ok || hash == "" {
		return
	}
	apiID, err := strconv.ParseInt(idRaw, 10, 64)
	if err != nil || apiID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(base, s.cfg.WorkerTimeout)
	defer cancel()
	if _, err := s.worker.SetConfig(ctx, apiID, hash); err != nil {
		s.log.Warn("cannot sync api credentials to worker", "error", err)
	}
}
