package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/queries"
	"github.com/irgipaulius/dory/internal/settings"
)

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	var body struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if readBody(w, r, 1<<16, &body) != 0 {
		return
	}
	lock, err := s.DB.GetLockout(r.Context(), ip)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "lockout read failed", 0)
		return
	}
	if lock.LockedUntil != "" && lock.LockedUntil > time.Now().UTC().Format(queries.TimeFmt) {
		until, _ := time.Parse(queries.TimeFmt, lock.LockedUntil)
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many login attempts", retryAfterUTC(until))
		return
	}
	if !s.checkPassword(body.User, body.Password) {
		next, err := s.DB.FailLogin(r.Context(), ip, 5, 15*time.Minute)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "unavailable", "lockout update failed", 0)
			return
		}
		if next.LockedUntil != "" && next.Fails >= 5 {
			until, _ := time.Parse(queries.TimeFmt, next.LockedUntil)
			writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many login attempts", retryAfterUTC(until))
			return
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized", "wrong user or password", 0)
		return
	}
	_ = s.DB.ResetLogin(r.Context(), ip)
	cookie, csrf, err := s.mintSession(s.AdminUser)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "session failed", 0)
		return
	}
	s.setSessionCookie(w, r, cookie)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf": csrf})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) adminMe(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	_, csrf, _ := s.readSession(r)
	writeJSON(w, http.StatusOK, map[string]any{"user": s.AdminUser, "csrf": csrf})
}

func (s *Server) adminUsage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	tokenID := r.URL.Query().Get("token_id")
	since := time.Now().UTC().AddDate(0, 0, -31).Format(queries.TimeFmt)
	points, err := s.DB.Usage(r.Context(), tokenID, since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "usage query failed", 0)
		return
	}
	mix, err := s.DB.LanguagesUsed(r.Context(), tokenID, since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "usage query failed", 0)
		return
	}
	if points == nil {
		points = []queries.UsagePoint{}
	}
	if mix == nil {
		mix = []queries.LangMix{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": points, "languages": mix})
}

func (s *Server) adminCountries(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	since := time.Now().UTC().AddDate(0, 0, -31).Format(queries.TimeFmt)
	rows, err := s.DB.Countries(r.Context(), since)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "country query failed", 0)
		return
	}
	if rows == nil {
		rows = []queries.CountryCount{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"countries": rows})
}

func (s *Server) adminListTokens(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	rows, err := s.DB.ListTokens(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "token query failed", 0)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, t := range rows {
		out = append(out, publicToken(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func publicToken(t queries.Token) map[string]any {
	return map[string]any{
		"id": t.ID, "name": t.Name, "note": t.Note, "prefix": t.Prefix,
		"created_at": t.CreatedAt, "expires_at": t.ExpiresAt, "enabled": t.Enabled,
		"req_per_min": t.ReqPerMin, "daily_char_quota": t.DailyQuota, "monthly_char_quota": t.MonthlyQuota,
		"allowed_targets": t.AllowedTargets, "allowed_origins": t.AllowedOrigins,
		"last_used_at": t.LastUsedAt, "last_used_country": t.LastUsedCountry,
		"revealable": t.Revealable(),
	}
}

func (s *Server) adminCreateToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body tokenInput
	if readBody(w, r, 1<<16, &body) != 0 {
		return
	}
	plain, row, err := s.newToken(body)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not create token", 0)
		return
	}
	if err := s.DB.InsertToken(r.Context(), row); err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not store token", 0)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "record": publicToken(row)})
}

func (s *Server) adminRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if err := s.DB.SetTokenEnabled(r.Context(), r.PathValue("id"), false); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "token not found", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) adminRotate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	plain, err := randomHex(24)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not rotate token", 0)
		return
	}
	plain = "dory_" + plain
	prefix := tokenPrefix(plain)
	nonce, box, err := s.boxSecret(plain)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not seal token", 0)
		return
	}
	if err := s.DB.RotateToken(r.Context(), r.PathValue("id"), prefix, queries.HashSecret(plain), nonce, box); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "token not found", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "prefix": prefix})
}

