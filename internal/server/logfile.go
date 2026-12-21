package server

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"

	"github.com/rakijah/autolurk/internal/store"
)

// logFile is the log of one account, one JSON entry per line.
type logFile struct {
	path  string
	max   int
	lines int
}

func (f *logFile) load() ([]logEntry, error) {
	file, err := os.Open(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var entries []logEntry
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		f.lines++
		var e logEntry
		if json.Unmarshal(scanner.Bytes(), &e) == nil {
			entries = append(entries, e)
		}
	}
	if len(entries) > f.max {
		entries = entries[len(entries)-f.max:]
	}
	return entries, scanner.Err()
}

// append adds the entry, and rewrites the file with the kept entries once it has twice as many.
func (f *logFile) append(entry logEntry, kept []logEntry) error {
	if f.lines >= f.max*2 {
		var buf bytes.Buffer
		for _, e := range kept {
			line, err := json.Marshal(e)
			if err != nil {
				return err
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
		if err := store.WriteFile(f.path, buf.Bytes()); err != nil {
			return err
		}
		f.lines = len(kept)
		return nil
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		f.lines++
	}
	return err
}

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
