package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/gate"
	"github.com/irgipaulius/dory/internal/queries"
	"github.com/irgipaulius/dory/internal/settings"
	"github.com/irgipaulius/dory/internal/text"
	"net/http"
)

type translateBody struct {
	Q      json.RawMessage `json:"q"`
	Source string          `json:"source"`
	Target string          `json:"target"`
}

type outItem struct {
	Text             string  `json:"text"`
	Source           string  `json:"source"`
	SourceConfidence float64 `json:"source_confidence"`
	Target           string  `json:"target"`
	Detected         bool    `json:"detected"`
	Passthrough      bool    `json:"passthrough"`
}

func (s *Server) translate(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	cfg := s.settings(r)
	rec := queries.LogRow{Path: "/v1/translate", Status: http.StatusInternalServerError}
	defer func() {
		rec.DurationMs = int(time.Since(start).Milliseconds())
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.DB.InsertLog(ctx, rec)
	}()

	var body translateBody
	if code := readBody(w, r, s.MaxBody, &body); code != 0 {
		rec.Status = code
		return
	}
	texts, err := parseQ(body.Q)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error(), 0)
		rec.Status = http.StatusBadRequest
		return
	}
	sourceIn := strings.ToLower(strings.TrimSpace(body.Source))
	if sourceIn == "" {
		sourceIn = "auto"
	}
	target := strings.ToLower(strings.TrimSpace(body.Target))
	if target == "" {
		target = cfg.DefaultTarget
	}
	rec.Source = sourceIn
	rec.Target = target

	p, ok := s.authenticate(w, r, true)
	if !ok {
		rec.Status = http.StatusUnauthorized
		rec.Country = p.Country
		return
	}
	rec.Kind = p.Kind
	rec.TokenID = p.Token.ID
	rec.Prefix = p.Token.Prefix
	rec.Country = p.Country
	rec.ClientHash = p.ClientHash

	if p.Kind == "anon" && len(texts) > 1 {
		writeErr(w, http.StatusBadRequest, "bad_request", "anonymous requests accept one string", 0)
		rec.Status = http.StatusBadRequest
		return
	}
	if len(texts) > cfg.MaxBatch {
		writeErr(w, http.StatusBadRequest, "bad_request", "batch is too large", 0)
		rec.Status = http.StatusBadRequest
		return
	}
	norms := make([]string, len(texts))
	chars := 0
	for i, t := range texts {
		norms[i] = text.Normalize(t)
		if norms[i] == "" {
			writeErr(w, http.StatusBadRequest, "bad_request", "empty text", 0)
			rec.Status = http.StatusBadRequest
			return
		}
		n := text.Chars(norms[i])
		if n > cfg.MaxTextChars {
			writeErr(w, http.StatusBadRequest, "bad_request", "text exceeds max_text_chars", 0)
			rec.Status = http.StatusBadRequest
			return
		}
		chars += n
	}
	rec.Chars = chars

	if cfg.Maintenance && p.Kind != "internal" {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "maintenance", 120)
		rec.Status = http.StatusServiceUnavailable
		return
	}
	if !targetAllowed(p.Token.AllowedTargets, target) {
		writeErr(w, http.StatusForbidden, "forbidden", "target language is not allowed for this token", 0)
		rec.Status = http.StatusForbidden
		return
	}
	if code, msg, retry := s.quota(r, p, cfg, chars); code != 0 {
		writeErr(w, code, "rate_limited", msg, retry)
		rec.Status = code
		return
	}

	type slot struct {
		norm    string
		source  string
		conf    float64
		detect  bool
		pass    bool
		version string
		out     string
		hit     bool
		need    bool
	}
	slots := make([]slot, len(norms))
	needEngine := false
	for i, norm := range norms {
		src := sourceIn
		conf := 1.0
		detected := false
		if sourceIn == "auto" {
			d := s.Detect.Detect(norm, target)
			src = d.Language
			conf = d.Confidence
			detected = true
			if src == "und" {
				writeErr(w, http.StatusBadRequest, "bad_request", "could not detect a supported language", 0)
				rec.Status = http.StatusBadRequest
				return
			}
		}
		pass := src == target
		if !pass && !pairEnabled(cfg, src, target) {
			writeErr(w, http.StatusBadRequest, "bad_request", "language pair is not enabled", 0)
			rec.Status = http.StatusBadRequest
			return
		}
		version := "passthrough"
		if !pass {
			if s.Engine == nil {
				writeErr(w, http.StatusServiceUnavailable, "unavailable", "translation engine is not ready", 30)
				rec.Status = http.StatusServiceUnavailable
				return
			}
			v, ok := s.Engine.ModelVersion(src, target)
			if !ok {
				writeErr(w, http.StatusServiceUnavailable, "unavailable", "translation engine is not ready", 30)
				rec.Status = http.StatusServiceUnavailable
				return
			}
			version = v
			needEngine = true
		}
		slots[i] = slot{norm: norm, source: src, conf: conf, detect: detected, pass: pass, version: version}
	}
	if slots[0].source != "" {
		rec.Source = slots[0].source
	}

	allHit := true
	var pending []int
	for i := range slots {
		key := cacheKey(slots[i].norm, slots[i].source, target, slots[i].version)
		got, hit, err := s.DB.CacheGet(r.Context(), key)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "unavailable", "cache read failed", 0)
			rec.Status = http.StatusInternalServerError
			return
		}
		if hit {
			slots[i].out = got
			slots[i].hit = true
			continue
		}
		allHit = false
		if slots[i].pass {
			slots[i].out = texts[i]
			continue
		}
		slots[i].need = true
		pending = append(pending, i)
	}

	if len(pending) > 0 {
		ready := s.Engine != nil && s.Engine.Status().ModelsReady
		if !needEngine || !ready {
			writeErr(w, http.StatusServiceUnavailable, "unavailable", "translation engine is not ready", 30)
			rec.Status = http.StatusServiceUnavailable
			return
		}
		s.Gate.SetLimits(cfg.InterThreads, cfg.QueueLength)
		ctx, cancel := context.WithTimeout(r.Context(), cfg.RequestTimeout)
		release, err := s.Gate.Acquire(ctx)
		if err != nil {
			cancel()
			if errors.Is(err, gate.ErrFull) {
				writeErr(w, http.StatusTooManyRequests, "rate_limited", "translation queue is full", 2)
				rec.Status = http.StatusTooManyRequests
				return
			}
			writeErr(w, http.StatusServiceUnavailable, "unavailable", "translation timed out", 2)
			rec.Status = http.StatusServiceUnavailable
			return
		}
		items := make([]engine.Item, len(pending))
		for n, idx := range pending {
			items[n] = engine.Item{Text: slots[idx].norm, Source: slots[idx].source, Target: target}
		}
		translated, err := s.Engine.Translate(ctx, items)
		release()
		cancel()
		if err != nil || len(translated) != len(pending) {
			writeErr(w, http.StatusServiceUnavailable, "unavailable", "translation failed", 5)
			rec.Status = http.StatusServiceUnavailable
			return
		}
		for n, idx := range pending {
			slots[idx].out = translated[n].Text
		}
	}

	out := make([]outItem, len(slots))
	var storedOut []string
	for i, sl := range slots {
		key := cacheKey(sl.norm, sl.source, target, sl.version)
		if !sl.hit {
			_ = s.DB.CachePut(r.Context(), key, sl.out, sl.source, target, sl.version, cfg.CacheTTL)
		}
		out[i] = outItem{
			Text: sl.out, Source: sl.source, SourceConfidence: sl.conf,
			Target: target, Detected: sl.detect, Passthrough: sl.pass,
		}
		storedOut = append(storedOut, sl.out)
	}
	if allHit && len(out) > 0 {
		w.Header().Set("X-Dory-Cache", "hit")
		rec.CacheHit = true
	} else {
		w.Header().Set("X-Dory-Cache", "miss")
	}
	if p.Kind == "token" {
		_ = s.DB.TouchToken(r.Context(), p.Token.ID, p.Country)
	}
	if cfg.PrivacyLog {
		rec.TextIn = strings.Join(norms, "\n")
		rec.TextOut = strings.Join(storedOut, "\n")
		rec.TextExp = time.Now().Add(cfg.PrivacyTTL).UTC().Format(queries.TimeFmt)
	}
	rec.Status = http.StatusOK
	writeJSON(w, http.StatusOK, map[string]any{"translations": out})
}

