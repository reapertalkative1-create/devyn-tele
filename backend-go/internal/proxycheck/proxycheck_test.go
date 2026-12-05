package proxycheck_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"devyn/backend/internal/proxycheck"
)

func TestParse(t *testing.T) {
	cases := []struct {
		raw     string
		wantErr bool
		kind    proxycheck.Kind
		host    string
		port    int
		tls     bool
	}{
		{raw: "socks5://127.0.0.1:1080", kind: proxycheck.KindSOCKS5, host: "127.0.0.1", port: 1080},
		{raw: "socks5h://u:p@proxy.local:9050", kind: proxycheck.KindSOCKS5, host: "proxy.local", port: 9050},
		{raw: "http://user:pa%40ss@10.0.0.1:3128", kind: proxycheck.KindHTTP, host: "10.0.0.1", port: 3128},
		{raw: "https://proxy.example.com", kind: proxycheck.KindHTTP, host: "proxy.example.com", port: 8080, tls: true},
		{raw: "127.0.0.1:1080", kind: proxycheck.KindSOCKS5, host: "127.0.0.1", port: 1080},
		{raw: "socks5://proxy.local", kind: proxycheck.KindSOCKS5, host: "proxy.local", port: 1080},
		{raw: "", wantErr: true},
		{raw: "ftp://proxy:21", wantErr: true},
		{raw: "socks5://:1080", wantErr: true},
		{raw: "socks5://host:99999", wantErr: true},
	}
	for _, tc := range cases {
		cfg, err := proxycheck.Parse(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("Parse(%q) = nil error, want failure", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.raw, err)
			continue
		}
		if cfg.Kind != tc.kind || cfg.Host != tc.host || cfg.Port != tc.port || cfg.TLS != tc.tls {
			t.Errorf("Parse(%q) = %+v, want kind=%s host=%s port=%d tls=%v",
				tc.raw, cfg, tc.kind, tc.host, tc.port, tc.tls)
		}
	}
}

func TestParseExtractsCredentials(t *testing.T) {
	cfg, err := proxycheck.Parse("socks5://alice:s3cret@127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Username != "alice" || cfg.Password != "s3cret" {
		t.Fatalf("credentials = %q/%q", cfg.Username, cfg.Password)
	}
	if cfg.Addr() != "127.0.0.1:1080" {
		t.Fatalf("Addr() = %q", cfg.Addr())
	}
}

