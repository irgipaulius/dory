// Package settings is the runtime knob set stored in SQLite.
package settings

import (
	"strconv"
	"strings"
	"time"
)

const (
	KeyCacheTTL    = "cache_ttl_seconds"
	KeyMaxText     = "max_text_chars"
	KeyMaxBatch    = "max_batch"
	KeyMaxDetect   = "max_detect_batch"
	KeyIntra       = "worker_intra"
	KeyInter       = "worker_inter"
	KeyNice        = "nice_level"
	KeyQueue       = "queue_length"
	KeyReqPerMin   = "default_req_per_min"
	KeyDaily       = "default_daily_chars"
	KeyMonthly     = "default_monthly_chars"
	KeyMaintenance = "maintenance"
	KeyAnon        = "anon_enabled"
	KeyPrivacy     = "privacy_log_text"
	KeyPrivacyTTL  = "privacy_ttl_seconds"
	KeyPairs       = "enabled_langs"
	KeyTarget      = "default_target"
	KeyAnonReq     = "anon_req_per_hour"
	KeyAnonChars   = "anon_chars_per_hour"
	KeyTimeout     = "request_timeout_seconds"
)

// DefaultLangs are the pairs downloaded on first boot (both directions with English).
var DefaultLangs = []string{"de", "fr", "es", "it", "nl", "pt", "pl"}

// Values is the parsed settings document.
type Values struct {
	CacheTTL         time.Duration
	MaxTextChars     int
	MaxBatch         int
	MaxDetectBatch   int
	IntraThreads     int
	InterThreads     int
	Nice             int
	QueueLength      int
	DefaultReqPerMin int
	DefaultDaily     int
	DefaultMonthly   int
	Maintenance      bool
	AnonEnabled      bool
	PrivacyLog       bool
	PrivacyTTL       time.Duration
	Langs            []string
	DefaultTarget    string
	AnonPerHour      int
	AnonCharsPerHour int
	RequestTimeout   time.Duration
}

// Defaults is the first-boot document. anon comes from the env flag.
func Defaults(anon bool) Values {
	return Values{
		CacheTTL:         24 * time.Hour,
		MaxTextChars:     5000,
		MaxBatch:         32,
		MaxDetectBatch:   1000,
		IntraThreads:     1,
		InterThreads:     1,
		Nice:             10,
		QueueLength:      8,
		DefaultReqPerMin: 60,
		DefaultDaily:     100000,
		DefaultMonthly:   2000000,
		Maintenance:      false,
		AnonEnabled:      anon,
		PrivacyLog:       false,
		PrivacyTTL:       time.Hour,
		Langs:            append([]string(nil), DefaultLangs...),
		DefaultTarget:    "en",
		AnonPerHour:      10,
		AnonCharsPerHour: 2000,
		RequestTimeout:   30 * time.Second,
	}
}

// Pairs returns source-target pairs for every enabled language and English.
func (v Values) Pairs() [][2]string {
	var out [][2]string
	seen := map[string]bool{}
	for _, lang := range v.Langs {
		lang = strings.ToLower(strings.TrimSpace(lang))
		if lang == "" || lang == "en" || seen[lang] {
			continue
		}
		seen[lang] = true
		out = append(out, [2]string{lang, "en"})
		out = append(out, [2]string{"en", lang})
	}
	return out
}

