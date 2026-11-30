package httpapi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAccessRequestStatusLink(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	res, err := http.Get(l.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	// The landing page points requesters at the bookmarkable status link.
	// Read it from the file via the served HTML.
	// (JS builds the sentence; the source must contain the instruction.)
	code, created, _ := l.do(t, http.MethodPost, "/v1/access-requests", "", map[string]string{
		"name": "Sam", "note": "for the reader", "contact": "sam@example.com",
	})
	if code != http.StatusCreated {
		t.Fatalf("request %d %v", code, created)
	}
	id, _ := created["id"].(string)
	secret, _ := created["secret"].(string)
	statusURL, _ := created["status_url"].(string)
	if id == "" || secret == "" || !strings.HasSuffix(statusURL, "/v1/access-requests/"+id+"/"+secret) {
		t.Fatalf("create response %v", created)
	}
	stored, err := l.db.PlaintextStored(context.Background(), secret)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("status secret was stored in plaintext")
	}

	code, pending, _ := l.do(t, http.MethodGet, statusURL, "", nil)
	if code != 200 || pending["status"] != "pending" {
		t.Fatalf("pending %d %v", code, pending)
	}
	code, _, _ = l.do(t, http.MethodGet, "/v1/access-requests/"+id+"/nope", "", nil)
	if code != http.StatusNotFound {
		t.Fatalf("bad secret %d", code)
	}

	c := authed(t)
	csrf := l.login(t, c)
	code, approved, _ := l.doClient(t, c, http.MethodPost, "/admin/api/requests/"+id+"/approve", "", map[string]any{}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("approve %d %v", code, approved)
	}
	adminTok, _ := approved["token"].(string)
	if adminTok == "" {
		t.Fatal("approve did not show a token")
	}
	if _, ok := approved["claim_url"]; ok {
		t.Fatal("claim_url should be gone")
	}

	code, first, _ := l.do(t, http.MethodGet, statusURL, "", nil)
	if code != 200 || first["status"] != "approved" {
		t.Fatalf("first status %d %v", code, first)
	}
	tok, _ := first["token"].(string)
	if tok == "" || tok != adminTok {
		t.Fatalf("first status token %v", first)
	}
	stored, err = l.db.PlaintextStored(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("token plaintext was stored")
	}
	code, body, _ := l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != 200 {
		t.Fatalf("approved token %d %v", code, body)
	}

	code, second, _ := l.do(t, http.MethodGet, statusURL, "", nil)
	if code != 200 || second["status"] != "approved" {
		t.Fatalf("second status %d %v", code, second)
	}
	if _, ok := second["token"]; ok {
		t.Fatalf("token shown twice: %v", second)
	}

	page, err := http.Get(l.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	raw, _ := io.ReadAll(page.Body)
	if !strings.Contains(string(raw), "Bookmark this, your token appears here once approved") {
		t.Fatal("landing missing bookmark instruction")
	}
}
