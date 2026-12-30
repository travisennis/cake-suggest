package suggest

import (
	"bytes"
	"encoding/json"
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

func TestLoadReuseCaptureDoesNotRetainBody(t *testing.T) {
	cacheDir := t.TempDir()
	capture := map[string]any{
		"version":    captureVersion,
		"session_id": testSessionID,
		"task_id":    testTaskID,
		"profile":    nil,
		"provider_identity": map[string]any{
			"model":        "test-model",
			"model_config": "test-config",
		},
		"backend": "chat_completions",
	}
	setCaptureBody(capture, `{"messages":[{"role":"system","content":"captured"}]}`)
	encoded, err := json.Marshal(capture)
	if err != nil {
		t.Fatal(err)
	}
	// An escaped key forces the slow decoding path.
	encoded = bytes.Replace(encoded, []byte(`"version":`), []byte(`"vers\u0069on":`), 1)
	dir := filepath.Join(cacheDir, "session-requests")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testSessionID+".json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadReuseCapture(cacheDir, testSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Body != "" {
		t.Fatalf("loaded capture retained a %d byte body", len(loaded.Body))
	}
}

func TestLoadReuseCapturePreflightEdges(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(map[string]any)
		wantDetail  string
		wantSuccess bool
	}{
		{
			name:       "wrong session id",
			mutate:     func(capture map[string]any) { capture["session_id"] = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb" },
			wantDetail: "different session",
		},
		{
			name:       "missing task id",
			mutate:     func(capture map[string]any) { capture["task_id"] = "" },
			wantDetail: "no task id",
		},
		{
			name:       "missing provider identity",
			mutate:     func(capture map[string]any) { capture["provider_identity"] = nil },
			wantDetail: "no provider model configuration",
		},
		{
			name:       "unsupported backend",
			mutate:     func(capture map[string]any) { capture["backend"] = "text_completions" },
			wantDetail: "unsupported backend",
		},
		{
			name:       "empty body",
			mutate:     func(capture map[string]any) { setCaptureBody(capture, "") },
			wantDetail: "no request body",
		},
		{
			name: "uppercase digest",
			mutate: func(capture map[string]any) {
				capture["body_sha256"] = strings.ToUpper(capture["body_sha256"].(string))
			},
			wantSuccess: true,
		},
		{
			name: "escaped messages key",
			mutate: func(capture map[string]any) {
				setCaptureBody(capture, `{"\u006dessages":[]}`)
			},
			wantSuccess: true,
		},
		{
			name: "responses escaped input key",
			mutate: func(capture map[string]any) {
				capture["backend"] = "responses"
				setCaptureBody(capture, `{"\u0069nput":[]}`)
			},
			wantSuccess: true,
		},
		{
			name: "duplicate messages last array",
			mutate: func(capture map[string]any) {
				setCaptureBody(capture, `{"messages":null,"messages":[]}`)
			},
			wantSuccess: true,
		},
		{
			name: "duplicate messages last null",
			mutate: func(capture map[string]any) {
				setCaptureBody(capture, `{"messages":[],"messages":null}`)
			},
			wantDetail: "messages is not an array",
		},
		{
			name: "null body",
			mutate: func(capture map[string]any) {
				setCaptureBody(capture, `null`)
			},
			wantDetail: "has no messages array",
		},
		{
			name: "array body",
			mutate: func(capture map[string]any) {
				setCaptureBody(capture, `[]`)
			},
			wantDetail: "not a JSON object",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			writeTestCapture(t, cacheDir, test.mutate)
			_, err := loadReuseCapture(cacheDir, testSessionID)
			if test.wantSuccess {
				if err != nil {
					t.Fatalf("loadReuseCapture error = %v", err)
				}
				return
			}
			requireCaptureFailure(t, err, captureIncompatible, test.wantDetail)
		})
	}
}

func TestLoadReuseCaptureDecodeDiagnostics(t *testing.T) {
	tests := []struct {
		name       string
		content    string
		wantDetail string
	}{
		{name: "array root", content: `[]`, wantDetail: "not a capture object"},
		{name: "scalar root", content: `"x"`, wantDetail: "not a capture object"},
		{name: "wrong field type", content: `{"profile":123}`, wantDetail: `field "profile" has the wrong type`},
		{name: "malformed json", content: `{`, wantDetail: "not valid JSON"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			dir := filepath.Join(cacheDir, "session-requests")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeCaptureJSON(t, filepath.Join(dir, testSessionID+".json"), test.content)
			requireCaptureFailure(t, loadCapture(cacheDir), captureIncompatible, test.wantDetail)
		})
	}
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
