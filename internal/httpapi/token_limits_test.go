package httpapi

import (
	"context"
	"net/http"
	"testing"
)

func TestPatchTokenLimitsAndApproveQuotas(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	plain := l.token(t, map[string]any{"name": "roomy", "daily_char_quota": 100000, "req_per_min": 0})
	c := authed(t)
	csrf := l.login(t, c)
	rows, err := l.db.ListTokens(context.Background())
	if err != nil || len(rows) == 0 {
		t.Fatal(err, rows)
	}
	id := rows[0].ID
	code, rec, _ := l.doClient(t, c, http.MethodPatch, "/admin/api/tokens/"+id, "", map[string]any{
		"req_per_min": 1, "daily_char_quota": 100000, "monthly_char_quota": 0,
	}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("patch %d %v", code, rec)
	}
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", plain, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != 200 {
		t.Fatalf("first after patch %d", code)
	}
	code, _, hdr := l.do(t, http.MethodPost, "/v1/translate", plain, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("patched limit %d retry %q", code, hdr.Get("Retry-After"))
	}

	code, created, _ := l.do(t, http.MethodPost, "/v1/access-requests", "", map[string]string{"name": "limited"})
	if code != 201 {
		t.Fatalf("request %d %v", code, created)
	}
	reqID := created["id"].(string)
	code, approved, _ := l.doClient(t, c, http.MethodPost, "/admin/api/requests/"+reqID+"/approve", "", map[string]any{
		"req_per_min": 1, "daily_char_quota": 100000,
	}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("approve %d %v", code, approved)
	}
	tok := approved["token"].(string)
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != 200 {
		t.Fatalf("approved first %d", code)
	}
	code, _, hdr = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != http.StatusTooManyRequests {
		t.Fatalf("approved quota %d retry %q", code, hdr.Get("Retry-After"))
	}
}
