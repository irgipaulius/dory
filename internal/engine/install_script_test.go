package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Regression: BUILD_CLI=ON made CTranslate2 require the cxxopts submodule,
// so `engine.sh --install` failed on a normal (non-recursive) clone.
func TestEngineInstallDoesNotBuildCT2CLI(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller path")
	}
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "engine.sh")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "-DBUILD_CLI=OFF") {
		t.Fatal("engine.sh should configure CTranslate2 with BUILD_CLI=OFF")
	}
	if strings.Contains(s, "-DBUILD_CLI=ON") {
		t.Fatal("engine.sh still enables the CTranslate2 CLI (needs git submodules)")
	}
}

func TestEngineInstallInitsRequiredCT2Submodules(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller path")
	}
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "engine.sh")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "submodule update --init third_party/spdlog third_party/cpu_features") {
		t.Fatal("engine.sh should init the CTranslate2 submodules cmake always needs")
	}
}
