package httpapi

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAdminLoginLockoutAndSession(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	c := authed(t)
	for i := 0; i < 5; i++ {
		code, _, _ := l.doClient(t, c, http.MethodPost, "/admin/login", "", map[string]string{"user": "admin", "password": "nope"}, nil)
		if i < 4 && code != http.StatusUnauthorized {
			t.Fatalf("attempt %d -> %d", i, code)
		}
	}
	code, _, hdr := l.doClient(t, c, http.MethodPost, "/admin/login", "", map[string]string{"user": "admin", "password": "secret"}, nil)
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("lockout %d retry %q", code, hdr.Get("Retry-After"))
	}

	l2 := newLab(t, &fakeEngine{ready: true})
	code, _, _ = l2.do(t, http.MethodGet, "/admin/api/tokens", "", nil)
	if code != http.StatusForbidden {
		t.Fatalf("no session %d", code)
	}
	c2 := authed(t)
	csrf := l2.login(t, c2)
	code, body, _ := l2.doClient(t, c2, http.MethodGet, "/admin/api/settings", "", nil, nil)
	if code != 200 || body["settings"] == nil {
		t.Fatalf("settings %d %v", code, body)
	}
	code, _, _ = l2.doClient(t, c2, http.MethodPost, "/admin/logout", "", map[string]any{}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("logout %d", code)
	}
	code, _, _ = l2.doClient(t, c2, http.MethodGet, "/admin/api/tokens", "", nil, nil)
	if code != http.StatusForbidden {
		t.Fatalf("after logout %d", code)
	}
}

func TestAdminMapAssets(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	res, err := http.Get(l.srv.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	page := string(raw)
	if res.StatusCode != 200 || !strings.Contains(page, "/admin/assets/maplibre-gl.js") || !strings.Contains(page, "world-a2.json") {
		t.Fatalf("admin shell %d", res.StatusCode)
	}
	code, body, _ := l.do(t, http.MethodGet, "/admin/assets/world-a2.json", "", nil)
	if code != 200 || body["type"] != "FeatureCollection" {
		t.Fatalf("world %d %v", code, body["type"])
	}
}
