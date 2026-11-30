package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/irgipaulius/dory/internal/db"
	"github.com/irgipaulius/dory/internal/detect"
	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/gate"
	"github.com/irgipaulius/dory/internal/queries"
	"golang.org/x/crypto/bcrypt"
)

var sharedDetect = detect.New()

type fakeEngine struct {
	mu      sync.Mutex
	calls   int
	delay   time.Duration
	ready   bool
	state   string
	version string
	out     string
	block   chan struct{}
}

func (f *fakeEngine) Translate(ctx context.Context, items []engine.Item) ([]engine.Translation, error) {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	out := make([]engine.Translation, len(items))
	text := f.out
	if text == "" {
		text = "Hello World"
	}
	ver := f.version
	if ver == "" {
		ver = "opus-mt-de-en@test"
	}
	for i := range items {
		out[i] = engine.Translation{Text: text, ModelVersion: ver}
	}
	return out, nil
}

func (f *fakeEngine) ModelVersion(source, target string) (string, bool) {
	if !f.ready {
		return "", false
	}
	if f.version == "" {
		return "opus-mt-" + source + "-" + target + "@test", true
	}
	return f.version, true
}

func (f *fakeEngine) Status() engine.Status {
	state := f.state
	if state == "" {
		if f.ready {
			state = "ready"
		} else {
			state = "building"
		}
	}
	return engine.Status{State: state, ModelsReady: f.ready}
}

func (f *fakeEngine) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type lab struct {
	srv *httptest.Server
	db  *queries.DB
	eng *fakeEngine
}

func newLab(t *testing.T, eng *fakeEngine) *lab {
	t.Helper()
	if eng == nil {
		eng = &fakeEngine{ready: true}
	}
	dir := t.TempDir()
	pools, err := db.Open(filepath.Join(dir, "dory.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(context.Background(), pools.Writer); err != nil {
		t.Fatal(err)
	}
	q := &queries.DB{W: pools.Writer, R: pools.Reader}
	if err := q.EnsureDefaults(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	h := httpapiServer(q, eng, string(hash))
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		_ = pools.Close()
	})
	return &lab{srv: srv, db: q, eng: eng}
}

func httpapiServer(q *queries.DB, eng engine.Translator, hash string) *Server {
	return New(&Server{
		DB: q, Engine: eng, Gate: gate.New(1, 8), Detect: sharedDetect,
		SessionSecret: []byte("test-session-secret-32bytes!!"),
		AdminUser:     "admin", AdminHash: hash,
		InternalToken: "internal-test-token",
		TokenKey:      "test-token-key-do-not-use-in-prod",
		AnonDefault:   true, MaxBody: 1 << 20,
	})
}

func (l *lab) do(t *testing.T, method, path, token string, body any) (int, map[string]any, http.Header) {
	t.Helper()
	return l.doClient(t, http.DefaultClient, method, path, token, body, nil)
}

func (l *lab) doClient(t *testing.T, c *http.Client, method, path, token string, body any, hdr map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, l.srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, res.Header
}

func authed(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func (l *lab) login(t *testing.T, c *http.Client) string {
	t.Helper()
	code, body, _ := l.doClient(t, c, http.MethodPost, "/admin/login", "", map[string]string{"user": "admin", "password": "secret"}, nil)
	if code != 200 {
		t.Fatalf("login %d %v", code, body)
	}
	return body["csrf"].(string)
}

func (l *lab) token(t *testing.T, fields map[string]any) string {
	t.Helper()
	c := authed(t)
	csrf := l.login(t, c)
	if fields == nil {
		fields = map[string]any{"name": "friend"}
	}
	code, body, _ := l.doClient(t, c, http.MethodPost, "/admin/api/tokens", "", fields, map[string]string{"X-CSRF-Token": csrf})
	if code != http.StatusCreated {
		t.Fatalf("create token %d %v", code, body)
	}
	return body["token"].(string)
}
