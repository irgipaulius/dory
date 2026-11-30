package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateTwiceIsNoop(t *testing.T) {
	pools, err := Open(filepath.Join(t.TempDir(), "dory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pools.Close()
	v1, err := Migrate(context.Background(), pools.Writer)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := Migrate(context.Background(), pools.Writer)
	if err != nil {
		t.Fatal(err)
	}
	if v1 == 0 || v1 != v2 {
		t.Fatalf("versions %d then %d", v1, v2)
	}
}
