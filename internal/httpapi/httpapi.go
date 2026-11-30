// Package httpapi is the Dory HTTP API, landing page, and admin panel.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/irgipaulius/cogs/pkg/jobs"
	"github.com/irgipaulius/dory/internal/detect"
	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/gate"
	"github.com/irgipaulius/dory/internal/queries"
	"github.com/irgipaulius/dory/internal/settings"
	"golang.org/x/crypto/bcrypt"
)

// Server is the public API and the operator UI.
type Server struct {
	DB            *queries.DB
	Engine        engine.Translator
	Gate          *gate.Gate
	Detect        *detect.Detector
	PageOrigin    string
	APIOrigin     string
	SessionSecret []byte
	AdminUser     string
	AdminHash     string
	InternalToken string
	TokenKey      string
	AnonDefault   bool
	MaxBody       int64
	Log           *slog.Logger
	mux           *http.ServeMux
	dummyHash     []byte
}

// New builds the handler chain.
func New(s *Server) *Server {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.Detect == nil {
		s.Detect = detect.New()
	}
	if s.Gate == nil {
		s.Gate = gate.New(1, 8)
	}
	if s.MaxBody <= 0 {
		s.MaxBody = 1 << 20
	}
	s.dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dory-dummy-password"), bcrypt.MinCost)
	s.routes()
	return s
}

func (s *Server) routes() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /{$}", s.landing)
	mux.HandleFunc("GET /config.js", s.configJS)
	mux.HandleFunc("GET /mascot", s.mascot)
	mux.HandleFunc("GET /favicon", s.favicon)
	mux.HandleFunc("GET /favicon.svg", s.favicon)
	mux.HandleFunc("GET /favicon.ico", s.favicon)
	mux.HandleFunc("GET /docs", s.docs)
	mux.HandleFunc("GET /docs/", s.docs)
	mux.HandleFunc("GET /openapi.json", s.openAPI)
	mux.HandleFunc("POST /v1/translate", s.translate)
	mux.HandleFunc("POST /v1/detect", s.detect)
	mux.HandleFunc("GET /v1/languages", s.languages)
	mux.HandleFunc("POST /v1/access-requests", s.createAccess)
	mux.HandleFunc("GET /v1/access-requests/{id}/{secret}", s.accessStatus)
	mux.HandleFunc("GET /admin/login", s.adminPage)
	mux.HandleFunc("POST /admin/login", s.login)
	mux.HandleFunc("POST /admin/logout", s.logout)
	mux.HandleFunc("GET /admin", s.adminPage)
	mux.HandleFunc("GET /admin/", s.adminPage)
	mux.HandleFunc("GET /admin/assets/{file}", s.adminAsset)
	mux.HandleFunc("GET /admin/api/me", s.adminMe)
	mux.HandleFunc("GET /admin/api/usage", s.adminUsage)
	mux.HandleFunc("GET /admin/api/countries", s.adminCountries)
	mux.HandleFunc("GET /admin/api/tokens", s.adminListTokens)
	mux.HandleFunc("POST /admin/api/tokens", s.adminCreateToken)
	mux.HandleFunc("POST /admin/api/tokens/{id}/revoke", s.adminRevoke)
	mux.HandleFunc("POST /admin/api/tokens/{id}/rotate", s.adminRotate)
	mux.HandleFunc("PATCH /admin/api/tokens/{id}", s.adminPatchToken)
	mux.HandleFunc("GET /admin/api/tokens/{id}/reveal", s.adminRevealToken)
	mux.HandleFunc("GET /admin/api/requests", s.adminListRequests)
	mux.HandleFunc("POST /admin/api/requests/{id}/approve", s.adminApprove)
	mux.HandleFunc("POST /admin/api/requests/{id}/deny", s.adminDeny)
	mux.HandleFunc("GET /admin/api/log", s.adminLog)
	mux.HandleFunc("GET /admin/api/settings", s.adminGetSettings)
	mux.HandleFunc("PATCH /admin/api/settings", s.adminPatchSettings)
	mux.HandleFunc("GET /admin/api/engine", s.adminEngine)
	mux.HandleFunc("GET /{rest...}", s.notFound)
	mux.HandleFunc("POST /{rest...}", s.notFound)
	s.mux = mux
}

// ServeHTTP applies CORS and dispatches.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.cors(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.DB.Ping(ctx); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "database unavailable", 2)
		return
	}
	st := engine.Status{State: "building"}
	if s.Engine != nil {
		st = s.Engine.Status()
	}
	queued, inflight := s.Gate.Depth()
	js := jobs.DefaultHealth.Snapshot()
	degraded := false
	for _, j := range js {
		if j.Failing() {
			degraded = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"models_ready": st.ModelsReady,
		"engine":       st.State,
		"queue_depth":  queued,
		"inflight":     inflight,
		"jobs":         js,
		"degraded":     degraded,
	})
}

func (s *Server) notFound(w http.ResponseWriter, _ *http.Request) {
	writeErr(w, http.StatusNotFound, "not_found", "unknown path", 0)
}

func (s *Server) settings(r *http.Request) settings.Values {
	base := settings.Defaults(s.AnonDefault)
	m, err := s.DB.Settings(r.Context())
	if err != nil {
		return base
	}
	return settings.Parse(m, base)
}

type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeErr(w http.ResponseWriter, status int, code, msg string, retryAfter int) {
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	var body apiError
	body.Error.Code = code
	body.Error.Message = msg
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func clientIP(r *http.Request) string {
	if r.Header.Get("CF-Ray") != "" {
		if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// country trusts CF-IPCountry only when the request came through the tunnel.
func countryOf(r *http.Request) string {
	if r.Header.Get("CF-Ray") == "" {
		return "LOCAL"
	}
	c := strings.ToUpper(strings.TrimSpace(r.Header.Get("CF-IPCountry")))
	if c == "" || c == "XX" || c == "T1" {
		return "UNKNOWN"
	}
	return c
}

func clientHash(ip string) string {
	sum := sha256.Sum256([]byte(ip))
	return hex.EncodeToString(sum[:])
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func constEq(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// readBody decodes JSON. It returns 0 after a successful decode, or the status
// it already wrote.
func readBody(w http.ResponseWriter, r *http.Request, max int64, dst any) int {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "body exceeds the upload limit", 0)
			return http.StatusRequestEntityTooLarge
		}
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON", 0)
		return http.StatusBadRequest
	}
	return 0
}

func retryAfterUTC(until time.Time) int {
	sec := int(time.Until(until).Seconds())
	if sec < 1 {
		return 1
	}
	return sec
}

func (s *Server) cors(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
	if origin == "" {
		return
	}
	if !s.originAllowed(r, origin) {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Dory-Internal-Token, X-CSRF-Token")
	w.Header().Set("Access-Control-Max-Age", "86400")
}

func (s *Server) originAllowed(r *http.Request, origin string) bool {
	if origin == strings.TrimRight(s.PageOrigin, "/") || origin == strings.TrimRight(s.APIOrigin, "/") {
		return true
	}
	if isLocalOrigin(origin) {
		return true
	}
	list, err := s.DB.AllowedOrigins(r.Context())
	if err != nil {
		return false
	}
	for _, raw := range list {
		for _, part := range strings.Split(raw, ",") {
			if strings.TrimRight(strings.TrimSpace(part), "/") == origin {
				return true
			}
		}
	}
	return false
}

func isLocalOrigin(origin string) bool {
	u := strings.TrimPrefix(origin, "http://")
	return strings.HasPrefix(u, "127.0.0.1:") || strings.HasPrefix(u, "localhost:")
}
