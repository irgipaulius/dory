// Package paths finds committed app files and the on-disk data directory.
package paths

import (
	"os"
	"path/filepath"

	"github.com/irgipaulius/cogs/pkg/release"
)

// Asset resolves a path relative to the app root. Release snapshots win, then
// a walk up to cogs.app.toml (tests and `go run`).
func Asset(rel string) string {
	p := release.AppFile(rel)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if root := Find(); root != "" {
		alt := filepath.Join(root, rel)
		if _, err := os.Stat(alt); err == nil {
			return alt
		}
	}
	return p
}

// Find walks up from the working directory to the app root.
func Find() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "cogs.app.toml")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// DataDir is DORY_DATA_DIR or the directory containing the database file.
func DataDir(dbPath string) string {
	if v := os.Getenv("DORY_DATA_DIR"); v != "" {
		return v
	}
	return filepath.Dir(dbPath)
}

// EngineDir is the persistent engine tree (survives release swaps).
func EngineDir(dbPath string) string {
	if v := os.Getenv("DORY_ENGINE_DIR"); v != "" {
		return v
	}
	return filepath.Join(DataDir(dbPath), "engine")
}
