package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Errors returned by the session service.
var (
	ErrNoSession = errors.New("missing session")
	ErrBadToken  = errors.New("invalid or expired session")
)

// CookieName is the dashboard session cookie.
const CookieName = "devyn_session"

// Service issues and verifies HMAC-signed session cookies.
type Service struct {
	secret   []byte
	admin    string
	password string
	ttl      time.Duration
	now      func() time.Time
}

// NewService builds a session service. Secrets come from configuration only.
func NewService(secret, adminUser, adminPassword string, ttl time.Duration) *Service {
	return &Service{
		secret:   []byte(secret),
		admin:    adminUser,
		password: adminPassword,
		ttl:      ttl,
		now:      time.Now,
	}
}

// VerifyCredentials performs constant-time credential comparison.
func (s *Service) VerifyCredentials(user, password string) bool {
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(s.admin)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(s.password)) == 1
	return userOK && passOK
}

// Issue returns a signed token of the form payload.signature.
func (s *Service) Issue(user string) string {
	nd := make([]byte, 12)
	if _, err := rand.Read(nd); err != nil {
		nd = []byte(hex.EncodeToString([]byte(strconv.FormatInt(s.now().UnixNano(), 36))))
	}
	payload := strings.Join([]string{
		"v1",
		base64.RawURLEncoding.EncodeToString([]byte(user)),
		strconv.FormatInt(s.now().Unix(), 10),
		base64.RawURLEncoding.EncodeToString(nd),
	}, ".")
	return payload + "." + s.sign(payload)
}

// Read validates a token and returns the embedded username.
func (s *Service) Read(token string) (string, error) {
	if token == "" {
		return "", ErrNoSession
	}
	cut := strings.LastIndex(token, ".")
	if cut <= 0 {
		return "", ErrBadToken
	}
	payload, sig := token[:cut], token[cut+1:]
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return "", ErrBadToken
	}
	parts := strings.Split(payload, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return "", ErrBadToken
	}
	issued, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return "", ErrBadToken
	}
	if s.now().Sub(time.Unix(issued, 0)) > s.ttl {
		return "", ErrBadToken
	}
	user, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || string(user) != s.admin {
		return "", ErrBadToken
	}
	return string(user), nil
}

func (s *Service) sign(payload string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
