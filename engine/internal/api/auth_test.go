package api

import (
	"testing"
	"time"
)

func TestSessionRoundTrip(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	s := Session{UserID: 42, Expires: time.Now().Add(time.Hour).Unix()}
	token := signSession(secret, s)
	got, err := verifySession(secret, token)
	if err != nil {
		t.Fatalf("verifySession: %v", err)
	}
	if got.UserID != 42 {
		t.Errorf("UserID = %d, want 42", got.UserID)
	}
}

func TestSessionWrongSecret(t *testing.T) {
	secret := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	other := []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	token := signSession(secret, Session{UserID: 1, Expires: time.Now().Add(time.Hour).Unix()})
	if _, err := verifySession(other, token); err == nil {
		t.Fatal("expected error for wrong secret")
	}
}

func TestSessionTampered(t *testing.T) {
	secret := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	token := signSession(secret, Session{UserID: 1, Expires: time.Now().Add(time.Hour).Unix()})
	token += "x"
	if _, err := verifySession(secret, token); err == nil {
		t.Fatal("expected error for tampered token")
	}
}

func TestSessionExpired(t *testing.T) {
	secret := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	token := signSession(secret, Session{UserID: 1, Expires: time.Now().Add(-time.Hour).Unix()})
	if _, err := verifySession(secret, token); err == nil {
		t.Fatal("expected error for expired session")
	}
}

func TestSessionEmptyToken(t *testing.T) {
	secret := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if _, err := verifySession(secret, ""); err == nil {
		t.Fatal("expected error for empty token")
	}
}