func (s *Server) adminPatchToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body struct {
		ReqPerMin    *int `json:"req_per_min"`
		DailyQuota   *int `json:"daily_char_quota"`
		MonthlyQuota *int `json:"monthly_char_quota"`
	}
	if readBody(w, r, 1<<16, &body) != 0 {
		return
	}
	cur, err := s.DB.TokenByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "token not found", 0)
		return
	}
	if body.ReqPerMin != nil {
		cur.ReqPerMin = *body.ReqPerMin
	}
	if body.DailyQuota != nil {
		cur.DailyQuota = *body.DailyQuota
	}
	if body.MonthlyQuota != nil {
		cur.MonthlyQuota = *body.MonthlyQuota
	}
	if err := s.DB.UpdateTokenQuotas(r.Context(), cur.ID, cur.ReqPerMin, cur.DailyQuota, cur.MonthlyQuota); err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not update token", 0)
		return
	}
	cur, err = s.DB.TokenByID(r.Context(), cur.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not load token", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"record": publicToken(cur)})
}

func (s *Server) adminRevealToken(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	cur, err := s.DB.TokenByID(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "token not found", 0)
		return
	}
	plain, err := s.openBox(cur.Nonce, cur.Box)
	_ = s.DB.InsertAudit(r.Context(), s.AdminUser, "token.reveal", id, "")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"revealable": false,
			"message":    "rotate to make viewable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revealable": true, "token": plain})
}

func (s *Server) adminListRequests(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	rows, err := s.DB.ListAccessRequests(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "request query failed", 0)
		return
	}
	if rows == nil {
		rows = []queries.AccessRequest{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": rows})
}

func (s *Server) adminApprove(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	cur, err := s.DB.GetAccessRequest(r.Context(), id)
	if err != nil || cur.Status != "pending" {
		writeErr(w, http.StatusNotFound, "not_found", "pending request not found", 0)
		return
	}
	var body tokenInput
	if r.ContentLength != 0 {
		if readBody(w, r, 1<<16, &body) != 0 {
			return
		}
	}
	body.Name = fallback(body.Name, cur.Name)
	body.Note = fallback(body.Note, cur.Note)
	plain, row, err := s.newToken(body)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not create token", 0)
		return
	}
	if err := s.DB.InsertToken(r.Context(), row); err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not store token", 0)
		return
	}
	if err := s.DB.DecideAccessRequest(r.Context(), id, "approved", row.ID, "", ""); err != nil {
		writeErr(w, http.StatusConflict, "bad_request", "request is no longer pending", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":    plain,
		"prefix":   row.Prefix,
		"token_id": row.ID,
		"record":   publicToken(row),
	})
}

func (s *Server) adminDeny(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if err := s.DB.DecideAccessRequest(r.Context(), r.PathValue("id"), "denied", "", "", ""); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "pending request not found", 0)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) adminLog(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.DB.RecentLogs(r.Context(), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "log query failed", 0)
		return
	}
	if rows == nil {
		rows = []queries.LogRow{}
	}
	cfg := s.settings(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":             rows,
		"privacy_log_text":    cfg.PrivacyLog,
		"privacy_ttl_seconds": int(cfg.PrivacyTTL / time.Second),
		"note":                "Input and output text are omitted unless the privacy toggle is on. Stored text expires.",
	})
}

func (s *Server) adminGetSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.settings(r).Map()})
}

func (s *Server) adminPatchSettings(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body map[string]string
	if readBody(w, r, 1<<16, &body) != 0 {
		return
	}
	allowed := settings.Defaults(s.AnonDefault).Map()
	clean := map[string]string{}
	for k, v := range body {
		if _, ok := allowed[k]; ok {
			clean[k] = v
		}
	}
	if err := s.DB.UpdateSettings(r.Context(), clean); err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not save settings", 0)
		return
	}
	if rel, ok := s.Engine.(engine.Reloader); ok {
		rel.Reload()
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.settings(r).Map()})
}

func (s *Server) adminEngine(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	st := engine.Status{State: "building"}
	if s.Engine != nil {
		st = s.Engine.Status()
	}
	queued, inflight := s.Gate.Depth()
	writeJSON(w, http.StatusOK, map[string]any{
		"state": st.State, "models_ready": st.ModelsReady, "last_error": st.LastError,
		"loaded": st.Loaded, "queue_depth": queued, "inflight": inflight,
	})
}

