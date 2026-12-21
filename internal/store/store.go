// Package store reads and writes the JSON files in the data directory.
package store

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrInvalid means a file isn't valid JSON and a copy of it was saved. After any other error the file must be kept.
var ErrInvalid = errors.New("invalid file")

// WriteJSON replaces the file atomically with v as indented JSON.
func WriteJSON(path string, v any) error {
	data, err := json.Marshal(v, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return WriteFile(path, append(data, '\n'))
}

// WriteFile replaces the file atomically.
func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// LoadJSON reads the file, starting from def. A missing file returns def. A file that
// isn't valid JSON is copied to path.bak and def is returned with ErrInvalid.
func LoadJSON[T any](path string, def func() T) (T, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return def(), nil
	}
	if err != nil {
		return def(), err
	}
	v := def()
	if err := json.Unmarshal(data, &v); err != nil {
		if backupErr := os.WriteFile(path+".bak", data, 0o600); backupErr != nil {
			return def(), fmt.Errorf("backing up %s: %w", path, backupErr)
		}
		return def(), fmt.Errorf("%w: a copy of %s was saved as %s.bak: %w", ErrInvalid, filepath.Base(path), filepath.Base(path), err)
	}
	return v, nil
}

func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	f.Close()
}
