package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"devyn/backend/internal/proxycheck"
)

// maxProxyBatch bounds a single bulk check. Large enough for real proxy dumps
// while still preventing an unbounded request from exhausting connections.
const maxProxyBatch = 10000

// handleParseProxies normalises a pasted proxy list. It reports totals plus how
// many lines were duplicates or invalid, and returns unique entries alongside
// every normalised line so the UI can honour its dedupe toggle.
func (s *Server) handleParseProxies(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}
	entries, stats := proxycheck.ParseList(payload.Text)
	lines, _ := proxycheck.ParseLines(payload.Text)
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"lines":   lines,
		"stats":   stats,
	})
}

// handleCheckProxies checks many proxies concurrently and reports ping, country
// and strength for each. Results keep the input order.
func (s *Server) handleCheckProxies(w http.ResponseWriter, r *http.Request, _ string) {
	var payload struct {
		Proxies     []string `json:"proxies"`
		Target      string   `json:"target"`
		Concurrency int      `json:"concurrency"`
	}
	if err := decodeJSON(r, &payload); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Dữ liệu không hợp lệ")
		return
	}

	values := make([]string, 0, len(payload.Proxies))
	for _, raw := range payload.Proxies {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			values = append(values, trimmed)
		}
	}
	if len(values) == 0 {
		writeError(w, http.StatusBadRequest, "missing_proxies", "Danh sách proxy trống")
		return
	}
	if len(values) > maxProxyBatch {
		writeError(w, http.StatusBadRequest, "too_many_proxies",
			"Tối đa "+strconv.Itoa(maxProxyBatch)+" proxy mỗi lần kiểm tra")
		return
	}

	started := time.Now()
	results := proxycheck.CheckBatch(r.Context(), s.checker, values, payload.Concurrency)

	type row struct {
		Proxy    string            `json:"proxy"`
		Result   proxycheck.Result `json:"result"`
		Strength string            `json:"strength"`
	}
	rows := make([]row, len(results))
	alive, dead := 0, 0
	for i, result := range results {
		rows[i] = row{Proxy: values[i], Result: result, Strength: proxycheck.Strength(result)}
		if result.OK {
			alive++
		} else {
			dead++
		}
	}

	s.db.Log(r.Context(), "info", "proxy", "Kiểm tra hàng loạt proxy", map[string]any{
		"total": len(values), "alive": alive, "dead": dead,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"results":   rows,
		"total":     len(values),
		"alive":     alive,
		"dead":      dead,
		"elapsedMs": time.Since(started).Milliseconds(),
	})
}
