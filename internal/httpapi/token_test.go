package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/irgipaulius/dory/internal/queries"
)

func TestTokenExpiryQuotaAndStorage(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	plain := l.token(t, map[string]any{"name": "meter", "daily_char_quota": 4, "req_per_min": 1})
	stored, err := l.db.PlaintextStored(context.Background(), plain)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("plaintext token was stored")
	}
	rows, err := l.db.ListTokens(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(err, rows)
	}
	if rows[0].Hash == plain || !strings.HasPrefix(rows[0].Prefix, "dory_") {
		t.Fatalf("row %+v", rows[0])
	}

	past := time.Now().Add(-time.Hour).UTC().Format(queries.TimeFmt)
	exp := l.token(t, map[string]any{"name": "old", "expires_at": past})
	code, _, _ := l.do(t, http.MethodPost, "/v1/translate", exp, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != http.StatusUnauthorized {
		t.Fatalf("expired %d", code)
	}

	code, body, hdr := l.do(t, http.MethodPost, "/v1/translate", plain, map[string]any{"q": "hello!", "source": "en", "target": "en"})
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("quota %d %v retry %q", code, body, hdr.Get("Retry-After"))
	}

	limited := l.token(t, map[string]any{"name": "rpm", "req_per_min": 1, "daily_char_quota": 100000})
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", limited, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != 200 {
		t.Fatalf("first %d", code)
	}
	code, _, hdr = l.do(t, http.MethodPost, "/v1/translate", limited, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("rate %d retry %q", code, hdr.Get("Retry-After"))
	}

	c := authed(t)
	csrf := l.login(t, c)
	id := rows[0].ID
	code, rotated, _ := l.doClient(t, c, http.MethodPost, "/admin/api/tokens/"+id+"/rotate", "", map[string]any{}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatal(code, rotated)
	}
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", plain, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != http.StatusUnauthorized {
		t.Fatalf("old token after rotate %d", code)
	}
}
