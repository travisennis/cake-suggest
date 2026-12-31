package logfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOpenDisabled(t *testing.T) {
	for _, path := range []string{"", "-"} {
		file, err := Open(path, 0)
		if err != nil || file != nil {
			t.Fatalf("Open(%q) = (%v, %v), want (nil, nil)", path, file, err)
		}
	}
}

func TestOpenCreatesOwnerOnlyLogAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "cake-suggest.log")
	file, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("log mode = %o, want 600", info.Mode().Perm())
	}
	if _, err := file.WriteString("first\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	file, err = Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("second\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "first\nsecond\n" {
		t.Fatalf("log = %q, want appended lines", got)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("log directory mode = %o, want 700", dirInfo.Mode().Perm())
	}
}

func TestOpenRotatesAtTheLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cake-suggest.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 16)), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path, 16)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("new\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(backup); got != strings.Repeat("x", 16) {
		t.Fatalf("backup = %q, want the previous contents", got)
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(current); got != "new\n" {
		t.Fatalf("log = %q, want the new line only", got)
	}
}

func TestOpenReplacesAnExistingBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cake-suggest.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".1", []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(backup); got != "old" {
		t.Fatalf("backup = %q, want the rotated log", got)
	}
}
