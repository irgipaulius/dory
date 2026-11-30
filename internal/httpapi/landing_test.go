package httpapi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLandingAndAnonLimit(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	res, err := http.Get(l.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if !strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		t.Fatal(res.Header.Get("Content-Type"))
	}
	page := string(raw)
	for _, needle := range []string{"MUUUUAAAAAAAA", "transla-a-a-a-a-ating", "Authorization: Bearer", "/v1/translate", "/docs", "/admin"} {
		if !strings.Contains(page, needle) {
			t.Fatalf("landing missing %s", needle)
		}
	}

	if err := l.db.UpdateSettings(context.Background(), map[string]string{"anon_req_per_hour": "2"}); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"q": "hello", "source": "en", "target": "en"}
	for i := 0; i < 2; i++ {
		code, resp, _ := l.do(t, http.MethodPost, "/v1/translate", "", body)
		if code != 200 {
			t.Fatalf("anon %d %v", code, resp)
		}
	}
	code, resp, hdr := l.do(t, http.MethodPost, "/v1/translate", "", body)
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("anon limit %d %v retry %q", code, resp, hdr.Get("Retry-After"))
	}
}
