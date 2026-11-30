package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Regression: sentencepiece.pc Requires.private protobuf-lite, so pkg-config
// --exists sentencepiece fails unless protobuf is installed too.
func TestFreeBSDRequiresIncludeProtobuf(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller path")
	}
	toml := filepath.Join(filepath.Dir(file), "..", "..", "cogs.app.toml")
	b, err := os.ReadFile(toml)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "requires_freebsd") {
			if !strings.Contains(line, "protobuf") {
				t.Fatalf("requires_freebsd must include protobuf: %s", line)
			}
			return
		}
	}
	t.Fatal("requires_freebsd missing")
}
