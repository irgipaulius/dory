package httpapi

import (
	"net/http"
	"testing"
	"time"
)

func TestCacheHitIsFastAndSkipsWorker(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true, delay: 80 * time.Millisecond})
	tok := l.token(t, nil)
	body := map[string]any{"q": "Hallo Welt", "source": "de", "target": "en"}
	code, first, _ := l.do(t, http.MethodPost, "/v1/translate", tok, body)
	if code != 200 {
		t.Fatalf("miss %d %v", code, first)
	}
	start := time.Now()
	code, second, hdr := l.do(t, http.MethodPost, "/v1/translate", tok, body)
	elapsed := time.Since(start)
	if code != 200 {
		t.Fatalf("hit %d %v", code, second)
	}
	if hdr.Get("X-Dory-Cache") != "hit" {
		t.Fatalf("header %q", hdr.Get("X-Dory-Cache"))
	}
	if elapsed > 50*time.Millisecond {
		t.Fatalf("hit took %s", elapsed)
	}
	if l.eng.Calls() != 1 {
		t.Fatalf("worker calls %d", l.eng.Calls())
	}
}