type detectItem struct {
	Language   string  `json:"language"`
	Confidence float64 `json:"confidence"`
	IsTarget   bool    `json:"is_target"`
}

func (s *Server) detect(w http.ResponseWriter, r *http.Request) {
	cfg := s.settings(r)
	var body struct {
		Text string          `json:"text"`
		Q    json.RawMessage `json:"q"`
	}
	if readBody(w, r, s.MaxBody, &body) != 0 {
		return
	}
	batch := len(body.Q) > 0 && string(body.Q) != "null"
	var texts []string
	if batch {
		var err error
		texts, err = parseQ(body.Q)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", err.Error(), 0)
			return
		}
	} else {
		texts = []string{body.Text}
	}
	norms := make([]string, len(texts))
	chars := 0
	for i, raw := range texts {
		norms[i] = text.Normalize(raw)
		if norms[i] == "" {
			writeErr(w, http.StatusBadRequest, "bad_request", "empty text", 0)
			return
		}
		n := text.Chars(norms[i])
		if n > cfg.MaxTextChars {
			writeErr(w, http.StatusBadRequest, "bad_request", "text exceeds max_text_chars", 0)
			return
		}
		chars += n
	}
	p, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	if p.Kind == "anon" && len(texts) > 1 {
		writeErr(w, http.StatusBadRequest, "bad_request", "anonymous requests accept one string", 0)
		return
	}
	maxBatch := cfg.MaxDetectBatch
	if maxBatch < 1 {
		maxBatch = 1000
	}
	if len(texts) > maxBatch {
		writeErr(w, http.StatusBadRequest, "bad_request", "batch is too large", 0)
		return
	}
	if cfg.Maintenance && p.Kind != "internal" {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "maintenance", 120)
		return
	}
	// One batch is one request toward req_per_min. Detect chars do not
	// count against daily or monthly translation quotas.
	if code, msg, retry := s.quota(r, p, cfg, 0); code != 0 {
		writeErr(w, code, "rate_limited", msg, retry)
		return
	}
	out := make([]detectItem, len(norms))
	for i, norm := range norms {
		d := s.Detect.Detect(norm, cfg.DefaultTarget)
		out[i] = detectItem{Language: d.Language, Confidence: d.Confidence, IsTarget: d.AlreadyTarget}
	}
	_ = s.DB.InsertLog(r.Context(), queries.LogRow{
		TokenID: p.Token.ID, Prefix: p.Token.Prefix, Kind: p.Kind, Country: p.Country,
		ClientHash: p.ClientHash, Path: "/v1/detect", Source: out[0].Language, Target: cfg.DefaultTarget,
		Chars: chars, Status: http.StatusOK,
	})
	if !batch {
		writeJSON(w, http.StatusOK, out[0])
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"detections": out})
}

