package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type sample struct {
	Name  string   `json:"name"`
	Items []string `json:"items"`
	Count int      `json:"count"`
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.json")
	want := sample{Name: "a", Items: []string{"x", "y"}, Count: 3}
	if err := WriteJSON(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadJSON(path, func() sample { return sample{} })
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != want.Name || len(got.Items) != 2 || got.Count != 3 {
		t.Errorf("got %+v", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
}

func TestMissingGivesDefault(t *testing.T) {
	got, err := LoadJSON(filepath.Join(t.TempDir(), "none.json"), func() sample { return sample{Count: 7} })
	if err != nil || got.Count != 7 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestDefaultsKeptForMissingFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partial.json")
	if err := os.WriteFile(path, []byte(`{"name": "b"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadJSON(path, func() sample { return sample{Count: 7} })
	if err != nil || got.Name != "b" || got.Count != 7 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestInvalidIsBackedUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte(`{"name": `), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadJSON(path, func() sample { return sample{Count: 1} })
	if err == nil || got.Count != 1 {
		t.Errorf("got %+v, %v", got, err)
	}
	if data, err := os.ReadFile(path + ".bak"); err != nil || string(data) != `{"name": ` {
		t.Errorf("backup = %q, %v", data, err)
	}
}

func TestOnlyInvalidFilesMayBeReplaced(t *testing.T) {
	dir := t.TempDir()
	def := func() sample { return sample{} }
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadJSON(broken, def); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid file: %v", err)
	}
	// A directory can't be read as a file.
	if _, err := LoadJSON(dir, def); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("unreadable file: %v", err)
	}
}
