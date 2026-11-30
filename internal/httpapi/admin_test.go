package httpapi

import (
	"net/http"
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