func (s *Server) languages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticate(w, r, true); !ok {
		return
	}
	cfg := s.settings(r)
	st := engine.Status{}
	if s.Engine != nil {
		st = s.Engine.Status()
	}
	var pairs []map[string]any
	for _, pair := range cfg.Pairs() {
		ver, ok := "", false
		if s.Engine != nil {
			ver, ok = s.Engine.ModelVersion(pair[0], pair[1])
		}
		pairs = append(pairs, map[string]any{
			"source": pair[0], "target": pair[1], "model": ver, "ready": ok && st.ModelsReady,
		})
	}
	if pairs == nil {
		pairs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"default_target": cfg.DefaultTarget,
		"pairs":          pairs,
		"engine":         st.State,
	})
}

func (s *Server) quota(r *http.Request, p principal, cfg settings.Values, chars int) (int, string, int) {
	if p.Kind == "internal" {
		return 0, "", 0
	}
	now := time.Now().UTC()
	if p.Kind == "anon" {
		since := now.Add(-time.Hour).Format(queries.TimeFmt)
		n, err := s.DB.CountSince(r.Context(), "", p.ClientHash, since)
		if err == nil && n >= cfg.AnonPerHour {
			return http.StatusTooManyRequests, "anonymous hourly request limit", 3600
		}
		used, err := s.DB.CharsSince(r.Context(), "", p.ClientHash, since)
		if err == nil && used+chars > cfg.AnonCharsPerHour {
			return http.StatusTooManyRequests, "anonymous hourly character limit", 3600
		}
		return 0, "", 0
	}
	reqLimit := p.Token.ReqPerMin
	if reqLimit == 0 {
		reqLimit = cfg.DefaultReqPerMin
	}
	if reqLimit > 0 {
		since := now.Add(-time.Minute).Format(queries.TimeFmt)
		n, err := s.DB.CountSince(r.Context(), p.Token.ID, "", since)
		if err == nil && n >= reqLimit {
			return http.StatusTooManyRequests, "per-minute request limit", 60
		}
	}
	if code, msg := s.charQuota(r, p, cfg.DefaultDaily, p.Token.DailyQuota, chars, startOfDay(now), retryAfterUTC(startOfDay(now).Add(24*time.Hour))); code != 0 {
		return code, msg, retryAfterUTC(startOfDay(now).Add(24 * time.Hour))
	}
	if code, msg := s.charQuota(r, p, cfg.DefaultMonthly, p.Token.MonthlyQuota, chars, startOfMonth(now), retryAfterUTC(startOfMonth(now).AddDate(0, 1, 0))); code != 0 {
		return code, msg, retryAfterUTC(startOfMonth(now).AddDate(0, 1, 0))
	}
	return 0, "", 0
}

