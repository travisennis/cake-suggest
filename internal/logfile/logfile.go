// Package logfile opens the append-only cake-suggest diagnostic log.
package logfile

import (
	"errors"
	"os"
	"path/filepath"
)

const (
	// MaxBytes is the size at which an existing log rotates to path+".1".
	MaxBytes = 1 << 20
	backup   = ".1"
)

// Open opens path for owner-only appends. An empty path or "-" disables
// logging and returns a nil file and nil error. When the existing log is at
// least maxBytes (MaxBytes when not positive), it is renamed to path+".1"
// before the new file is opened. The parent directory is created owner-only.
func Open(path string, maxBytes int64) (*os.File, error) {
	if path == "" || path == "-" {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = MaxBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err == nil && info.Mode().IsRegular() && info.Size() >= maxBytes {
		_ = os.Remove(path + backup)
		_ = os.Rename(path, path+backup)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