func (s *Server) createAccess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Note    string `json:"note"`
		Contact string `json:"contact"`
	}
	if readBody(w, r, 1<<16, &body) != 0 {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 80 || len(body.Note) > 500 || len(body.Contact) > 200 {
		writeErr(w, http.StatusBadRequest, "bad_request", "name is required", 0)
		return
	}
	p := principal{Kind: "anon", IP: clientIP(r), ClientHash: clientHash(clientIP(r))}
	cfg := s.settings(r)
	if code, msg, retry := s.quota(r, p, cfg, 1); code != 0 {
		writeErr(w, code, "rate_limited", msg, retry)
		return
	}
	id, err := randomHex(16)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not store request", 0)
		return
	}
	secret, err := randomHex(24)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not store request", 0)
		return
	}
	if err := s.DB.InsertAccessRequest(r.Context(), queries.AccessRequest{
		ID: id, Name: body.Name, Note: body.Note, Contact: body.Contact,
		StatusSecretHash: queries.HashSecret(secret),
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "unavailable", "could not store request", 0)
		return
	}
	_ = s.DB.InsertLog(r.Context(), queries.LogRow{
		Kind: "anon", Country: countryOf(r), ClientHash: p.ClientHash,
		Path: "/v1/access-requests", Status: http.StatusCreated, Chars: 1,
	})
	statusURL := "/v1/access-requests/" + id + "/" + secret
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "status": "pending", "secret": secret, "status_url": statusURL,
	})
}

func (s *Server) accessStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	secret := r.PathValue("secret")
	cur, err := s.DB.GetAccessRequest(r.Context(), id)
	if err != nil || cur.StatusSecretHash == "" || !constEq(cur.StatusSecretHash, queries.HashSecret(secret)) {
		writeErr(w, http.StatusNotFound, "not_found", "status link is invalid", 0)
		return
	}
	switch cur.Status {
	case "denied":
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "denied"})
	case "approved":
		if cur.RevealUsed {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "approved"})
			return
		}
		plain, err := s.openStoredToken(r.Context(), cur.TokenID)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "approved"})
			return
		}
		if err := s.DB.ConsumeReveal(r.Context(), id); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "approved"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id": id, "status": "approved", "token": plain,
			"note": "This token is shown once. Store it now.",
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "pending"})
	}
}

type tokenInput struct {
	Name           string `json:"name"`
	Note           string `json:"note"`
	ExpiresAt      string `json:"expires_at"`
	TTLSeconds     int    `json:"ttl_seconds"`
	ReqPerMin      int    `json:"req_per_min"`
	DailyQuota     int    `json:"daily_char_quota"`
	MonthlyQuota   int    `json:"monthly_char_quota"`
	AllowedTargets string `json:"allowed_targets"`
	AllowedOrigins string `json:"allowed_origins"`
}

func (s *Server) newToken(in tokenInput) (string, queries.Token, error) {
	raw, err := randomHex(24)
	if err != nil {
		return "", queries.Token{}, err
	}
	plain := "dory_" + raw
	exp := strings.TrimSpace(in.ExpiresAt)
	if in.TTLSeconds > 0 {
		exp = time.Now().UTC().Add(time.Duration(in.TTLSeconds) * time.Second).Format(queries.TimeFmt)
	}
	nonce, box, err := s.boxSecret(plain)
	if err != nil {
		return "", queries.Token{}, err
	}
	row := queries.Token{
		ID: randomID(), Name: fallback(in.Name, "token"), Note: in.Note,
		Prefix: tokenPrefix(plain), Hash: queries.HashSecret(plain),
		Nonce: nonce, Box: box,
		CreatedAt: time.Now().UTC().Format(queries.TimeFmt), ExpiresAt: exp, Enabled: true,
		ReqPerMin: in.ReqPerMin, DailyQuota: in.DailyQuota, MonthlyQuota: in.MonthlyQuota,
		AllowedTargets: in.AllowedTargets, AllowedOrigins: in.AllowedOrigins,
	}
	return plain, row, nil
}

func (s *Server) openStoredToken(ctx context.Context, id string) (string, error) {
	tok, err := s.DB.TokenByID(ctx, id)
	if err != nil {
		return "", err
	}
	return s.openBox(tok.Nonce, tok.Box)
}

func randomID() string {
	s, err := randomHex(16)
	if err != nil {
		return hexFallback()
	}
	return s
}

func hexFallback() string {
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

func tokenPrefix(plain string) string {
	if len(plain) > 9 {
		return plain[:9]
	}
	return plain
}

func fallback(s, def string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	return s
}
