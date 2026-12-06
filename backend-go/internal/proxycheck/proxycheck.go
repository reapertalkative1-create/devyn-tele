// Package proxycheck verifies that a proxy can actually reach Telegram.
//
// A plain TCP dial only proves the proxy port is open. To be useful the check
// performs a real CONNECT to the Telegram HTTPS endpoint, so a proxy that
// accepts connections but cannot route traffic is reported as broken.
package proxycheck

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultTarget is the endpoint every check tries to reach.
const DefaultTarget = "api.telegram.org:443"

// DefaultTimeout bounds the whole check.
const DefaultTimeout = 8 * time.Second

// Kind identifies the proxy protocol.
type Kind string

const (
	KindSOCKS5 Kind = "socks5"
	KindHTTP   Kind = "http"
)

// Config is a parsed proxy URL.
type Config struct {
	Raw      string `json:"raw"`
	Kind     Kind   `json:"kind"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"-"`
	Password string `json:"-"`
	TLS      bool   `json:"tls"`
}

// Addr returns the proxy host:port.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// Result is the outcome of a check, safe to return to the browser.
type Result struct {
	OK        bool     `json:"ok"`
	Kind      Kind     `json:"kind"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	Target    string   `json:"target"`
	LatencyMs int64    `json:"latencyMs"`
	Message   string   `json:"message"`
	Geo       *GeoInfo `json:"geo,omitempty"`
}

// Parse turns a user-entered proxy string into a Config.
//
// Accepted forms: socks5://, socks5h://, socks://, http://, https:// and a
// bare host:port which is treated as SOCKS5.
func Parse(raw string) (Config, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Config{}, errors.New("Chưa nhập địa chỉ proxy")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "socks5://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return Config{}, errors.New("Địa chỉ proxy không hợp lệ")
	}

	cfg := Config{Raw: strings.TrimSpace(raw)}
	switch strings.ToLower(parsed.Scheme) {
	case "socks5", "socks5h", "socks":
		cfg.Kind = KindSOCKS5
	case "http", "https":
		cfg.Kind = KindHTTP
		cfg.TLS = strings.EqualFold(parsed.Scheme, "https")
	default:
		return Config{}, fmt.Errorf("Giao thức %q không được hỗ trợ (dùng socks5, http hoặc https)", parsed.Scheme)
	}

	cfg.Host = parsed.Hostname()
	if cfg.Host == "" {
		return Config{}, errors.New("Proxy thiếu host")
	}
	if port := parsed.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return Config{}, errors.New("Cổng proxy không hợp lệ")
		}
		cfg.Port = value
	} else if cfg.Kind == KindSOCKS5 {
		cfg.Port = 1080
	} else {
		cfg.Port = 8080
	}
	if parsed.User != nil {
		cfg.Username = parsed.User.Username()
		cfg.Password, _ = parsed.User.Password()
	}
	return cfg, nil
}

// Check dials the proxy and asks it to connect to target. An empty target uses
// DefaultTarget; a non-positive timeout uses DefaultTimeout.
func Check(ctx context.Context, cfg Config, target string, timeout time.Duration) Result {
	if strings.TrimSpace(target) == "" {
		target = DefaultTarget
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	res := Result{Kind: cfg.Kind, Host: cfg.Host, Port: cfg.Port, Target: target}

	started := time.Now()
	dialer := net.Dialer{Timeout: timeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", cfg.Addr())
	if err != nil {
		res.Message = fmt.Sprintf("Không kết nối được proxy %s: %s", cfg.Addr(), shortError(err))
		return res
	}
	defer rawConn.Close()

	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = rawConn.SetDeadline(deadline)

	conn := rawConn
	if cfg.TLS {
		conn, err = upgradeTLS(ctx, rawConn, cfg.Host)
		if err != nil {
			res.Message = fmt.Sprintf("Bắt tay TLS với proxy thất bại: %s", shortError(err))
			return res
		}
	}

	if cfg.Kind == KindSOCKS5 {
		err = socks5Connect(conn, cfg, target)
	} else {
		err = httpConnect(conn, cfg, target)
	}
	if err != nil {
		res.Message = err.Error()
		return res
	}

	res.OK = true
	res.LatencyMs = time.Since(started).Milliseconds()
	res.Message = friendlyMessage(res.LatencyMs)
	return res
}

// friendlyMessage turns a successful check into plain language for end users
// instead of exposing protocol details like the CONNECT target.
func friendlyMessage(latencyMs int64) string {
	switch {
	case latencyMs <= 400:
		return fmt.Sprintf("Proxy sống, kết nối Telegram rất nhanh (%d ms)", latencyMs)
	case latencyMs <= 900:
		return fmt.Sprintf("Proxy sống, tốc độ khá ổn (%d ms)", latencyMs)
	default:
		return fmt.Sprintf("Proxy sống nhưng khá chậm (%d ms)", latencyMs)
	}
}

func shortError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "hết thời gian chờ"
	}
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

// --- SOCKS5 (RFC 1928 / RFC 1929) ---------------------------------------

func socks5Connect(conn net.Conn, cfg Config, target string) error {
	if err := socks5Handshake(conn, cfg); err != nil {
		return err
	}
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf("Đích không hợp lệ: %s", target)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("Cổng đích không hợp lệ: %s", portText)
	}

	request := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			request = append(request, 0x01)
			request = append(request, v4...)
		} else {
			request = append(request, 0x04)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("Host đích quá dài")
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, []byte(host)...)
	}
	request = append(request, byte(port>>8), byte(port&0xFF))
	if _, err := conn.Write(request); err != nil {
		return fmt.Errorf("Không gửi được yêu cầu CONNECT tới proxy: %s", shortError(err))
	}

	reader := bufio.NewReader(conn)
	header := make([]byte, 4)
	if _, err := io.ReadFull(reader, header); err != nil {
		return fmt.Errorf("Proxy đóng kết nối khi CONNECT: %s", shortError(err))
	}
	if header[0] != 0x05 {
		return errors.New("Proxy trả về phiên bản SOCKS không hợp lệ")
	}
	if code := header[1]; code != 0x00 {
		return fmt.Errorf("Proxy từ chối kết nối tới %s: %s", target, socksReplyText(code))
	}

	switch header[3] {
	case 0x01:
		_, err = io.ReadFull(reader, make([]byte, 6))
	case 0x04:
		_, err = io.ReadFull(reader, make([]byte, 18))
	case 0x03:
		length, readErr := reader.ReadByte()
		if readErr != nil {
			return fmt.Errorf("Proxy đóng kết nối: %s", shortError(readErr))
		}
		_, err = io.ReadFull(reader, make([]byte, int(length)+2))
	default:
		return errors.New("Proxy trả về địa chỉ không hợp lệ")
	}
	if err != nil {
		return fmt.Errorf("Proxy đóng kết nối: %s", shortError(err))
	}
	return nil
}

func socks5Handshake(conn net.Conn, cfg Config) error {
	methods := []byte{0x00}
	if cfg.Username != "" {
		methods = []byte{0x00, 0x02}
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		return fmt.Errorf("Không gửi được lời chào SOCKS5: %s", shortError(err))
	}

	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return fmt.Errorf("Proxy không phản hồi lời chào SOCKS5: %s", shortError(err))
	}
	if reply[0] != 0x05 {
		return errors.New("Proxy không phải SOCKS5")
	}
	switch reply[1] {
	case 0x00:
		return nil
	case 0x02:
		if cfg.Username == "" {
			return errors.New("Proxy yêu cầu đăng nhập nhưng chưa nhập user/pass")
		}
		user := []byte(cfg.Username)
		pass := []byte(cfg.Password)
		if len(user) > 255 || len(pass) > 255 {
			return errors.New("Tên đăng nhập hoặc mật khẩu proxy quá dài")
		}
		auth := []byte{0x01, byte(len(user))}
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			return fmt.Errorf("Không gửi được thông tin đăng nhập: %s", shortError(err))
		}
		status := make([]byte, 2)
		if _, err := io.ReadFull(conn, status); err != nil {
			return fmt.Errorf("Proxy không phản hồi xác thực: %s", shortError(err))
		}
		if status[1] != 0x00 {
			return errors.New("Proxy từ chối tên đăng nhập hoặc mật khẩu")
		}
		return nil
	case 0xFF:
		return errors.New("Proxy không chấp nhận phương thức xác thực được hỗ trợ")
	default:
		return fmt.Errorf("Proxy chọn phương thức xác thực không hỗ trợ (0x%02x)", reply[1])
	}
}

func socksReplyText(code byte) string {
	switch code {
	case 0x01:
		return "lỗi chung của proxy"
	case 0x02:
		return "quy tắc proxy chặn kết nối"
	case 0x03:
		return "mạng không tới được"
	case 0x04:
		return "host không tới được"
	case 0x05:
		return "bị từ chối kết nối"
	case 0x06:
		return "TTL hết hạn"
	case 0x07:
		return "lệnh không được hỗ trợ"
	case 0x08:
		return "loại địa chỉ không được hỗ trợ"
	default:
		return fmt.Sprintf("mã lỗi 0x%02x", code)
	}
}

// --- HTTP CONNECT -------------------------------------------------------

func httpConnect(conn net.Conn, cfg Config, target string) error {
	var request strings.Builder
	request.WriteString("CONNECT ")
	request.WriteString(target)
	request.WriteString(" HTTP/1.1\r\nHost: ")
	request.WriteString(target)
	request.WriteString("\r\n")
	if cfg.Username != "" {
		creds := base64.StdEncoding.EncodeToString([]byte(cfg.Username + ":" + cfg.Password))
		request.WriteString("Proxy-Authorization: Basic ")
		request.WriteString(creds)
		request.WriteString("\r\n")
	}
	request.WriteString("Proxy-Connection: keep-alive\r\n\r\n")
	if _, err := conn.Write([]byte(request.String())); err != nil {
		return fmt.Errorf("Không gửi được yêu cầu CONNECT: %s", shortError(err))
	}

	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("Proxy không phản hồi: %s", shortError(err))
	}
	fields := strings.Fields(statusLine)
	if len(fields) < 2 {
		return errors.New("Proxy trả về phản hồi không hợp lệ")
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return errors.New("Proxy trả về mã trạng thái không hợp lệ")
	}
	switch {
	case code == 200:
		return nil
	case code == 407:
		return errors.New("Proxy yêu cầu xác thực, kiểm tra lại user/pass")
	case code >= 400 && code < 500:
		return fmt.Errorf("Proxy từ chối CONNECT tới %s (HTTP %d)", target, code)
	default:
		return fmt.Errorf("Proxy phản hồi bất thường (HTTP %d)", code)
	}
}
