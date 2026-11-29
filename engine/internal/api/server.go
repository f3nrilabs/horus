// Package api implements the JSON API contract in PRD §6.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"f3nri.com/horus/internal/agent"
	"f3nri.com/horus/internal/alert"
	"f3nri.com/horus/internal/config"
	"f3nri.com/horus/internal/store"
)

// Server wires the HTTP handlers to the store and alert dispatcher.
type Server struct {
	cfg            *config.Config
	store          *store.Store
	alert          *alert.Dispatcher
	agent          agent.Suite
	onBrandCreated func(store.Brand)
	log            *slog.Logger
}

// New builds a Server.
func New(cfg *config.Config, st *store.Store, al *alert.Dispatcher, log *slog.Logger) *Server {
	return &Server{
		cfg:   cfg,
		store: st,
		alert: al,
		agent: agent.NewClient(cfg.LLMProvider, cfg.LLMEndpoint, cfg.LLMModel, cfg.VisionModel, cfg.LLMAPIKey),
		log:   log,
	}
}

// SetOnBrandCreated registers an async callback fired after a brand is created.
func (s *Server) SetOnBrandCreated(fn func(store.Brand)) {
	s.onBrandCreated = fn
}

// Handler returns the fully-routed HTTP handler (Go 1.22 method patterns).
//
// JSON API contract (PRD §6, canonical — do NOT edit docs/PRD.md):
//
//	POST   /api/register                 {email, password} → {ok:true}
//	POST   /api/login                    {email, password} → {ok:true} + cookie
//	POST   /api/logout                   → {ok:true}
//	GET    /api/me                       → {email, created_at, brands:[…]}
//	GET    /api/brands                   → [brand…]
//	POST   /api/brands                   {name, keywords[], official_domains[]}
//	PATCH  /api/brands/{id}              partial
//	DELETE /api/brands/{id}              → {ok:true}
//	GET    /api/findings                 ?brand_id=&status=&sort=&order=&page=&per_page=
//	                                     → {total, page, per_page, items:[Finding]}
//	GET    /api/findings/{id}            → Finding + evidence + timeline
//	GET    /api/findings/{id}/screenshot → image/png (404 if none; safe path resolution)
//	POST   /api/findings/{id}/review     {verdict:"confirmed"|"benign"}
//	GET    /api/channels                 → [channel…]
//	POST   /api/channels                 {kind:"telegram"|"webhook", target}
//	POST   /api/channels/{id}/test       → {ok, detail}
//	DELETE /api/channels/{id}            → {ok:true}
//	GET    /api/stats                    → {brands, candidates_24h, confirmed_total, last_scan_at}
//	GET    /api/public/stats             → {monitored_brands, candidates_seen, alerts_sent, last_scan_at}
//
// sort ∈ {"score","first_seen"} (empty = default newest-first); order ∈ {"asc","desc"} (default "desc").
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public (unauthenticated).
	mux.HandleFunc("GET /api/public/stats", s.handlePublicStats)

	// Auth.
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)

	// Authenticated.
	mux.Handle("GET /api/me", s.requireAuth(s.handleMe))
	mux.Handle("GET /api/brands", s.requireAuth(s.handleListBrands))
	mux.Handle("POST /api/brands", s.requireAuth(s.handleCreateBrand))
	mux.Handle("POST /api/brands/suggest", s.requireAuth(s.handleSuggestBrand))
	mux.Handle("PATCH /api/brands/{id}", s.requireAuth(s.handleUpdateBrand))
	mux.Handle("DELETE /api/brands/{id}", s.requireAuth(s.handleDeleteBrand))

	mux.Handle("GET /api/findings", s.requireAuth(s.handleListFindings))
	mux.Handle("GET /api/findings/{id}", s.requireAuth(s.handleGetFinding))
	mux.Handle("GET /api/findings/{id}/screenshot", s.requireAuth(s.handleFindingScreenshot))
	mux.Handle("GET /api/findings/{id}/abuse-report", s.requireAuth(s.handleAbuseReport))
	mux.Handle("POST /api/findings/{id}/review", s.requireAuth(s.handleReviewFinding))

	mux.Handle("GET /api/channels", s.requireAuth(s.handleListChannels))
	mux.Handle("POST /api/channels", s.requireAuth(s.handleCreateChannel))
	mux.Handle("POST /api/channels/{id}/test", s.requireAuth(s.handleTestChannel))
	mux.Handle("DELETE /api/channels/{id}", s.requireAuth(s.handleDeleteChannel))

	mux.Handle("GET /api/stats", s.requireAuth(s.handleStats))

	return s.recover(s.logRequests(mux))
}

// ---- middleware ----

type ctxKey int

const ctxUserKey ctxKey = 0

func userFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(ctxUserKey).(*store.User)
	return u
}

// requireAuth verifies the session cookie and injects the user into the
// request context, or returns 401.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		sess, err := verifySession(s.cfg.SessionSecret, cookie.Value)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		u, err := s.store.GetUserByID(sess.UserID)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxUserKey, u)))
	}
}

// logRequests emits a structured access log line per request.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"remote", r.RemoteAddr,
			"duration", time.Since(start).String(),
		)
	})
}

// recover converts panics into 500s and logs them.
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic", "err", rec, "path", r.URL.Path)
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// readJSON decodes a JSON body (size-limited) into dst, writing a 400 on
// failure. It returns whether decoding succeeded.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func now() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// brandNotFound is a helper for uniform 404s on ownership failures.
func brandNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "brand not found")
}

func channelNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "channel not found")
}

func findingNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "finding not found")
}

// isNotFound reports whether err is store.ErrNotFound.
func isNotFound(err error) bool {
	return errors.Is(err, store.ErrNotFound)
}
