package engine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/irgipaulius/dory/internal/paths"
)

func TestEngineCheckAndHelp(t *testing.T) {
	root := paths.Find()
	if root == "" {
		t.Fatal("repo root not found")
	}
	script := filepath.Join(root, "scripts", "engine.sh")

	help := exec.Command("sh", script, "--help")
	if out, err := help.CombinedOutput(); err != nil {
		t.Fatalf("help: %v %s", err, out)
	}

	empty := t.TempDir()
	if err := os.Symlink("/bin/sh", filepath.Join(empty, "sh")); err != nil {
		t.Fatal(err)
	}
	fail := exec.Command("sh", script, "--check")
	fail.Env = []string{"PATH=" + empty, "HOME=" + empty}
	if err := fail.Run(); err == nil {
		t.Fatal("check succeeded without cmake or numpy")
	}

	bin := t.TempDir()
	stub := []byte("#!/bin/sh\nexit 0\n")
	for _, name := range []string{"cmake", "c++", "pkg-config", "python"} {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, stub, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/bin/sh", filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	ok := exec.Command("sh", script, "--check")
	ok.Env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"HOME=" + bin,
		"COGS_PYTHON=" + filepath.Join(bin, "python"),
	}
	if out, err := ok.CombinedOutput(); err != nil {
		t.Fatalf("mocked check failed: %v %s", err, out)
	}
}