func (s *Server) charQuota(r *http.Request, p principal, def, custom, incoming int, since time.Time, _ int) (int, string) {
	limit := custom
	if limit == 0 {
		limit = def
	}
	if limit <= 0 {
		return 0, ""
	}
	used, err := s.DB.CharsSince(r.Context(), p.Token.ID, "", since.Format(queries.TimeFmt))
	if err != nil {
		return 0, ""
	}
	if used+incoming > limit {
		return http.StatusTooManyRequests, "character quota exceeded"
	}
	return 0, ""
}

func startOfDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func startOfMonth(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func parseQ(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, errStr("q is required")
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		if len(many) == 0 {
			return nil, errStr("q is empty")
		}
		return many, nil
	}
	return nil, errStr("q must be a string or an array of strings")
}

type errStr string

func (e errStr) Error() string { return string(e) }

func cacheKey(norm, source, target, version string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(norm))
	_, _ = h.Write([]byte{0x1e})
	_, _ = h.Write([]byte(source))
	_, _ = h.Write([]byte{0x1e})
	_, _ = h.Write([]byte(target))
	_, _ = h.Write([]byte{0x1e})
	_, _ = h.Write([]byte(version))
	return hex.EncodeToString(h.Sum(nil))
}

func targetAllowed(list, target string) bool {
	list = strings.TrimSpace(list)
	if list == "" {
		return true
	}
	for _, part := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(part), target) {
			return true
		}
	}
	return false
}

func pairEnabled(cfg settings.Values, source, target string) bool {
	if source == target {
		return true
	}
	if source != "en" && target != "en" {
		return false
	}
	other := source
	if other == "en" {
		other = target
	}
	for _, lang := range cfg.Langs {
		if lang == other {
			return true
		}
	}
	return false
}
