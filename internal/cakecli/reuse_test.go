//go:build !windows

package cakecli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReuseRunsTheCapturedRequest(t *testing.T) {
	temp := t.TempDir()
	argsFile := filepath.Join(temp, "args")
	stdinFile := filepath.Join(temp, "stdin")
	schemaFile := filepath.Join(temp, "schema")
	cwdFile := filepath.Join(temp, "cwd")
	dataDirFile := filepath.Join(temp, "data-dir")
	script := filepath.Join(temp, "fake-cake")
	body := `#!/bin/sh
set -eu
want_schema=0
printf '%s\n' "$@" > "$FAKE_ARGS_FILE"
cat > "$FAKE_STDIN_FILE"
pwd > "$FAKE_CWD_FILE"
printf '%s' "$CAKE_DATA_DIR" > "$FAKE_DATA_DIR_FILE"
for arg in "$@"; do
  if [ "$want_schema" = 1 ]; then
    cat "$arg" > "$FAKE_SCHEMA_FILE"
    want_schema=0
  elif [ "$arg" = "--output-schema" ]; then
    want_schema=1
  fi
done
printf '{"result":"{\\"suggested\\":true,\\"suggestion\\":\\"Add a test.\\"}","usage":{"input_tokens":500,"input_tokens_details":{"cached_tokens":321,"cache_write_tokens":12},"output_tokens":50,"total_tokens":550}}\n'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ARGS_FILE", argsFile)
	t.Setenv("FAKE_STDIN_FILE", stdinFile)
	t.Setenv("FAKE_SCHEMA_FILE", schemaFile)
	t.Setenv("FAKE_CWD_FILE", cwdFile)
	t.Setenv("FAKE_DATA_DIR_FILE", dataDirFile)

	workingDir := t.TempDir()
	result, usage, err := Reuse(context.Background(), ReuseOptions{
		Binary:           script,
		DataDir:          "/tmp/cake-data",
		SessionID:        "01234567-89ab-4cde-8f01-23456789abcd",
		WorkingDirectory: workingDir,
		Model:            "test-config",
		Profile:          "concise",
		OutputSchema:     `{"type":"object"}`,
		Instructions:     "suggestion instructions",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "Add a test.") {
		t.Fatalf("result = %q", result)
	}
	if usage.InputTokensDetails.CachedTokens != 321 || usage.InputTokensDetails.CacheWriteTokens != 12 {
		t.Fatalf("usage = %+v", usage)
	}

	args := readTestFile(t, argsFile)
	for _, want := range []string{
		"--resume\n01234567-89ab-4cde-8f01-23456789abcd",
		"--reuse-last-request",
		"--output-format\njson",
		"--output-schema",
		"--model\ntest-config",
		"--profile\nconcise",
		"\n-",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("args do not contain %q:\n%s", want, args)
		}
	}
	for _, forbidden := range []string{
		"--read-only", "--tool-choice", "--reasoning-effort",
		"--no-session", "--no-tools", "--no-skills", "--system-prompt",
	} {
		if strings.Contains(args, forbidden) {
			t.Errorf("args must not contain %q:\n%s", forbidden, args)
		}
	}
	if got := readTestFile(t, stdinFile); got != "suggestion instructions" {
		t.Fatalf("stdin = %q", got)
	}
	if got := readTestFile(t, schemaFile); got != `{"type":"object"}` {
		t.Fatalf("schema = %q", got)
	}
	if got := strings.TrimSpace(readTestFile(t, cwdFile)); !sameTestPath(t, got, workingDir) {
		t.Fatalf("cwd = %q, want %q", got, workingDir)
	}
	if got := readTestFile(t, dataDirFile); got != "/tmp/cake-data" {
		t.Fatalf("CAKE_DATA_DIR = %q", got)
	}
}

func TestReuseReportsACakeFailure(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\nprintf 'capture stale' >&2\nexit 3\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, usage, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "request reuse failed: capture stale") {
		t.Fatalf("err = %v", err)
	}
	if usage != (Usage{}) {
		t.Fatalf("usage = %+v, want zero without a completion document", usage)
	}
}

func TestReuseReturnsUsageFromAFailedCompletionDocument(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := `#!/bin/sh
cat >/dev/null
printf '%s\n' '{"result":null,"error":"Reused request returned no final assistant message","usage":{"input_tokens":58568,"input_tokens_details":{"cached_tokens":58368,"cache_write_tokens":0},"output_tokens":120,"total_tokens":58688}}'
printf 'Error: Reused request returned no final assistant message\n' >&2
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, usage, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "no final assistant message") {
		t.Fatalf("err = %v", err)
	}
	if usage.InputTokens != 58568 || usage.OutputTokens != 120 ||
		usage.InputTokensDetails.CachedTokens != 58368 {
		t.Fatalf("usage = %+v, want the failed document's usage", usage)
	}
}

