package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/irgipaulius/dory/internal/queries"
)

func TestRevealRequiresAdminAndLogsWithoutValue(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	plain := l.token(t, map[string]any{"name": "viewable"})
	rows, err := l.db.ListTokens(context.Background())
	if err != nil || len(rows) != 1 {
		t.Fatal(err, rows)
	}
	id := rows[0].ID

	code, body, _ := l.do(t, http.MethodGet, "/admin/api/tokens/"+id+"/reveal", "", nil)
	if code != http.StatusForbidden {
		t.Fatalf("unauth %d %v", code, body)
	}

	c := authed(t)
	csrf := l.login(t, c)
	code, revealed, _ := l.doClient(t, c, http.MethodGet, "/admin/api/tokens/"+id+"/reveal", "", nil, nil)
	if code != 200 || revealed["token"] != plain || revealed["revealable"] != true {
		t.Fatalf("reveal %d %v", code, revealed)
	}
	stored, err := l.db.PlaintextStored(context.Background(), plain)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("plaintext token was stored or written to the audit log")
	}
	aud, err := l.db.ListAudit(context.Background(), 10)
	if err != nil || len(aud) == 0 {
		t.Fatal(err, aud)
	}
	if aud[0].Action != "token.reveal" || aud[0].TargetID != id {
		t.Fatalf("audit %+v", aud[0])
	}
	if strings.Contains(aud[0].Detail, plain) {
		t.Fatal("audit stored the token")
	}
	_ = csrf
}

func TestRevealHashOnlyNeedsRotate(t *testing.T) {
	l := newLab(t, &fakeEngine{ready: true})
	plain := "dory_" + strings.Repeat("ab", 12)
	row := queries.Token{
		ID: "legacy", Name: "old", Prefix: tokenPrefix(plain),
		Hash: queries.HashSecret(plain), CreatedAt: "2020-01-01T00:00:00.000Z", Enabled: true,
	}
	if err := l.db.InsertToken(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	c := authed(t)
	_ = l.login(t, c)
	code, body, _ := l.doClient(t, c, http.MethodGet, "/admin/api/tokens/legacy/reveal", "", nil, nil)
	if code != 200 || body["revealable"] != false {
		t.Fatalf("legacy reveal %d %v", code, body)
	}
	msg, _ := body["message"].(string)
	if !strings.Contains(msg, "rotate to make viewable") {
		t.Fatalf("message %v", body)
	}

	c2 := authed(t)
	csrf := l.login(t, c2)
	code, rotated, _ := l.doClient(t, c2, http.MethodPost, "/admin/api/tokens/legacy/rotate", "", map[string]any{}, map[string]string{"X-CSRF-Token": csrf})
	if code != 200 {
		t.Fatalf("rotate %d %v", code, rotated)
	}
	newTok, _ := rotated["token"].(string)
	if newTok == "" || newTok == plain {
		t.Fatalf("rotate token %v", rotated)
	}
	code, revealed, _ := l.doClient(t, c2, http.MethodGet, "/admin/api/tokens/legacy/reveal", "", nil, nil)
	if code != 200 || revealed["token"] != newTok {
		t.Fatalf("after rotate %d %v", code, revealed)
	}
	stored, err := l.db.PlaintextStored(context.Background(), newTok)
	if err != nil {
		t.Fatal(err)
	}
	if stored {
		t.Fatal("rotated token stored in plaintext")
	}
}
