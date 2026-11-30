package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestDetectPassthroughAndValidation(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	tok := l.token(t, nil)

	code, body, _ := l.do(t, http.MethodPost, "/v1/detect", tok, map[string]string{"text": "Guten Morgen, wie geht es dir heute?"})
	if code != 200 {
		t.Fatalf("detect %d %v", code, body)
	}
	if body["language"] != "de" {
		t.Fatalf("language %v", body["language"])
	}

	code, body, _ = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{
		"q": "This sentence is already written in English.", "source": "auto", "target": "en",
	})
	if code != 200 {
		t.Fatalf("passthrough %d %v", code, body)
	}
	tr := body["translations"].([]any)[0].(map[string]any)
	if tr["passthrough"] != true {
		t.Fatalf("expected passthrough: %v", tr)
	}
	if tr["text"] != "This sentence is already written in English." {
		t.Fatalf("text changed: %v", tr["text"])
	}
	if l.eng.Calls() != 0 {
		t.Fatal("passthrough called the worker")
	}

	code, body, _ = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "   ", "source": "en", "target": "en"})
	if code != 400 {
		t.Fatalf("empty %d %v", code, body)
	}
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"source": "en"})
	if code != 400 {
		t.Fatalf("missing q %d", code)
	}

	code, spec, _ := l.do(t, http.MethodGet, "/openapi.json", "", nil)
	if code != 200 || spec["openapi"] == nil {
		t.Fatalf("openapi %d %v", code, spec)
	}

	code, langs, _ := l.do(t, http.MethodGet, "/v1/languages", tok, nil)
	if code != 200 {
		t.Fatalf("languages %d %v", code, langs)
	}
	if langs["default_target"] != "en" {
		t.Fatal(langs)
	}
	_ = strings.ToLower("ok")
}
