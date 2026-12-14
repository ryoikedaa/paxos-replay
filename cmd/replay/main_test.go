package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMalformedTraceExit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	body := []byte(`{"version":1,"id":"bad","events":[{"seq":1,"type":"nope"}],"expect":{"assertions":[]}}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	code := cmdReplay([]string{"--trace", path, "--variant", "reference"})
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestUnknownVariantExit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ok.json")
	body := []byte(`{"version":1,"id":"ok","events":[{"seq":1,"type":"restart","actor":"r1"}],"expect":{"assertions":[]}}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	code := cmdReplay([]string{"--trace", path, "--variant", "not-a-variant"})
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}
