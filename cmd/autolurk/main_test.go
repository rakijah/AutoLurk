package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckFormat(t *testing.T) {
	fresh := t.TempDir()
	if err := checkFormat(fresh); err != nil {
		t.Fatalf("fresh directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "format.json")); err != nil {
		t.Fatal("format.json was not written")
	}
	if err := checkFormat(fresh); err != nil {
		t.Fatalf("marked directory: %v", err)
	}

	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "accounts.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkFormat(old); err == nil || err.Error() != "1.x data found, see the 2.0.0 release notes" {
		t.Fatalf("1.x directory: %v", err)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "format.json"), []byte(`{"version":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if checkFormat(other) == nil {
		t.Fatal("another format version must be refused")
	}
}
