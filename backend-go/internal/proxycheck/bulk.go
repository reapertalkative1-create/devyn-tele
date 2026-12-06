package proxycheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
)

// Entry is one proxy line after normalisation.
type Entry struct {
	Original string `json:"original"`
	URL      string `json:"url"`
}

// ListStats summarises what a text import produced.
type ListStats struct {
	Total      int `json:"total"`
	Unique     int `json:"unique"`
	Duplicates int `json:"duplicates"`
	Invalid    int `json:"invalid"`
}

// Line is a single input line after normalisation, kept even when it is a
// duplicate or invalid so the UI can show the raw list faithfully.
type Line struct {
	Original  string `json:"original"`
	URL       string `json:"url,omitempty"`
	Valid     bool   `json:"valid"`
	Duplicate bool   `json:"duplicate"`
	Error     string `json:"error,omitempty"`
}

// ParseLines normalises every non-empty line and flags duplicates and errors.
// Unlike ParseList it preserves all lines and their original order.
func ParseLines(text string) ([]Line, ListStats) {
	var stats ListStats
	seen := make(map[string]struct{}, 64)
	lines := make([]Line, 0, 64)

	for _, raw := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		stats.Total++
		url, err := NormalizeLine(trimmed)
		if err != nil {
			stats.Invalid++
			lines = append(lines, Line{Original: trimmed, Valid: false, Error: err.Error()})
			continue
		}
		line := Line{Original: trimmed, URL: url, Valid: true}
		if _, exists := seen[url]; exists {
			stats.Duplicates++
			line.Duplicate = true
		} else {
			seen[url] = struct{}{}
			stats.Unique++
		}
		lines = append(lines, line)
	}
	return lines, stats
}

// NormalizeLine turns one line from a proxy list into a canonical proxy URL.
//
// Supported shapes, all of which appear in real-world proxy dumps:
//
//	socks5://host:port
//	http://user:pass@host:port
//	host:port
//	host:port:user:pass
//	user:pass@host:port
//	host:port@user:pass
func NormalizeLine(raw string) (string, error) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return "", errors.New("dòng trống")
	}
	// Strip inline comments and common list noise.
	if idx := strings.IndexAny(line, "#"); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	line = strings.Trim(line, " \t\r,;\"'")
	if line == "" {
		return "", errors.New("dòng trống")
	}
	if strings.ContainsAny(line, " \t") && !strings.Contains(line, "://") {
		return "", errors.New("dòng chứa nhiều cột")
	}

	switch {
	case strings.Contains(line, "://"):
		cfg, err := Parse(line)
		if err != nil {
			return "", err
		}
		return canonical(cfg), nil

	case strings.Contains(line, "@"):
		// user:pass@host:port
		creds, hostport, ok := strings.Cut(line, "@")
		if !ok || !strings.Contains(hostport, ":") {
			return "", errors.New("thiếu cổng")
		}
		user, pass, _ := strings.Cut(creds, ":")
		return buildURL("socks5", user, pass, hostport)

	case strings.Count(line, ":") == 1:
		return buildURL("socks5", "", "", line)

	case strings.Count(line, ":") == 3:
		// host:port:user:pass
		parts := strings.Split(line, ":")
		hostport := parts[0] + ":" + parts[1]
		return buildURL("socks5", parts[2], parts[3], hostport)

	case strings.Count(line, ":") == 2:
		// Ambiguous (host:port:x or IPv6 without brackets). Try host:port first.
		parts := strings.Split(line, ":")
		if strings.EqualFold(parts[0], "socks5") || strings.EqualFold(parts[0], "socks4") {
			return "", errors.New("thiếu host")
		}
		return buildURL("socks5", "", "", parts[0]+":"+parts[1])

	default:
		// A bare host with no port is ambiguous and usually list noise.
		return "", errors.New("thiếu cổng (cần dạng host:port)")
	}
}

func buildURL(kind, user, pass, hostport string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(hostport))
	if err != nil {
		return "", errors.New("địa chỉ phải có dạng host:port")
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errors.New("thiếu host")
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", errors.New("cổng không hợp lệ")
	}
	cfg, err := Parse(fmt.Sprintf("%s://%s", kind, net.JoinHostPort(host, port)))
	if err != nil {
		return "", err
	}
	if user != "" {
		cfg.Username = user
		cfg.Password = pass
	}
	return canonical(cfg), nil
}

