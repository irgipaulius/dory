// Package queries is the only place that runs SQL against the Dory database.
package queries

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/irgipaulius/dory/internal/settings"
)

// TimeFmt is a fixed UTC timestamp so string comparison matches chronological order.
const TimeFmt = "2006-01-02T15:04:05.000Z"

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// DB is a writer/reader pair. The writer is used for anything that must see
// its own commits immediately.
type DB struct {
	W   *sql.DB
	R   *sql.DB
	Now func() time.Time
}

func (db *DB) now() time.Time {
	if db.Now != nil {
		return db.Now().UTC()
	}
	return time.Now().UTC()
}

func (db *DB) stamp() string { return db.now().Format(TimeFmt) }

func (db *DB) read() *sql.DB {
	if db.R != nil {
		return db.R
	}
	return db.W
}

// Ping checks that the database answers. /health uses this and does no network I/O.
func (db *DB) Ping(ctx context.Context) error {
	var one int
	return db.W.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// EnsureDefaults inserts missing settings keys and does not overwrite later edits.
func (db *DB) EnsureDefaults(ctx context.Context, anon bool) error {
	for k, v := range settings.Defaults(anon).Map() {
		if _, err := db.W.ExecContext(ctx,
			`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO NOTHING`, k, v); err != nil {
			return err
		}
	}
	return nil
}

// Settings returns every key.
func (db *DB) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := db.read().QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// UpdateSettings upserts the provided keys.
func (db *DB) UpdateSettings(ctx context.Context, kv map[string]string) error {
	tx, err := db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for k, v := range kv {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO settings(key, value) VALUES(?, ?)
			 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Token is an API credential. The plaintext is stored only as a hash for
// lookup and, when present, as an AES-GCM box for admin reveal.
type Token struct {
	ID              string
	Name            string
	Note            string
	Prefix          string
	Hash            string
	Nonce           string
	Box             string
	CreatedAt       string
	ExpiresAt       string
	Enabled         bool
	ReqPerMin       int
	DailyQuota      int
	MonthlyQuota    int
	AllowedTargets  string
	AllowedOrigins  string
	LastUsedAt      string
	LastUsedCountry string
}

// Revealable is true when the plaintext can be opened with the token key.
func (t Token) Revealable() bool { return t.Box != "" }

// InsertToken stores a hashed token.
func (db *DB) InsertToken(ctx context.Context, t Token) error {
	en := 0
	if t.Enabled {
		en = 1
	}
	_, err := db.W.ExecContext(ctx, `
		INSERT INTO tokens(
			id, name, note, prefix, secret_hash, secret_nonce, secret_box, created_at, expires_at, enabled,
			req_per_min, daily_char_quota, monthly_char_quota, allowed_targets, allowed_origins,
			last_used_at, last_used_country)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.Name, t.Note, t.Prefix, t.Hash, t.Nonce, t.Box, t.CreatedAt, nullIfEmpty(t.ExpiresAt), en,
		t.ReqPerMin, t.DailyQuota, t.MonthlyQuota, t.AllowedTargets, t.AllowedOrigins,
		nullIfEmpty(t.LastUsedAt), t.LastUsedCountry)
	return err
}

// ListTokens returns every token, newest first. Hashes are included for tests
// that prove the plaintext is absent; handlers should not send them to clients.
func (db *DB) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := db.read().QueryContext(ctx, `
		SELECT id, name, note, prefix, secret_hash, COALESCE(secret_nonce,''), COALESCE(secret_box,''),
			created_at, COALESCE(expires_at,''), enabled,
			req_per_min, daily_char_quota, monthly_char_quota, allowed_targets, allowed_origins,
			COALESCE(last_used_at,''), last_used_country
		FROM tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanToken(s scanner) (Token, error) {
	var t Token
	var en int
	err := s.Scan(&t.ID, &t.Name, &t.Note, &t.Prefix, &t.Hash, &t.Nonce, &t.Box, &t.CreatedAt, &t.ExpiresAt, &en,
		&t.ReqPerMin, &t.DailyQuota, &t.MonthlyQuota, &t.AllowedTargets, &t.AllowedOrigins,
		&t.LastUsedAt, &t.LastUsedCountry)
	t.Enabled = en != 0
	return t, err
}

// TokenByHash looks up a credential by the SHA-256 of its plaintext.
func (db *DB) TokenByHash(ctx context.Context, hash string) (Token, error) {
	row := db.W.QueryRowContext(ctx, `
		SELECT id, name, note, prefix, secret_hash, COALESCE(secret_nonce,''), COALESCE(secret_box,''),
			created_at, COALESCE(expires_at,''), enabled,
			req_per_min, daily_char_quota, monthly_char_quota, allowed_targets, allowed_origins,
			COALESCE(last_used_at,''), last_used_country
		FROM tokens WHERE secret_hash=?`, hash)
	t, err := scanToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	return t, err
}

// TokenByID loads one token.
func (db *DB) TokenByID(ctx context.Context, id string) (Token, error) {
	row := db.read().QueryRowContext(ctx, `
		SELECT id, name, note, prefix, secret_hash, COALESCE(secret_nonce,''), COALESCE(secret_box,''),
			created_at, COALESCE(expires_at,''), enabled,
			req_per_min, daily_char_quota, monthly_char_quota, allowed_targets, allowed_origins,
			COALESCE(last_used_at,''), last_used_country
		FROM tokens WHERE id=?`, id)
	t, err := scanToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	return t, err
}

// SetTokenEnabled revokes or restores a token immediately.
func (db *DB) SetTokenEnabled(ctx context.Context, id string, enabled bool) error {
	en := 0
	if enabled {
		en = 1
	}
	res, err := db.W.ExecContext(ctx, `UPDATE tokens SET enabled=? WHERE id=?`, en, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RotateToken replaces the hash, prefix, and encrypted plaintext. The old secret stops working.
func (db *DB) RotateToken(ctx context.Context, id, prefix, hash, nonce, box string) error {
	res, err := db.W.ExecContext(ctx, `UPDATE tokens SET prefix=?, secret_hash=?, secret_nonce=?, secret_box=? WHERE id=?`, prefix, hash, nonce, box, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchToken records last use.
func (db *DB) TouchToken(ctx context.Context, id, country string) error {
	_, err := db.W.ExecContext(ctx, `UPDATE tokens SET last_used_at=?, last_used_country=? WHERE id=?`, db.stamp(), country, id)
	return err
}

// UpdateTokenFields replaces the editable quota and CORS fields.
func (db *DB) UpdateTokenFields(ctx context.Context, t Token) error {
	_, err := db.W.ExecContext(ctx, `
		UPDATE tokens SET name=?, note=?, expires_at=?, req_per_min=?, daily_char_quota=?,
			monthly_char_quota=?, allowed_targets=?, allowed_origins=? WHERE id=?`,
		t.Name, t.Note, nullIfEmpty(t.ExpiresAt), t.ReqPerMin, t.DailyQuota, t.MonthlyQuota,
		t.AllowedTargets, t.AllowedOrigins, t.ID)
	return err
}

// UpdateTokenQuotas sets per-token limits. 0 means use the admin defaults.
func (db *DB) UpdateTokenQuotas(ctx context.Context, id string, reqPerMin, daily, monthly int) error {
	res, err := db.W.ExecContext(ctx, `
		UPDATE tokens SET req_per_min=?, daily_char_quota=?, monthly_char_quota=? WHERE id=?`,
		reqPerMin, daily, monthly, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CacheGet returns a live translation. Expired rows are ignored.
func (db *DB) CacheGet(ctx context.Context, key string) (string, bool, error) {
	var text, exp string
	err := db.W.QueryRowContext(ctx, `SELECT translation, expires_at FROM cache WHERE key=?`, key).Scan(&text, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if exp <= db.stamp() {
		return "", false, nil
	}
	return text, true, nil
}

// CachePut stores one translation.
func (db *DB) CachePut(ctx context.Context, key, translation, source, target, version string, ttl time.Duration) error {
	now := db.now()
	_, err := db.W.ExecContext(ctx, `
		INSERT INTO cache(key, translation, source, target, model_version, created_at, expires_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET
			translation=excluded.translation,
			source=excluded.source,
			target=excluded.target,
			model_version=excluded.model_version,
			created_at=excluded.created_at,
			expires_at=excluded.expires_at`,
		key, translation, source, target, version, now.Format(TimeFmt), now.Add(ttl).Format(TimeFmt))
	return err
}

// PurgeExpiredCache deletes cache rows and privacy text that are past their TTL.
func (db *DB) PurgeExpired(ctx context.Context) error {
	now := db.stamp()
	if _, err := db.W.ExecContext(ctx, `DELETE FROM cache WHERE expires_at<=?`, now); err != nil {
		return err
	}
	_, err := db.W.ExecContext(ctx, `
		UPDATE request_log SET text_in=NULL, text_out=NULL, text_expires_at=NULL
		WHERE text_expires_at IS NOT NULL AND text_expires_at<=?`, now)
	return err
}

// LogRow is one request record. Text fields stay empty unless privacy logging is on.
type LogRow struct {
	TS         string `json:"ts"`
	TokenID    string `json:"token_id"`
	Prefix     string `json:"token_prefix"`
	Kind       string `json:"kind"`
	Country    string `json:"country"`
	ClientHash string `json:"-"`
	Path       string `json:"path"`
	Source     string `json:"source"`
	Target     string `json:"target"`
	Chars      int    `json:"chars"`
	CacheHit   bool   `json:"cache_hit"`
	Status     int    `json:"status"`
	DurationMs int    `json:"duration_ms"`
	TextIn     string `json:"text_in,omitempty"`
	TextOut    string `json:"text_out,omitempty"`
	TextExp    string `json:"-"`
}

// InsertLog appends a request row.
func (db *DB) InsertLog(ctx context.Context, row LogRow) error {
	hit := 0
	if row.CacheHit {
		hit = 1
	}
	if row.TS == "" {
		row.TS = db.stamp()
	}
	_, err := db.W.ExecContext(ctx, `
		INSERT INTO request_log(
			ts, token_id, token_prefix, kind, country, client_hash, path, source, target,
			chars, cache_hit, status, duration_ms, text_in, text_out, text_expires_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		row.TS, row.TokenID, row.Prefix, row.Kind, row.Country, row.ClientHash, row.Path,
		row.Source, row.Target, row.Chars, hit, row.Status, row.DurationMs,
		nullIfEmpty(row.TextIn), nullIfEmpty(row.TextOut), nullIfEmpty(row.TextExp))
	return err
}

// CountSince counts requests for a token or client hash since ts (inclusive).
func (db *DB) CountSince(ctx context.Context, tokenID, clientHash, since string) (int, error) {
	var n int
	var err error
	if tokenID != "" {
		err = db.W.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_log WHERE token_id=? AND ts>=? AND status<400`, tokenID, since).Scan(&n)
	} else {
		err = db.W.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_log WHERE client_hash=? AND kind='anon' AND ts>=? AND status<400`, clientHash, since).Scan(&n)
	}
	return n, err
}

// CharsSince sums translation characters for a token or anon client since ts.
// Detect requests are logged but do not count toward daily or monthly char quotas.
func (db *DB) CharsSince(ctx context.Context, tokenID, clientHash, since string) (int, error) {
	var n sql.NullInt64
	var err error
	if tokenID != "" {
		err = db.W.QueryRowContext(ctx, `SELECT COALESCE(SUM(chars),0) FROM request_log WHERE token_id=? AND ts>=? AND status<400 AND path='/v1/translate'`, tokenID, since).Scan(&n)
	} else {
		err = db.W.QueryRowContext(ctx, `SELECT COALESCE(SUM(chars),0) FROM request_log WHERE client_hash=? AND kind='anon' AND ts>=? AND status<400 AND path='/v1/translate'`, clientHash, since).Scan(&n)
	}
	return int(n.Int64), err
}

// UsagePoint is one day of traffic.
type UsagePoint struct {
	Day      string `json:"day"`
	Requests int    `json:"requests"`
	Chars    int    `json:"chars"`
	Hits     int    `json:"hits"`
}

// Usage returns daily totals. tokenID empty means everyone.
func (db *DB) Usage(ctx context.Context, tokenID, since string) ([]UsagePoint, error) {
	q := `SELECT substr(ts,1,10), COUNT(*), COALESCE(SUM(chars),0), COALESCE(SUM(cache_hit),0)
		FROM request_log WHERE ts>=?`
	args := []any{since}
	if tokenID != "" {
		q += ` AND token_id=?`
		args = append(args, tokenID)
	}
	q += ` GROUP BY substr(ts,1,10) ORDER BY 1`
	rows, err := db.read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsagePoint
	for rows.Next() {
		var p UsagePoint
		if err := rows.Scan(&p.Day, &p.Requests, &p.Chars, &p.Hits); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LangMix is a source/target pair count.
type LangMix struct {
	Source string `json:"source"`
	Target string `json:"target"`
	N      int    `json:"n"`
}

// LanguagesUsed returns the mix since ts.
func (db *DB) LanguagesUsed(ctx context.Context, tokenID, since string) ([]LangMix, error) {
	q := `SELECT source, target, COUNT(*) FROM request_log WHERE ts>=? AND source!=''`
	args := []any{since}
	if tokenID != "" {
		q += ` AND token_id=?`
		args = append(args, tokenID)
	}
	q += ` GROUP BY source, target ORDER BY 3 DESC`
	rows, err := db.read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LangMix
	for rows.Next() {
		var m LangMix
		if err := rows.Scan(&m.Source, &m.Target, &m.N); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CountryCount is one origin country.
type CountryCount struct {
	Country string `json:"country"`
	N       int    `json:"n"`
}

// Countries aggregates CF-IPCountry values already stored on the log.
func (db *DB) Countries(ctx context.Context, since string) ([]CountryCount, error) {
	rows, err := db.read().QueryContext(ctx, `
		SELECT country, COUNT(*) FROM request_log WHERE ts>=? AND country!=''
		GROUP BY country ORDER BY 2 DESC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CountryCount
	for rows.Next() {
		var c CountryCount
		if err := rows.Scan(&c.Country, &c.N); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RecentLogs returns the newest rows. Text is included only when it was stored.
func (db *DB) RecentLogs(ctx context.Context, limit int) ([]LogRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := db.read().QueryContext(ctx, `
		SELECT ts, token_id, token_prefix, kind, country, client_hash, path, source, target,
			chars, cache_hit, status, duration_ms, COALESCE(text_in,''), COALESCE(text_out,'')
		FROM request_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogRow
	for rows.Next() {
		var row LogRow
		var hit int
		if err := rows.Scan(&row.TS, &row.TokenID, &row.Prefix, &row.Kind, &row.Country, &row.ClientHash,
			&row.Path, &row.Source, &row.Target, &row.Chars, &hit, &row.Status, &row.DurationMs,
			&row.TextIn, &row.TextOut); err != nil {
			return nil, err
		}
		row.CacheHit = hit != 0
		out = append(out, row)
	}
	return out, rows.Err()
}

// AllowedOrigins returns every CORS origin configured on an enabled token.
func (db *DB) AllowedOrigins(ctx context.Context) ([]string, error) {
	rows, err := db.read().QueryContext(ctx, `SELECT allowed_origins FROM tokens WHERE enabled=1 AND allowed_origins!=''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AccessRequest is a friend's ask for a token.
type AccessRequest struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Note             string `json:"note"`
	Contact          string `json:"contact"`
	Status           string `json:"status"`
	CreatedAt        string `json:"created_at"`
	DecidedAt        string `json:"decided_at"`
	TokenID          string `json:"token_id"`
	StatusSecretHash string `json:"-"`
	RevealNonce      string `json:"-"`
	RevealBox        string `json:"-"`
	RevealUsed       bool   `json:"-"`
}

// InsertAccessRequest stores a pending request.
func (db *DB) InsertAccessRequest(ctx context.Context, a AccessRequest) error {
	_, err := db.W.ExecContext(ctx, `
		INSERT INTO access_requests(id, name, note, contact, status, created_at, status_secret_hash)
		VALUES(?,?,?,?, 'pending', ?, ?)`, a.ID, a.Name, a.Note, a.Contact, db.stamp(), a.StatusSecretHash)
	return err
}

// ListAccessRequests returns every request, newest first.
func (db *DB) ListAccessRequests(ctx context.Context) ([]AccessRequest, error) {
	rows, err := db.read().QueryContext(ctx, `
		SELECT id, name, note, contact, status, created_at, COALESCE(decided_at,''), COALESCE(token_id,'')
		FROM access_requests ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessRequest
	for rows.Next() {
		var a AccessRequest
		if err := rows.Scan(&a.ID, &a.Name, &a.Note, &a.Contact, &a.Status, &a.CreatedAt, &a.DecidedAt, &a.TokenID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccessRequest loads one request plus reveal metadata.
func (db *DB) GetAccessRequest(ctx context.Context, id string) (AccessRequest, error) {
	var a AccessRequest
	var nonce, box sql.NullString
	var used int
	err := db.W.QueryRowContext(ctx, `
		SELECT id, name, note, contact, status, created_at, COALESCE(decided_at,''), COALESCE(token_id,''),
			COALESCE(status_secret_hash,''), reveal_nonce, reveal_box, reveal_used
		FROM access_requests WHERE id=?`, id).Scan(
		&a.ID, &a.Name, &a.Note, &a.Contact, &a.Status, &a.CreatedAt, &a.DecidedAt, &a.TokenID,
		&a.StatusSecretHash, &nonce, &box, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return AccessRequest{}, ErrNotFound
	}
	if err != nil {
		return AccessRequest{}, err
	}
	a.RevealNonce, a.RevealBox, a.RevealUsed = nonce.String, box.String, used != 0
	return a, nil
}

// DecideAccessRequest marks a request approved or denied and optionally seals a token.
func (db *DB) DecideAccessRequest(ctx context.Context, id, status, tokenID, nonce, box string) error {
	res, err := db.W.ExecContext(ctx, `
		UPDATE access_requests
		SET status=?, decided_at=?, token_id=?, reveal_nonce=?, reveal_box=?, reveal_used=0
		WHERE id=? AND status='pending'`,
		status, db.stamp(), nullIfEmpty(tokenID), nullIfEmpty(nonce), nullIfEmpty(box), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ConsumeReveal marks the claim as used and clears the sealed token.
func (db *DB) ConsumeReveal(ctx context.Context, id string) error {
	res, err := db.W.ExecContext(ctx, `
		UPDATE access_requests SET reveal_used=1, reveal_nonce=NULL, reveal_box=NULL
		WHERE id=? AND reveal_used=0`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Lockout is the current login-failure state for an IP.
type Lockout struct {
	Fails       int
	LockedUntil string
}

// GetLockout reads the lockout row.
func (db *DB) GetLockout(ctx context.Context, ip string) (Lockout, error) {
	var l Lockout
	err := db.W.QueryRowContext(ctx, `SELECT fails, COALESCE(locked_until,'') FROM login_lockout WHERE ip=?`, ip).Scan(&l.Fails, &l.LockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return Lockout{}, nil
	}
	return l, err
}

// FailLogin increments failures and sets a lock when the threshold is hit.
func (db *DB) FailLogin(ctx context.Context, ip string, maxFails int, lockFor time.Duration) (Lockout, error) {
	cur, err := db.GetLockout(ctx, ip)
	if err != nil {
		return Lockout{}, err
	}
	cur.Fails++
	if cur.Fails >= maxFails {
		cur.LockedUntil = db.now().Add(lockFor).Format(TimeFmt)
	}
	_, err = db.W.ExecContext(ctx, `
		INSERT INTO login_lockout(ip, fails, locked_until) VALUES(?,?,?)
		ON CONFLICT(ip) DO UPDATE SET fails=excluded.fails, locked_until=excluded.locked_until`,
		ip, cur.Fails, nullIfEmpty(cur.LockedUntil))
	return cur, err
}

// ResetLogin clears failures after a good password.
func (db *DB) ResetLogin(ctx context.Context, ip string) error {
	_, err := db.W.ExecContext(ctx, `DELETE FROM login_lockout WHERE ip=?`, ip)
	return err
}

// PlaintextStored reports whether s appears in any column that should only hold hashes.
func (db *DB) PlaintextStored(ctx context.Context, secret string) (bool, error) {
	if secret == "" {
		return false, nil
	}
	var n int
	err := db.W.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM tokens WHERE secret_hash=? OR prefix=? OR name=? OR note=? OR id=? OR secret_nonce=? OR secret_box=?)
		  + (SELECT COUNT(*) FROM access_requests WHERE note=? OR contact=? OR name=? OR id=? OR status_secret_hash=?)
		  + (SELECT COUNT(*) FROM admin_audit WHERE detail=? OR target_id=?)`,
		secret, secret, secret, secret, secret, secret, secret,
		secret, secret, secret, secret, secret,
		secret, secret).Scan(&n)
	return n > 0, err
}

// AuditRow is one admin action. It must never include a token secret.
type AuditRow struct {
	TS       string
	Actor    string
	Action   string
	TargetID string
	Detail   string
}

// InsertAudit records an admin action without storing secrets.
func (db *DB) InsertAudit(ctx context.Context, actor, action, targetID, detail string) error {
	_, err := db.W.ExecContext(ctx, `
		INSERT INTO admin_audit(ts, actor, action, target_id, detail) VALUES(?,?,?,?,?)`,
		db.stamp(), actor, action, targetID, detail)
	return err
}

// ListAudit returns recent admin actions, newest first.
func (db *DB) ListAudit(ctx context.Context, limit int) ([]AuditRow, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.read().QueryContext(ctx, `
		SELECT ts, actor, action, target_id, detail FROM admin_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditRow
	for rows.Next() {
		var r AuditRow
		if err := rows.Scan(&r.TS, &r.Actor, &r.Action, &r.TargetID, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// HashSecret is the SHA-256 hex digest stored for a token.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
