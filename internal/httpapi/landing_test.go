package httpapi

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/irgipaulius/dory/internal/paths"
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
	for _, needle := range []string{"Authorization: Bearer", "/v1/translate", "/docs", "/admin", "/mascot", "https://dory.hyperreader.eu"} {
		if !strings.Contains(page, needle) {
			t.Fatalf("landing missing %s", needle)
		}
	}
	for _, banned := range []string{"MUUUUAAAAAAAA", "transla-a-a-a-a-ating", "dory-api.hyperreader.eu"} {
		if strings.Contains(page, banned) {
			t.Fatalf("landing still has %s", banned)
		}
	}

	icon, err := http.Get(l.srv.URL + "/mascot")
	if err != nil {
		t.Fatal(err)
	}
	defer icon.Body.Close()
	if icon.StatusCode != 200 || !strings.Contains(icon.Header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("placeholder mascot %d %s", icon.StatusCode, icon.Header.Get("Content-Type"))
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

func TestMascotFileIsServedWhenPresent(t *testing.T) {
	root := paths.Find()
	if root == "" {
		t.Fatal("app root not found")
	}
	dest := filepath.Join(root, MascotRel)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Skip("web/mascot.png already present")
	}
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	if err := os.WriteFile(dest, png, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dest) })

	l := newLab(t, &fakeEngine{ready: true})
	res, err := http.Get(l.srv.URL + "/mascot")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "image/png") {
		t.Fatalf("mascot %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if string(raw) != string(png) {
		t.Fatal("mascot body was not the file")
	}
}