func TestReuseIgnoresUndecodableOutputOnFailure(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\nprintf 'not json'\nprintf 'provider down' >&2\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, usage, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "provider down") {
		t.Fatalf("err = %v, want the stderr failure", err)
	}
	if usage != (Usage{}) {
		t.Fatalf("usage = %+v, want zero for undecodable output", usage)
	}
}

func TestReuseClassifiesAStaleCapture(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\nprintf 'Error: request capture stale for session 01234567-89ab-4cde-8f01-23456789abcd: session file is 200 bytes but the capture was written at 100 bytes\\n' >&2\nexit 3\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	var stale *CaptureStaleError
	if !errors.As(err, &stale) {
		t.Fatalf("err = %v, want CaptureStaleError", err)
	}
	if !strings.Contains(err.Error(), "request capture stale") {
		t.Fatalf("err = %v, want the stale diagnostic", err)
	}
}

func TestReuseDoesNotClassifyOtherInputErrors(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\nprintf 'Error: request capture incompatible for session 01234567-89ab-4cde-8f01-23456789abcd: provider identity changed\\n' >&2\nexit 3\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	var stale *CaptureStaleError
	if errors.As(err, &stale) {
		t.Fatalf("err = %v, want a non-stale failure", err)
	}
	if err == nil || !strings.Contains(err.Error(), "request reuse failed") {
		t.Fatalf("err = %v, want the reuse failure", err)
	}
}

func TestResumeRunsAReadOnlyGeneration(t *testing.T) {
	temp := t.TempDir()
	argsFile := filepath.Join(temp, "args")
	stdinFile := filepath.Join(temp, "stdin")
	schemaFile := filepath.Join(temp, "schema")
	cwdFile := filepath.Join(temp, "cwd")
	dataDirFile := filepath.Join(temp, "data-dir")
	script := filepath.Join(temp, "fake-cake")
	body := `#!/bin/sh
set -eu
want_schema=0
printf '%s\n' "$@" > "$FAKE_ARGS_FILE"
cat > "$FAKE_STDIN_FILE"
pwd > "$FAKE_CWD_FILE"
printf '%s' "$CAKE_DATA_DIR" > "$FAKE_DATA_DIR_FILE"
for arg in "$@"; do
  if [ "$want_schema" = 1 ]; then
    cat "$arg" > "$FAKE_SCHEMA_FILE"
    want_schema=0
  elif [ "$arg" = "--output-schema" ]; then
    want_schema=1
  fi
done
printf '%s\n' '{"result":"{\"suggested\":true,\"suggestion\":\"Add a test.\"}","usage":{"input_tokens":500,"output_tokens":50}}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ARGS_FILE", argsFile)
	t.Setenv("FAKE_STDIN_FILE", stdinFile)
	t.Setenv("FAKE_SCHEMA_FILE", schemaFile)
	t.Setenv("FAKE_CWD_FILE", cwdFile)
	t.Setenv("FAKE_DATA_DIR_FILE", dataDirFile)

	workingDir := t.TempDir()
	result, _, err := Resume(context.Background(), ResumeOptions{
		Binary:           script,
		DataDir:          "/tmp/cake-data",
		SessionID:        "01234567-89ab-4cde-8f01-23456789abcd",
		WorkingDirectory: workingDir,
		Model:            "test-config",
		Profile:          "concise",
		OutputSchema:     `{"type":"object"}`,
		Instructions:     "suggestion instructions",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "Add a test.") {
		t.Fatalf("result = %q", result)
	}

	args := readTestFile(t, argsFile)
	for _, want := range []string{
		"--resume\n01234567-89ab-4cde-8f01-23456789abcd",
		"--read-only",
		"--tool-choice\nnone",
		"--output-format\njson",
		"--output-schema",
		"--model\ntest-config",
		"--profile\nconcise",
		"\n-",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("args do not contain %q:\n%s", want, args)
		}
	}
	for _, forbidden := range []string{
		"--reuse-last-request", "--reasoning-effort", "--no-session", "--no-tools",
		"--no-skills", "--system-prompt",
	} {
		if strings.Contains(args, forbidden) {
			t.Errorf("args must not contain %q:\n%s", forbidden, args)
		}
	}
	if got := readTestFile(t, stdinFile); got != "suggestion instructions" {
		t.Fatalf("stdin = %q", got)
	}
	if got := readTestFile(t, schemaFile); got != `{"type":"object"}` {
		t.Fatalf("schema = %q", got)
	}
	if got := strings.TrimSpace(readTestFile(t, cwdFile)); !sameTestPath(t, got, workingDir) {
		t.Fatalf("cwd = %q, want %q", got, workingDir)
	}
	if got := readTestFile(t, dataDirFile); got != "/tmp/cake-data" {
		t.Fatalf("CAKE_DATA_DIR = %q", got)
	}
}

func TestReuseRejectsAnEmptyResult(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\nprintf '{\"result\":\"\"}\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "empty result") {
		t.Fatalf("err = %v", err)
	}
}

func TestReuseBoundsLargeCompletionOutput(t *testing.T) {
	big := strings.Repeat("x", 4*maxDiagnosticBytes)
	tests := []struct {
		name   string
		output string
	}{
		{name: "invalid json", output: big},
		{name: "error field", output: `{"error":"` + big + `"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			temp := t.TempDir()
			outputFile := filepath.Join(temp, "output")
			if err := os.WriteFile(outputFile, []byte(test.output), 0o600); err != nil {
				t.Fatal(err)
			}
			script := filepath.Join(temp, "fake-cake")
			body := "#!/bin/sh\ncat >/dev/null\ncat \"$FAKE_OUTPUT_FILE\"\n"
			if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FAKE_OUTPUT_FILE", outputFile)
			_, _, err := Reuse(context.Background(), ReuseOptions{
				Binary:       script,
				SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
				OutputSchema: `{"type":"object"}`,
				Instructions: "instructions",
			})
			if err == nil {
				t.Fatal("expected an error from malformed completion output")
			}
			if len(err.Error()) > maxDiagnosticBytes+128 {
				t.Fatalf("error length = %d, want bounded: %.120s", len(err.Error()), err)
			}
			if !strings.Contains(err.Error(), "(truncated)") {
				t.Fatalf("error was not marked truncated: %.120s", err)
			}
		})
	}
}

func TestWriteOutputSchemaIsOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	path, err := writeOutputSchema(dir, `{"type":"object"}`)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("schema mode = %o, want 600", got)
	}
	if got := readTestFile(t, path); got != `{"type":"object"}` {
		t.Fatalf("schema content = %q", got)
	}
}

func TestSuggestionCallRemovesItsTempSchema(t *testing.T) {
	temp := t.TempDir()
	pathFile := filepath.Join(temp, "schema-path")
	script := filepath.Join(temp, "fake-cake")
	body := `#!/bin/sh
set -eu
want_schema=0
for arg in "$@"; do
  if [ "$want_schema" = 1 ]; then
    printf '%s' "$arg" > "$FAKE_SCHEMA_PATH_FILE"
    want_schema=0
  elif [ "$arg" = "--output-schema" ]; then
    want_schema=1
  fi
done
cat >/dev/null
if [ -n "${FAKE_FAIL:-}" ]; then
  printf 'boom' >&2
  exit 1
fi
printf '%s\n' '{"result":"{\"suggested\":true,\"suggestion\":\"Add a test.\"}"}'
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_SCHEMA_PATH_FILE", pathFile)

	for _, test := range []struct{ name, fail string }{
		{name: "success", fail: ""},
		{name: "failure", fail: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("FAKE_FAIL", test.fail)
			_ = os.Remove(pathFile)
			_, _, err := Reuse(context.Background(), ReuseOptions{
				Binary:       script,
				SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
				OutputSchema: `{"type":"object"}`,
				Instructions: "instructions",
			})
			if test.fail == "" && err != nil {
				t.Fatal(err)
			}
			if test.fail != "" && err == nil {
				t.Fatal("expected the fake Cake failure")
			}
			schemaPath := strings.TrimSpace(readTestFile(t, pathFile))
			if _, err := os.Stat(schemaPath); !os.IsNotExist(err) {
				t.Fatalf("schema file still exists: %v", err)
			}
			if _, err := os.Stat(filepath.Dir(schemaPath)); !os.IsNotExist(err) {
				t.Fatalf("schema directory still exists: %v", err)
			}
		})
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func sameTestPath(t *testing.T, got, want string) bool {
	t.Helper()
	gotResolved, err := filepath.EvalSymlinks(got)
	if err != nil {
		t.Fatal(err)
	}
	wantResolved, err := filepath.EvalSymlinks(want)
	if err != nil {
		t.Fatal(err)
	}
	return gotResolved == wantResolved
}
