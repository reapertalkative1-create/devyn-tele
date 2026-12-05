package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"devyn/backend/internal/store"
)

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request, _ string) {
	channels, err := s.db.ListChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "channels_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Name string `json:"name"`
		Ref  string `json:"ref"`
		Kind string `json:"kind"`
		Note string `json:"note"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	payload.Ref = strings.TrimSpace(payload.Ref)
	if payload.Ref == "" {
		writeError(w, http.StatusBadRequest, "invalid_ref", "Cần nhập @username hoặc link nhóm")
		return
	}
	if payload.Name == "" {
		payload.Name = payload.Ref
	}
	switch payload.Kind {
	case "group", "channel", "invite":
	default:
		payload.Kind = "group"
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	peer, err := s.worker.Resolve(ctx, payload.Ref)
	status := "unknown"
	var members int64
	if err == nil {
		status = "resolved"
		members = peer.MemberCount
		if payload.Name == payload.Ref && peer.Title != "" {
			payload.Name = peer.Title
		}
		if peer.Kind == "channel" || peer.Kind == "group" {
			payload.Kind = peer.Kind
		}
	}

	channel, createErr := s.db.CreateChannel(r.Context(), store.Channel{
		Name: payload.Name, Ref: payload.Ref, Kind: payload.Kind, Note: payload.Note,
		Status: status, MemberCount: members,
	})
	if createErr != nil {
		if strings.Contains(createErr.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "duplicate_ref", "Nhóm/kênh này đã tồn tại")
			return
		}
		writeError(w, http.StatusInternalServerError, "channel_failed", createErr.Error())
		return
	}
	s.db.Log(r.Context(), "info", "channel", fmt.Sprintf("Đã thêm kênh %s", channel.Ref), map[string]any{"id": channel.ID})
	writeJSON(w, http.StatusOK, channel)
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
	}
	if err := s.db.DeleteChannel(r.Context(), id); err != nil {
		if err == store.ErrNotFound {
			writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy kênh")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	s.db.Log(r.Context(), "info", "channel", "Đã xóa kênh", map[string]any{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCheckChannel(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_id", "ID không hợp lệ")
		return
	}
	channels, err := s.db.ListChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "channels_failed", err.Error())
		return
	}
	var target *store.Channel
	for i := range channels {
		if channels[i].ID == id {
			target = &channels[i]
			break
		}
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "not_found", "Không tìm thấy kênh")
		return
	}

	ctx, cancel := s.workerCtx(r)
	defer cancel()
	peer, err := s.worker.Resolve(ctx, target.Ref)
	if err != nil {
		_ = s.db.UpdateChannelCheck(r.Context(), id, target.Name, target.Kind, "unreachable", target.MemberCount)
		s.workerError(w, err)
		return
	}
	status := "resolved"
	if strings.TrimSpace(peer.Kind) == "channel" || strings.TrimSpace(peer.Kind) == "group" {
		target.Kind = peer.Kind
	}
	if peer.Title != "" {
		target.Name = peer.Title
	}
	if err := s.db.UpdateChannelCheck(r.Context(), id, target.Name, target.Kind, status, peer.MemberCount); err != nil {
		writeError(w, http.StatusInternalServerError, "update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "peer": peer, "status": status})
}
