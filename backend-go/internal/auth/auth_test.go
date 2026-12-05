package auth_test

import (
	"testing"
	"time"

	"devyn/backend/internal/auth"
)

func TestVerifyCredentials(t *testing.T) {
	svc := auth.NewService("0123456789abcdef", "admin", "super-secret", time.Hour)
	if !svc.VerifyCredentials("admin", "super-secret") {
		t.Fatal("valid credentials rejected")
	}
	if svc.VerifyCredentials("admin", "wrong") {
		t.Fatal("wrong password accepted")
	}
	if svc.VerifyCredentials("root", "super-secret") {
		t.Fatal("wrong user accepted")
	}
	if svc.VerifyCredentials("admin ", "super-secret") {
		t.Fatal("padded user accepted")
	}
}

func TestIssueReadRoundTrip(t *testing.T) {
	svc := auth.NewService("0123456789abcdef", "admin", "super-secret", time.Hour)
	token := svc.Issue("admin")
	user, err := svc.Read(token)
	if err != nil {
		t.Fatalf("read valid token: %v", err)
	}
	if user != "admin" {
		t.Fatalf("user = %q, want admin", user)
	}
}

func TestReadRejectsTampering(t *testing.T) {
	svc := auth.NewService("0123456789abcdef", "admin", "super-secret", time.Hour)
	token := svc.Issue("admin")

	if _, err := svc.Read(""); err != auth.ErrNoSession {
		t.Fatalf("empty token err = %v, want ErrNoSession", err)
	}
	if _, err := svc.Read(token + "x"); err == nil {
		t.Fatal("tampered signature accepted")
	}
	if _, err := svc.Read("garbage"); err == nil {
		t.Fatal("garbage token accepted")
	}

	other := auth.NewService("different-secret-key", "admin", "super-secret", time.Hour)
	if _, err := other.Read(token); err == nil {
		t.Fatal("token signed with another secret accepted")
	}
}

func TestExpiry(t *testing.T) {
	svc := auth.NewService("0123456789abcdef", "admin", "super-secret", time.Millisecond)
	token := svc.Issue("admin")
	time.Sleep(5 * time.Millisecond)
	if _, err := svc.Read(token); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestTokensAreUnique(t *testing.T) {
	svc := auth.NewService("0123456789abcdef", "admin", "super-secret", time.Hour)
	if svc.Issue("admin") == svc.Issue("admin") {
		t.Fatal("tokens must include fresh nonce")
	}
}
