package boot

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirstBootWritesHashNotPassword(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("COGS_SESSION_SECRET=test-secret\nCOGS_LISTEN=127.0.0.1:18810\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	sec, err := Ensure(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "DORY_ADMIN_PASSWORD_HASH=$2") {
		t.Fatalf("hash missing: %s", text)
	}
	if !strings.Contains(text, "DORY_INTERNAL_TOKEN=") {
		t.Fatal("internal token missing")
	}
	logText := buf.String()
	pass := between(logText, `"password":"`, `"`)
	if pass == "" {
		t.Fatalf("password was not logged once: %s", logText)
	}
	if strings.Contains(text, pass) {
		t.Fatal("plaintext password was written to .env")
	}
	if sec.AdminUser != "admin" || sec.InternalToken == "" || !strings.HasPrefix(sec.AdminHash, "$2") {
		t.Fatalf("secrets %+v", sec)
	}
	if sec.TokenKey == "" || len(sec.TokenKey) < 32 {
		t.Fatal("token key missing")
	}
	if !strings.Contains(text, "DORY_TOKEN_KEY="+sec.TokenKey) {
		t.Fatal("token key was not written to .env")
	}
	if strings.Contains(logText, sec.TokenKey) {
		t.Fatal("token key was logged")
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("env mode %o", st.Mode().Perm())
	}
	buf.Reset()
	sec2, err := Ensure(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), `"password"`) {
		t.Fatal("second boot logged the password again")
	}
	if sec2.TokenKey != sec.TokenKey {
		t.Fatal("token key changed on second boot")
	}
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return s[:j]
}