// Map converts values to the settings table.
func (v Values) Map() map[string]string {
	langs := append([]string(nil), v.Langs...)
	return map[string]string{
		KeyCacheTTL:    strconv.Itoa(int(v.CacheTTL / time.Second)),
		KeyMaxText:     strconv.Itoa(v.MaxTextChars),
		KeyMaxBatch:    strconv.Itoa(v.MaxBatch),
		KeyMaxDetect:   strconv.Itoa(v.MaxDetectBatch),
		KeyIntra:       strconv.Itoa(v.IntraThreads),
		KeyInter:       strconv.Itoa(v.InterThreads),
		KeyNice:        strconv.Itoa(v.Nice),
		KeyQueue:       strconv.Itoa(v.QueueLength),
		KeyReqPerMin:   strconv.Itoa(v.DefaultReqPerMin),
		KeyDaily:       strconv.Itoa(v.DefaultDaily),
		KeyMonthly:     strconv.Itoa(v.DefaultMonthly),
		KeyMaintenance: boolStr(v.Maintenance),
		KeyAnon:        boolStr(v.AnonEnabled),
		KeyPrivacy:     boolStr(v.PrivacyLog),
		KeyPrivacyTTL:  strconv.Itoa(int(v.PrivacyTTL / time.Second)),
		KeyPairs:       strings.Join(langs, ","),
		KeyTarget:      v.DefaultTarget,
		KeyAnonReq:     strconv.Itoa(v.AnonPerHour),
		KeyAnonChars:   strconv.Itoa(v.AnonCharsPerHour),
		KeyTimeout:     strconv.Itoa(int(v.RequestTimeout / time.Second)),
	}
}

// Parse reads a settings map. Missing keys keep the defaults.
func Parse(m map[string]string, base Values) Values {
	v := base
	if n, ok := atoi(m, KeyCacheTTL); ok && n > 0 {
		v.CacheTTL = time.Duration(n) * time.Second
	}
	if n, ok := atoi(m, KeyMaxText); ok && n > 0 {
		v.MaxTextChars = n
	}
	if n, ok := atoi(m, KeyMaxBatch); ok && n > 0 {
		v.MaxBatch = n
	}
	if n, ok := atoi(m, KeyMaxDetect); ok && n > 0 {
		v.MaxDetectBatch = n
	}
	if n, ok := atoi(m, KeyIntra); ok && n > 0 {
		v.IntraThreads = n
	}
	if n, ok := atoi(m, KeyInter); ok && n > 0 {
		v.InterThreads = n
	}
	if n, ok := atoi(m, KeyNice); ok {
		v.Nice = n
	}
	if n, ok := atoi(m, KeyQueue); ok && n >= 0 {
		v.QueueLength = n
	}
	if n, ok := atoi(m, KeyReqPerMin); ok {
		v.DefaultReqPerMin = n
	}
	if n, ok := atoi(m, KeyDaily); ok {
		v.DefaultDaily = n
	}
	if n, ok := atoi(m, KeyMonthly); ok {
		v.DefaultMonthly = n
	}
	if b, ok := atob(m, KeyMaintenance); ok {
		v.Maintenance = b
	}
	if b, ok := atob(m, KeyAnon); ok {
		v.AnonEnabled = b
	}
	if b, ok := atob(m, KeyPrivacy); ok {
		v.PrivacyLog = b
	}
	if n, ok := atoi(m, KeyPrivacyTTL); ok && n > 0 {
		v.PrivacyTTL = time.Duration(n) * time.Second
	}
	if s, ok := m[KeyPairs]; ok {
		v.Langs = splitLangs(s)
	}
	if s := strings.TrimSpace(m[KeyTarget]); s != "" {
		v.DefaultTarget = strings.ToLower(s)
	}
	if n, ok := atoi(m, KeyAnonReq); ok && n > 0 {
		v.AnonPerHour = n
	}
	if n, ok := atoi(m, KeyAnonChars); ok && n > 0 {
		v.AnonCharsPerHour = n
	}
	if n, ok := atoi(m, KeyTimeout); ok && n > 0 {
		v.RequestTimeout = time.Duration(n) * time.Second
	}
	if v.IntraThreads < 1 {
		v.IntraThreads = 1
	}
	if v.InterThreads < 1 {
		v.InterThreads = 1
	}
	if v.DefaultTarget == "" {
		v.DefaultTarget = "en"
	}
	return v
}

func splitLangs(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" || part == "en" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

func atoi(m map[string]string, k string) (int, bool) {
	s, ok := m[k]
	if !ok || strings.TrimSpace(s) == "" {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return n, true
}

func atob(m map[string]string, k string) (bool, bool) {
	s, ok := m[k]
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