// fakeSOCKS5 accepts one connection and answers the handshake, then the
// CONNECT request, with the supplied reply code.
func fakeSOCKS5(t *testing.T, replyCode byte, requireAuth bool) (addr string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		header := make([]byte, 2)
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		methods := make([]byte, int(header[1]))
		if _, err := io.ReadFull(conn, methods); err != nil {
			return
		}
		if requireAuth {
			conn.Write([]byte{0x05, 0x02})
			authHeader := make([]byte, 2)
			if _, err := io.ReadFull(conn, authHeader); err != nil {
				return
			}
			user := make([]byte, int(authHeader[1]))
			io.ReadFull(conn, user)
			lenByte := make([]byte, 1)
			io.ReadFull(conn, lenByte)
			pass := make([]byte, int(lenByte[0]))
			io.ReadFull(conn, pass)
			conn.Write([]byte{0x01, 0x00})
		} else {
			conn.Write([]byte{0x05, 0x00})
		}

		request := make([]byte, 4)
		if _, err := io.ReadFull(conn, request); err != nil {
			return
		}
		switch request[3] {
		case 0x01:
			io.ReadFull(conn, make([]byte, 4+2))
		case 0x03:
			lenByte := make([]byte, 1)
			io.ReadFull(conn, lenByte)
			io.ReadFull(conn, make([]byte, int(lenByte[0])+2))
		case 0x04:
			io.ReadFull(conn, make([]byte, 16+2))
		}
		reply := []byte{0x05, replyCode, 0x00, 0x01, 127, 0, 0, 1, 0x1F, 0x90}
		conn.Write(reply)
		if replyCode == 0x00 {
			// Hold the tunnel open briefly so the client sees success.
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return listener.Addr().String()
}

func TestCheckSocks5Success(t *testing.T) {
	addr := fakeSOCKS5(t, 0x00, false)
	cfg, err := proxycheck.Parse("socks5://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "api.telegram.org:443", 2*time.Second)
	if !res.OK {
		t.Fatalf("check failed: %+v", res)
	}
	if res.Target != "api.telegram.org:443" || res.Kind != proxycheck.KindSOCKS5 {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestCheckSocks5Auth(t *testing.T) {
	addr := fakeSOCKS5(t, 0x00, true)
	cfg, err := proxycheck.Parse("socks5://bob:pw@" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", 2*time.Second)
	if !res.OK {
		t.Fatalf("authenticated check failed: %+v", res)
	}
	if res.Target != proxycheck.DefaultTarget {
		t.Fatalf("default target = %q", res.Target)
	}
}

func TestCheckSocks5Rejected(t *testing.T) {
	addr := fakeSOCKS5(t, 0x05, false) // connection refused by proxy
	cfg, err := proxycheck.Parse("socks5://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", 2*time.Second)
	if res.OK {
		t.Fatalf("expected failure, got %+v", res)
	}
	if !strings.Contains(res.Message, "từ chối") {
		t.Fatalf("message = %q, want refusal text", res.Message)
	}
}

func TestCheckSocks5MissingCredentials(t *testing.T) {
	addr := fakeSOCKS5(t, 0x00, true)
	cfg, err := proxycheck.Parse("socks5://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", 2*time.Second)
	if res.OK {
		t.Fatal("expected auth failure")
	}
	if !strings.Contains(res.Message, "đăng nhập") {
		t.Fatalf("message = %q", res.Message)
	}
}

// fakeHTTP answers a CONNECT request with the given status code.
func fakeHTTP(t *testing.T, status int) (addr string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\n\r\n", status, statusText(status))
		time.Sleep(20 * time.Millisecond)
	}()
	return listener.Addr().String()
}

func statusText(code int) string {
	switch code {
	case 200:
		return "Connection Established"
	case 407:
		return "Proxy Authentication Required"
	default:
		return "Forbidden"
	}
}

func TestCheckHTTPConnectSuccess(t *testing.T) {
	addr := fakeHTTP(t, 200)
	cfg, err := proxycheck.Parse("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", 2*time.Second)
	if !res.OK {
		t.Fatalf("http check failed: %+v", res)
	}
}

func TestCheckHTTPConnectAuthRequired(t *testing.T) {
	addr := fakeHTTP(t, 407)
	cfg, err := proxycheck.Parse("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", 2*time.Second)
	if res.OK {
		t.Fatal("expected 407 failure")
	}
	if !strings.Contains(res.Message, "xác thực") {
		t.Fatalf("message = %q", res.Message)
	}
}

func TestCheckUnreachable(t *testing.T) {
	// Grab a free port then close it so nothing is listening.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()

	cfg, err := proxycheck.Parse("socks5://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "", time.Second)
	if res.OK {
		t.Fatal("expected unreachable failure")
	}
	if !strings.Contains(res.Message, "Không kết nối được proxy") {
		t.Fatalf("message = %q", res.Message)
	}
}

func TestCheckRespectsDeadline(t *testing.T) {
	// A listener that accepts but never replies must not hang the check.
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
			defer conn.Close()
		}
	}()

	cfg, err := proxycheck.Parse("socks5://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	started := time.Now()
	res := proxycheck.Check(ctx, cfg, "", 5*time.Second)
	if res.OK {
		t.Fatal("expected timeout failure")
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("check ignored deadline: took %v", elapsed)
	}
}

func TestCheckTargetOverride(t *testing.T) {
	addr := fakeSOCKS5(t, 0x00, false)
	cfg, err := proxycheck.Parse("socks5://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	res := proxycheck.Check(context.Background(), cfg, "149.154.167.51:443", 2*time.Second)
	if !res.OK || res.Target != "149.154.167.51:443" {
		t.Fatalf("result = %+v", res)
	}
}