func canonical(cfg Config) string {
	auth := ""
	if cfg.Username != "" {
		auth = cfg.Username
		if cfg.Password != "" {
			auth += ":" + cfg.Password
		}
		auth += "@"
	}
	return fmt.Sprintf("%s://%s%s", cfg.Kind, auth, cfg.Addr())
}

// ParseList normalises every line, removes blanks and trailing CR, and keeps
// only the first occurrence of each proxy. The returned entries preserve the
// original spelling for display while URL is the canonical form.
func ParseList(text string) ([]Entry, ListStats) {
	lines, stats := ParseLines(text)
	entries := make([]Entry, 0, stats.Unique)
	for _, line := range lines {
		if !line.Valid || line.Duplicate {
			continue
		}
		entries = append(entries, Entry{Original: line.Original, URL: line.URL})
	}
	return entries, stats
}

// Dedupe removes duplicate URLs from a slice of arbitrary proxy strings,
// returning both the kept entries and how many were dropped.
func Dedupe(values []string) ([]Entry, int) {
	entries, stats := ParseList(strings.Join(values, "\n"))
	return entries, stats.Duplicates + stats.Invalid
}

// CheckMany runs checks concurrently with a bounded worker pool. The order of
// results matches the order of the input entries. Each input is normalised
// first, so plain host:port lines are accepted too.
func CheckMany(ctx context.Context, checker Checker, urls []string, concurrency int) []Result {
	if concurrency < 1 {
		concurrency = 8
	}
	if concurrency > 32 {
		concurrency = 32
	}
	results := make([]Result, len(urls))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for index, raw := range urls {
		wg.Add(1)
		go func(i int, value string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			normalized, err := NormalizeLine(value)
			if err != nil {
				results[i] = Result{Kind: "invalid", Message: err.Error()}
				return
			}
			cfg, err := Parse(normalized)
			if err != nil {
				results[i] = Result{Kind: "invalid", Message: err.Error()}
				return
			}
			results[i] = checker.Check(ctx, cfg, "")
		}(index, raw)
	}
	wg.Wait()
	return results
}

// CheckBatch is CheckMany plus a single batched geolocation pass. Handshakes run
// concurrently, then every working proxy host is resolved in one provider
// request, which keeps location data on slow proxies instead of dropping it to
// a rate limit.
func CheckBatch(ctx context.Context, checker *DefaultChecker, urls []string, concurrency int) []Result {
	results := make([]Result, len(urls))
	if checker == nil {
		return CheckMany(ctx, noopChecker{}, urls, concurrency)
	}
	if concurrency < 1 {
		concurrency = 8
	}
	if concurrency > 32 {
		concurrency = 32
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for index, raw := range urls {
		wg.Add(1)
		go func(i int, value string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			normalized, err := NormalizeLine(value)
			if err != nil {
				results[i] = Result{Kind: "invalid", Message: err.Error()}
				return
			}
			cfg, err := Parse(normalized)
			if err != nil {
				results[i] = Result{Kind: "invalid", Message: err.Error()}
				return
			}
			results[i] = checker.CheckHandshake(ctx, cfg, "")
		}(index, raw)
	}
	wg.Wait()

	if checker.Geo != nil {
		hosts := make([]string, 0, len(results))
		seen := make(map[string]struct{}, len(results))
		for _, result := range results {
			if !result.OK || result.Host == "" {
				continue
			}
			if _, ok := seen[result.Host]; ok {
				continue
			}
			seen[result.Host] = struct{}{}
			hosts = append(hosts, result.Host)
		}
		located := checker.Geo.LookupMany(ctx, hosts)
		for i := range results {
			if !results[i].OK {
				continue
			}
			if info := located[results[i].Host]; info != nil {
				results[i].Geo = info
			}
		}
	}
	return results
}

type noopChecker struct{}

func (noopChecker) Check(ctx context.Context, cfg Config, target string) Result {
	return Result{Kind: cfg.Kind, Host: cfg.Host, Port: cfg.Port}
}
