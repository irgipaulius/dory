package httpapi

import "net/http"
import "testing"

func TestAccessRequestApproval(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	code, created, _ := l.do(t, http.MethodPost, "/v1/access-requests", "", map[string]string{
		"name": "Sam", "note": "for the reader", "contact": "sam@example.com",
	})
	if code != http.StatusCreated {
		t.Fatalf("request %d %v", code, created)
	}
	code, _, _ = l.do(t, http.MethodPost, "/v1/translate", "dory_not-a-real-token", map[string]any{
		"q": "hello", "source": "en", "target": "en",
	})
	if code != http.StatusUnauthorized {
		t.Fatalf("unapproved %d", code)
	}
	c := authed(t)
	csrf := l.login(t, c)
	id := created["id"].(string)
	code, approved, _ := l.doClient(t, c, http.MethodPost, "/admin/api/requests/"+id+"/approve", "", map[string]any{}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("approve %d %v", code, approved)
	}
	tok, _ := approved["token"].(string)
	if tok == "" {
		t.Fatal("approve did not show a token")
	}
	code, body, _ := l.do(t, http.MethodPost, "/v1/translate", tok, map[string]any{"q": "hello", "source": "en", "target": "en"})
	if code != 200 {
		t.Fatalf("approved token %d %v", code, body)
	}
}
