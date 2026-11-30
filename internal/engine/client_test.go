package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/irgipaulius/dory/internal/engine"
	"github.com/irgipaulius/dory/internal/paths"
)

func TestWorkerRoundTripAndEOSComment(t *testing.T) {
	root := paths.Find()
	src, err := os.ReadFile(filepath.Join(root, "engine", "dory_engine.cc"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "</s>") || !strings.Contains(string(src), "max_decoding_length") {
		t.Fatal("worker must document Marian source EOS and the decode cap")
	}

	sock := filepath.Join(os.TempDir(), fmt.Sprintf("dory-%d.sock", os.Getpid()))
	_ = os.Remove(sock)
	t.Cleanup(func() { _ = os.Remove(sock) })
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req map[string]any
		if err := json.NewDecoder(conn).Decode(&req); err != nil {
			return
		}
		_ = json.NewEncoder(conn).Encode(map[string]any{
			"op": "translate",
			"items": []map[string]string{{
				"text": "Hello World", "model_version": "opus-mt-de-en@test",
			}},
		})
	}()

	c := engine.Client{Path: sock}
	out, err := c.Translate(context.Background(), []engine.Item{{Text: "Hallo Welt", Source: "de", Target: "en"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Text != "Hello World" {
		t.Fatalf("%+v", out)
	}
}
