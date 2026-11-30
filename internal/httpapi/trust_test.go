package httpapi

import (
	"net/http"
	"testing"
)

func TestCountryHeaderTrustAndSettings(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	tok := l.token(t, nil)
	body := map[string]any{"q": "hello", "source": "en", "target": "en"}

	code, _, _ := l.doClient(t, http.DefaultClient, http.MethodPost, "/v1/translate", tok, body, map[string]string{"CF-IPCountry": "DE"})
	if code != 200 {
		t.Fatal(code)
	}
	code, _, _ = l.doClient(t, http.DefaultClient, http.MethodPost, "/v1/translate", tok, body, map[string]string{
		"CF-Ray": "abc", "CF-IPCountry": "DE", "CF-Connecting-IP": "203.0.113.9",
	})
	if code != 200 {
		t.Fatal(code)
	}
	c := authed(t)
	csrf := l.login(t, c)
	_, logBody, _ := l.doClient(t, c, http.MethodGet, "/admin/api/log", "", nil, map[string]string{"X-CSRF-Token": csrf})
	entries, _ := logBody["entries"].([]any)
	var sawLocal, sawDE bool
	for _, e := range entries {
		row := e.(map[string]any)
		if row["path"] != "/v1/translate" {
			continue
		}
		switch row["country"] {
		case "LOCAL":
			sawLocal = true
			if row["text_in"] != nil && row["text_in"] != "" {
				t.Fatalf("stored text by default: %v", row)
			}
		case "DE":
			sawDE = true
		}
	}
	if !sawLocal || !sawDE {
		t.Fatalf("countries local=%v de=%v log=%v", sawLocal, sawDE, logBody)
	}

	code, _, _ = l.doClient(t, c, http.MethodPatch, "/admin/api/settings", "", map[string]string{
		"maintenance": "1", "cache_ttl_seconds": "60",
	}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatal(code)
	}
	code, again, _ := l.doClient(t, c, http.MethodGet, "/admin/api/settings", "", nil, nil)
	if code != 200 || again["settings"].(map[string]any)["maintenance"] != "1" {
		t.Fatalf("settings not persisted: %v", again)
	}
	code, _, hdr := l.do(t, http.MethodPost, "/v1/translate", tok, body)
	if code != http.StatusServiceUnavailable || hdr.Get("Retry-After") == "" {
		t.Fatalf("maintenance %d", code)
	}
}
