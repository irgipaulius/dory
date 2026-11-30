// Package db opens SQLite and applies the embedded goose migrations.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"github.com/irgipaulius/cogs/pkg/sqliteopen"
	"github.com/irgipaulius/dory/migrations"
	"github.com/pressly/goose/v3"
)

// Open creates the parent directory and the CoGS reader/writer pools.
func Open(path string) (*sqliteopen.Pools, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	return sqliteopen.Open(sqliteopen.Config{Path: path, ReaderConns: 8})
}

// Migrate applies forward-only goose migrations. Running it twice is a no-op
// once every file has been applied.
func Migrate(ctx context.Context, sqlDB *sql.DB) (int64, error) {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("sqlite"); err != nil {
		return 0, err
	}
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return 0, fmt.Errorf("migrate: %w", err)
	}
	return goose.GetDBVersionContext(ctx, sqlDB)
}
