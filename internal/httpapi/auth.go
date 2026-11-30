package httpapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/irgipaulius/dory/internal/queries"
	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "dory_session"

type principal struct {
	Kind       string
	Token      queries.Token
	IP         string
	Country    string
	ClientHash string
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, allowAnon bool) (principal, bool) {
	ip := clientIP(r)
	p := principal{IP: ip, Country: countryOf(r), ClientHash: clientHash(ip)}
	secret := bearer(r)
	if secret == "" {
		secret = strings.TrimSpace(r.Header.Get("X-Dory-Internal-Token"))
	}
	if secret != "" && r.Header.Get("CF-Ray") == "" && s.InternalToken != "" && constEq(secret, s.InternalToken) {
		p.Kind = "internal"
		p.Token.Prefix = "internal"
		p.Token.ID = "internal"
		return p, true
	}
	if secret != "" {
		tok, err := s.DB.TokenByHash(r.Context(), queries.HashSecret(secret))
		if err != nil || !tok.Enabled {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "missing or unknown token", 0)
			return principal{}, false
		}
		if tok.ExpiresAt != "" && tok.ExpiresAt <= time.Now().UTC().Format(queries.TimeFmt) {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "token expired", 0)
			return principal{}, false
		}
		p.Kind = "token"
		p.Token = tok
		return p, true
	}
	cfg := s.settings(r)
	if allowAnon && cfg.AnonEnabled {
		p.Kind = "anon"
		p.Token.Prefix = "anon"
		return p, true
	}
	writeErr(w, http.StatusUnauthorized, "unauthorized", "missing or unknown token", 0)
	return principal{}, false
}

func (s *Server) mintSession(user string) (cookie, csrf string, err error) {
	csrf, err = randomHex(16)
	if err != nil {
		return "", "", err
	}
	exp := time.Now().Add(12 * time.Hour).Unix()
	payload := user + "|" + strconv.FormatInt(exp, 10) + "|" + csrf
	mac := hmac.New(sha256.New, s.SessionSecret)
	_, _ = mac.Write([]byte(payload))
	cookie = base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + hex.EncodeToString(mac.Sum(nil))
	return cookie, csrf, nil
}

func (s *Server) readSession(r *http.Request) (user, csrf string, ok bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return "", "", false
	}
	payload, mac, ok := strings.Cut(c.Value, ".")
	if !ok {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", "", false
	}
	sum, err := hex.DecodeString(mac)
	if err != nil {
		return "", "", false
	}
	expect := hmac.New(sha256.New, s.SessionSecret)
	_, _ = expect.Write(raw)
	if !hmac.Equal(sum, expect.Sum(nil)) {
		return "", "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", "", false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", "", false
	}
	return parts[0], parts[2], true
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/admin",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   12 * 60 * 60,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/admin",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.Contains(r.Header.Get("CF-Visitor"), "https")
}

// requireAdmin rejects a missing session with 403. Mutating methods also need
// the CSRF header to match the signed cookie.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	user, csrf, ok := s.readSession(r)
	if !ok || !constEq(user, s.AdminUser) {
		writeErr(w, http.StatusForbidden, "forbidden", "admin session required", 0)
		return false
	}
	switch r.Method {
	case http.MethodPost, http.MethodPatch, http.MethodDelete:
		if !constEq(r.Header.Get("X-CSRF-Token"), csrf) {
			writeErr(w, http.StatusForbidden, "forbidden", "CSRF token missing", 0)
			return false
		}
	}
	return true
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) checkPassword(user, password string) bool {
	userOK := constEq(user, s.AdminUser)
	hash := s.AdminHash
	if !userOK {
		hash = string(s.dummyHash)
	}
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return userOK && err == nil
}
