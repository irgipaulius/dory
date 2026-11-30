package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestDetectBatchAndQuotas(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	tok := l.token(t, map[string]any{"name": "detect", "req_per_min": 60, "daily_char_quota": 20, "monthly_char_quota": 20})

	code, body, _ := l.do(t, http.MethodPost, "/v1/detect", tok, map[string]string{"text": "Guten Morgen, wie geht es dir heute?"})
	if code != 200 {
		t.Fatalf("text form %d %v", code, body)
	}
	if body["language"] != "de" || body["is_target"] != false {
		t.Fatalf("text form body %v", body)
	}

	code, body, _ = l.do(t, http.MethodPost, "/v1/detect", tok, map[string]any{"q": "Guten Morgen, wie geht es dir heute?"})
	if code != 200 {
		t.Fatalf("q string %d %v", code, body)
	}
	dets, ok := body["detections"].([]any)
	if !ok || len(dets) != 1 {
		t.Fatalf("q string detections %v", body)
	}
	one := dets[0].(map[string]any)
	if one["language"] != "de" || one["is_target"] != false {
		t.Fatalf("q string item %v", one)
	}

	code, body, _ = l.do(t, http.MethodPost, "/v1/detect", tok, map[string]any{
		"q": []string{
			"Guten Morgen, wie geht es dir heute?",
			"This sentence is already written in English.",
		},
	})
	if code != 200 {
		t.Fatalf("q batch %d %v", code, body)
	}
	dets = body["detections"].([]any)
	if len(dets) != 2 {
		t.Fatalf("batch length %v", body)
	}
	first, second := dets[0].(map[string]any), dets[1].(map[string]any)
	if first["language"] != "de" || first["is_target"] != false {
		t.Fatalf("first %v", first)
	}
	if second["language"] != "en" || second["is_target"] != true {
		t.Fatalf("second %v", second)
	}

	// Characters in that batch would exhaust the daily quota if they counted.
	code, body, _ = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{
		"q": "hello", "source": "en", "target": "en",
	})
	if code != 200 {
		t.Fatalf("translate after detect should be under char quota, got %d %v", code, body)
	}

	if err := l.db.UpdateSettings(context.Background(), map[string]string{"max_detect_batch": "2"}); err != nil {
		t.Fatal(err)
	}
	code, body, _ = l.do(t, http.MethodPost, "/v1/detect", tok, map[string]any{"q": []string{"Hallo Welt", "Bonjour le monde", "Ciao mondo"}})
	if code != 400 {
		t.Fatalf("over cap %d %v", code, body)
	}
}

func TestDetectAuthAndRateLimit(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	code, body, _ := l.do(t, http.MethodPost, "/v1/detect", "dory_not-a-real-token", map[string]any{"q": []string{"Hallo Welt", "Hello world"}})
	if code != http.StatusUnauthorized {
		t.Fatalf("bad token %d %v", code, body)
	}

	tok := l.token(t, map[string]any{"name": "rpm", "req_per_min": 1, "daily_char_quota": 100000})
	batch := map[string]any{"q": []string{"Hallo Welt, guten Morgen.", "Bonjour le monde aujourd'hui.", "Hello there my friend."}}
	code, body, _ = l.do(t, http.MethodPost, "/v1/detect", tok, batch)
	if code != 200 {
		t.Fatalf("first batch %d %v", code, body)
	}
	dets := body["detections"].([]any)
	if len(dets) != 3 {
		t.Fatalf("batch should be one request with 3 detections, got %v", body)
	}
	code, _, hdr := l.do(t, http.MethodPost, "/v1/detect", tok, batch)
	if code != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" {
		t.Fatalf("second batch should hit req_per_min, got %d retry %q", code, hdr.Get("Retry-After"))
	}
}

func TestDetectSkipsTranslationQueue(t *testing.T) {
	building := &fakeEngine{ready: false, state: "building"}
	l := newLab(t, building)
	tok := l.token(t, nil)
	code, body, _ := l.do(t, http.MethodPost, "/v1/detect", tok, map[string]any{"q": []string{"Hallo Welt", "Hello world"}})
	if code != 200 {
		t.Fatalf("detect while engine building %d %v", code, body)
	}
	if building.Calls() != 0 {
		t.Fatal("detect called the engine")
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
	started := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		close(started)
		_, _, _ = l2.do(t, http.MethodPost, "/v1/translate", tok, payload)
	}()
	<-started
	time.Sleep(50 * time.Millisecond)
	code, body, _ = l2.do(t, http.MethodPost, "/v1/detect", tok, map[string]any{"q": []string{"Hallo Welt", "Hello world"}})
	if code != 200 {
		t.Fatalf("detect while queue busy %d %v", code, body)
	}
	close(block)
	wg.Wait()
}
