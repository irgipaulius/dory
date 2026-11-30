package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestHealthWhileBuildingAndQueueOverflow(t *testing.T) {
	building := &fakeEngine{ready: false, state: "building"}
	l := newLab(t, building)
	code, body, _ := l.do(t, http.MethodGet, "/health", "", nil)
	if code != 200 || body["ok"] != true || body["engine"] != "building" || body["models_ready"] != false {
		t.Fatalf("health %d %v", code, body)
	}
	if _, ok := body["jobs"]; !ok {
		t.Fatal("health missing jobs")
	}
	tok := l.token(t, nil)
	code, _, hdr := l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "Hallo", "source": "de", "target": "en"})
	if code != http.StatusServiceUnavailable || hdr.Get("Retry-After") == "" {
		t.Fatalf("not ready %d retry %q", code, hdr.Get("Retry-After"))
	}

	block := make(chan struct{})
	ready := &fakeEngine{ready: true, block: block}
	l2 := newLab(t, ready)
	if err := l2.db.UpdateSettings(context.Background(), map[string]string{"queue_length": "1", "worker_inter": "1"}); err != nil {
		t.Fatal(err)
	}
	tok = l2.token(t, nil)
	payload := map[string]any{"q": "Hallo", "source": "de", "target": "en"}
	var wg sync.WaitGroup
	codes := make(chan int, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _, _ := l2.do(t, http.MethodPost, "/v1/translate", tok, payload)
			codes <- status
		}()
		time.Sleep(30 * time.Millisecond)
	}
	deadline := time.After(2 * time.Second)
	var saw429 bool
	for !saw429 {
		select {
		case status := <-codes:
			if status == http.StatusTooManyRequests {
				saw429 = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for 429")
		}
	}
	close(block)
	wg.Wait()
	if !saw429 {
		t.Fatal("queue did not overflow")
	}
}
