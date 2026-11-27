package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// Session cookie design (PRD §6): the horus_session cookie is an HMAC-signed
// token, HttpOnly, SameSite=Strict, 30-day expiry.
//
// CSRF note: a CSRF token is intentionally omitted. The API is JSON-only
// (no cross-origin form or navigation state changes), the cookie is
// SameSite=Strict, and the service binds to 127.0.0.1 behind nginx, so a
// SameSite cookie + JSON-only API is sufficient for this threat model. This is
// documented here deliberately rather than adding a token the UI would never
// use.

const sessionCookieName = "horus_session"

const sessionTTL = 30 * 24 * time.Hour

// Session is the signed payload carried in the cookie.
type Session struct {
	UserID  int64 `json:"uid"`
	Expires int64 `json:"exp"` // unix seconds
}

var errInvalidSession = errors.New("invalid session")

// signSession returns base64url(payload).base64url(hmac(payload)).
func signSession(secret []byte, s Session) string {
	payload, _ := json.Marshal(s)
	enc := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig
}

// verifySession validates the signature and expiry of a token.
func verifySession(secret []byte, token string) (Session, error) {
	if token == "" {
		return Session{}, errInvalidSession
	}
	i := 0
	for i < len(token) && token[i] != '.' {
		i++
	}
	if i == len(token) {
		return Session{}, errInvalidSession
	}
	enc, sigStr := token[:i], token[i+1:]

	sig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil {
		return Session{}, errInvalidSession
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(enc))
	if !hmac.Equal(mac.Sum(nil), sig) {
		return Session{}, errInvalidSession
	}

	payload, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return Session{}, errInvalidSession
	}
	var s Session
	if err := json.Unmarshal(payload, &s); err != nil {
		return Session{}, errInvalidSession
	}
	if time.Now().Unix() > s.Expires {
		return Session{}, errInvalidSession
	}
	return s, nil
}
