package proxycheck_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"devyn/backend/internal/proxycheck"
)

func TestNormalizeLineFormats(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"socks5://1.2.3.4:1080", "socks5://1.2.3.4:1080"},
		{"http://1.2.3.4:8080", "http://1.2.3.4:8080"},
		{"1.2.3.4:1080", "socks5://1.2.3.4:1080"},
		{"1.2.3.4:1080:user:pass", "socks5://user:pass@1.2.3.4:1080"},
		{"user:pass@1.2.3.4:1080", "socks5://user:pass@1.2.3.4:1080"},
		{"  socks5://9.9.9.9:1080  ", "socks5://9.9.9.9:1080"},
		{"socks5://9.9.9.9:1080 # comment", "socks5://9.9.9.9:1080"},
		{"proxy.local:1080", "socks5://proxy.local:1080"},
	}
	for _, tc := range cases {
		got, err := proxycheck.NormalizeLine(tc.in)
		if err != nil {
			t.Errorf("NormalizeLine(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeLineRejects(t *testing.T) {
	for _, bad := range []string{"", "   ", "not a proxy", "1.2.3.4", "1.2.3.4:99999", "ftp://1.2.3.4:21"} {
		if got, err := proxycheck.NormalizeLine(bad); err == nil {
			t.Errorf("NormalizeLine(%q) = %q, want error", bad, got)
		}
	}
}

func TestParseListDeduplicatesAndCounts(t *testing.T) {
	text := strings.Join([]string{
		"1.2.3.4:1080",
		"socks5://1.2.3.4:1080",
		"5.6.7.8:1080",
		"",
		"garbage line here",
		"5.6.7.8:1080",
	}, "\n")

	entries, stats := proxycheck.ParseList(text)
	if stats.Total != 5 {
		t.Fatalf("total = %d, want 5", stats.Total)
	}
	if stats.Unique != 2 {
		t.Fatalf("unique = %d, want 2 (%+v)", stats.Unique, entries)
	}
	if stats.Duplicates != 2 {
		t.Fatalf("duplicates = %d, want 2", stats.Duplicates)
	}
	if stats.Invalid != 1 {
		t.Fatalf("invalid = %d, want 1", stats.Invalid)
	}
	if entries[0].URL != "socks5://1.2.3.4:1080" || entries[1].URL != "socks5://5.6.7.8:1080" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Original != "1.2.3.4:1080" {
		t.Fatalf("original = %q", entries[0].Original)
	}
}

func TestParseListHandlesCRLF(t *testing.T) {
	entries, stats := proxycheck.ParseList("1.1.1.1:1080\r\n2.2.2.2:1080\r\n")
	if stats.Unique != 2 || len(entries) != 2 {
		t.Fatalf("stats=%+v entries=%+v", stats, entries)
	}
}

func TestDedupe(t *testing.T) {
	entries, dropped := proxycheck.Dedupe([]string{
		"socks5://1.1.1.1:1080",
		"1.1.1.1:1080",
		"nonsense",
		"2.2.2.2:1080",
	})
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	if dropped != 2 {
		t.Fatalf("dropped = %d, want 2 (1 duplicate + 1 invalid)", dropped)
	}
}

func TestStrengthRatings(t *testing.T) {
	cases := []struct {
		result proxycheck.Result
		want   string
	}{
		{proxycheck.Result{OK: false}, "dead"},
		{proxycheck.Result{OK: true, LatencyMs: 120}, "strong"},
		{proxycheck.Result{OK: true, LatencyMs: 400}, "strong"},
		{proxycheck.Result{OK: true, LatencyMs: 650}, "medium"},
		{proxycheck.Result{OK: true, LatencyMs: 5000}, "weak"},
	}
	for _, tc := range cases {
		if got := proxycheck.Strength(tc.result); got != tc.want {
			t.Errorf("Strength(%+v) = %q, want %q", tc.result, got, tc.want)
		}
	}
}

// stubChecker records calls and returns canned results.
type stubChecker struct {
	delay   time.Duration
	results map[string]bool
}

func (s *stubChecker) Check(ctx context.Context, cfg proxycheck.Config, _ string) proxycheck.Result {
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	ok := s.results[cfg.Addr()]
	return proxycheck.Result{OK: ok, Host: cfg.Host, Port: cfg.Port, LatencyMs: 10}
}

func TestCheckManyPreservesOrderAndConcurrency(t *testing.T) {
	checker := &stubChecker{delay: 30 * time.Millisecond, results: map[string]bool{
		"1.1.1.1:1080": true,
		"2.2.2.2:1080": false,
		"3.3.3.3:1080": true,
	}}
	urls := []string{"socks5://1.1.1.1:1080", "socks5://2.2.2.2:1080", "socks5://3.3.3.3:1080", "bad"}
	started := time.Now()
	results := proxycheck.CheckMany(context.Background(), checker, urls, 4)
	elapsed := time.Since(started)

	if len(results) != 4 {
		t.Fatalf("results = %d", len(results))
	}
	if !results[0].OK || results[1].OK || !results[2].OK {
		t.Fatalf("order/values wrong: %+v", results)
	}
	if results[3].Kind != "invalid" {
		t.Fatalf("invalid entry = %+v", results[3])
	}
	// Four parallel 30ms checks should finish well under the serial 120ms.
	if elapsed > 110*time.Millisecond {
		t.Fatalf("checks look serial: %v", elapsed)
	}
}

func TestFlagEmoji(t *testing.T) {
	geo := &proxycheck.GeoClient{}
	// Exercise the exported path indirectly via Lookup for a private address.
	info := geo.Lookup(context.Background(), "127.0.0.1")
	if info == nil || info.CountryCode != "LO" {
		t.Fatalf("loopback geo = %+v", info)
	}
	if info.Flag == "" {
		t.Fatalf("loopback flag empty")
	}
}

func TestGeoSkipsPrivate(t *testing.T) {
	geo := proxycheck.NewGeoClient()
	for _, host := range []string{"10.1.2.3", "192.168.1.1", "172.16.0.1", "::1"} {
		info := geo.Lookup(context.Background(), host)
		if info == nil || info.CountryCode != "LO" {
			t.Fatalf("%s geo = %+v", host, info)
		}
	}
}

func TestLookupManyResolvesInOneBatchRequest(t *testing.T) {
	var calls atomic.Int32
	var queried atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body []struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			return
		}
		queried.Add(int32(len(body)))
		w.Header().Set("Content-Type", "application/json")
		rows := make([]map[string]any, 0, len(body))
		for _, item := range body {
			rows = append(rows, map[string]any{
				"status": "success", "country": "Japan", "countryCode": "JP",
				"city": "Tokyo", "isp": "Example", "query": item.Query,
			})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	t.Cleanup(server.Close)

	geo := proxycheck.NewGeoClient()
	geo.BatchEndpoint = server.URL

	hosts := []string{"1.1.1.1", "2.2.2.2", "1.1.1.1", "10.0.0.5"}
	found := geo.LookupMany(context.Background(), hosts)

	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want 1 batch call", calls.Load())
	}
	if queried.Load() != 2 {
		t.Fatalf("queried = %d, want 2 unique public IPs", queried.Load())
	}
	for _, host := range []string{"1.1.1.1", "2.2.2.2"} {
		if info := found[host]; info == nil || info.CountryCode != "JP" || info.Flag == "" {
			t.Fatalf("%s geo = %+v", host, info)
		}
	}
	if info := found["10.0.0.5"]; info == nil || info.CountryCode != "LO" {
		t.Fatalf("private geo = %+v", info)
	}

	// The cache makes a second pass free.
	if again := geo.LookupMany(context.Background(), hosts[:2]); len(again) != 2 {
		t.Fatalf("cached lookup = %v", again)
	}
	if calls.Load() != 1 {
		t.Fatalf("cached lookup hit the provider: %d calls", calls.Load())
	}
}

func TestLookupManyCapsChunkAt100(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body []struct {
			Query string `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body) > 100 {
			t.Errorf("chunk too large: %d", len(body))
		}
		rows := make([]map[string]any, 0, len(body))
		for _, item := range body {
			rows = append(rows, map[string]any{
				"status": "success", "country": "Vietnam", "countryCode": "VN", "query": item.Query,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	}))
	t.Cleanup(server.Close)

	geo := proxycheck.NewGeoClient()
	geo.BatchEndpoint = server.URL

	hosts := make([]string, 250)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("8.8.%d.%d", i/250, i%250)
	}
	found := geo.LookupMany(context.Background(), hosts)
	if len(found) != 250 {
		t.Fatalf("resolved = %d, want 250", len(found))
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3 chunks", calls.Load())
	}
}

func TestDefaultCheckerAttachesGeoOnSuccess(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSocks(conn)
		}
	}()

	checker := proxycheck.NewChecker(2*time.Second, proxycheck.NewGeoClient())
	cfg, err := proxycheck.Parse("socks5://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	result := checker.Check(context.Background(), cfg, "")
	if !result.OK {
		t.Fatalf("check failed: %+v", result)
	}
	if result.Geo == nil {
		t.Fatal("expected geo info for successful check")
	}
	if result.Geo.CountryCode != "LO" {
		t.Fatalf("loopback should be local, got %+v", result.Geo)
	}
}

func TestDefaultCheckerSkipsGeoOnFailure(t *testing.T) {
	checker := proxycheck.NewChecker(300*time.Millisecond, proxycheck.NewGeoClient())
	cfg, err := proxycheck.Parse("socks5://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	result := checker.Check(context.Background(), cfg, "")
	if result.OK || result.Geo != nil {
		t.Fatalf("result = %+v", result)
	}
}

// serveSocks answers SOCKS5 with success once.
func serveSocks(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, 2)
	if _, err := readFull(conn, header); err != nil {
		return
	}
	if _, err := readFull(conn, make([]byte, int(header[1]))); err != nil {
		return
	}
	conn.Write([]byte{0x05, 0x00})
	request := make([]byte, 4)
	if _, err := readFull(conn, request); err != nil {
		return
	}
	switch request[3] {
	case 0x01:
		readFull(conn, make([]byte, 6))
	case 0x03:
		length := make([]byte, 1)
		readFull(conn, length)
		readFull(conn, make([]byte, int(length[0])+2))
	case 0x04:
		readFull(conn, make([]byte, 18))
	}
	conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x1F, 0x90})
	time.Sleep(20 * time.Millisecond)
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
