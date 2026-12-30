package suggest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadReuseCaptureRejectsNonRegularFiles(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		cacheDir := t.TempDir()
		dir := filepath.Join(cacheDir, "session-requests")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "capture.json")
		writeCaptureJSON(t, target, "{}")
		if err := os.Symlink(target, filepath.Join(dir, testSessionID+".json")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "regular file")
	})

	t.Run("directory", func(t *testing.T) {
		cacheDir := t.TempDir()
		dir := filepath.Join(cacheDir, "session-requests", testSessionID+".json")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "regular file")
	})

	t.Run("oversized", func(t *testing.T) {
		cacheDir := t.TempDir()
		dir := filepath.Join(cacheDir, "session-requests")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, testSessionID+".json")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, int64(maxCaptureBytes)+1); err != nil {
			t.Fatal(err)
		}
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "above the")
	})
}

func TestLoadReuseCaptureReportsMissingFile(t *testing.T) {
	requireCaptureFailure(t, loadCapture(t.TempDir()), captureUnavailable, "no request capture")
}

func TestLoadReuseCaptureVerifiesIntegrityBeforeParsing(t *testing.T) {
	t.Run("length mismatch precedes JSON", func(t *testing.T) {
		cacheDir := t.TempDir()
		writeTestCapture(t, cacheDir, func(capture map[string]any) {
			capture["body"] = "not json"
		})
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "but the record says")
	})

	t.Run("digest mismatch precedes JSON", func(t *testing.T) {
		cacheDir := t.TempDir()
		writeTestCapture(t, cacheDir, func(capture map[string]any) {
			body := "not json"
			capture["body"] = body
			capture["body_len"] = len(body)
			capture["body_sha256"] = "bad"
		})
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "digest does not match")
	})

	t.Run("verified invalid JSON", func(t *testing.T) {
		cacheDir := t.TempDir()
		writeTestCapture(t, cacheDir, func(capture map[string]any) {
			setCaptureBody(capture, "not json")
		})
		requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, "not valid JSON")
	})
}

func loadCapture(cacheDir string) error {
	_, err := loadReuseCapture(cacheDir, testSessionID)
	return err
}

func writeCaptureJSON(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireCaptureFailure(t *testing.T, err error, kind captureFailureKind, detail string) {
	t.Helper()
	var failure *captureFailure
	if !errors.As(err, &failure) {
		t.Fatalf("err = %v, want a captureFailure", err)
	}
	if failure.kind != kind {
		t.Fatalf("kind = %q, want %q (detail %q)", failure.kind, kind, failure.detail)
	}
	if !strings.Contains(failure.detail, detail) {
		t.Fatalf("detail = %q, want it to contain %q", failure.detail, detail)
	}
}
