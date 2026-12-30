//go:build !windows

package cakecli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplayRunsTheReadOnlyStream(t *testing.T) {
	temp := t.TempDir()
	argsFile := filepath.Join(temp, "args")
	dataDirFile := filepath.Join(temp, "data-dir")
	script := filepath.Join(temp, "fake-cake")
	body := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"$FAKE_ARGS_FILE\"\n" +
		"printf '%s' \"$CAKE_DATA_DIR\" > \"$FAKE_DATA_DIR_FILE\"\n" +
		"printf '%s\\n' '{\"type\":\"session_meta\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ARGS_FILE", argsFile)
	t.Setenv("FAKE_DATA_DIR_FILE", dataDirFile)

	stream, err := Replay(context.Background(), ReplayOptions{
		Binary:    script,
		DataDir:   "/tmp/cake-data",
		SessionID: "01234567-89ab-4cde-8f01-23456789abcd",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(stream) != "{\"type\":\"session_meta\"}\n" {
		t.Fatalf("stream = %q", stream)
	}
	args := readTestFile(t, argsFile)
	for _, want := range []string{
		"--output-format\nstream-json\n",
		"replay\n01234567-89ab-4cde-8f01-23456789abcd\n",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("args do not contain %q:\n%s", want, args)
		}
	}
	for _, forbidden := range []string{"--resume", "--reuse-last-request", "--read-only"} {
		if strings.Contains(args, forbidden) {
			t.Errorf("replay args must not contain %q:\n%s", forbidden, args)
		}
	}
	if got := readTestFile(t, dataDirFile); got != "/tmp/cake-data" {
		t.Fatalf("CAKE_DATA_DIR = %q", got)
	}
}

func TestReplayReportsFailureAndTimeout(t *testing.T) {
	t.Run("failure detail", func(t *testing.T) {
		script := writeScript(t, "#!/bin/sh\nprintf 'session not found\\n' >&2\nexit 1\n")
		_, err := Replay(context.Background(), ReplayOptions{
			Binary:    script,
			SessionID: "01234567-89ab-4cde-8f01-23456789abcd",
		})
		if err == nil || !strings.Contains(err.Error(), "cake replay failed: session not found") {
			t.Fatalf("Replay error = %v", err)
		}
	})

	t.Run("bounded stderr", func(t *testing.T) {
		temp := t.TempDir()
		big := filepath.Join(temp, "big")
		if err := os.WriteFile(big, []byte(strings.Repeat("e", 4*maxDiagnosticBytes)), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("FAKE_BIG_FILE", big)
		script := writeScript(t, "#!/bin/sh\ncat \"$FAKE_BIG_FILE\" >&2\nexit 1\n")
		_, err := Replay(context.Background(), ReplayOptions{
			Binary:    script,
			SessionID: "01234567-89ab-4cde-8f01-23456789abcd",
		})
		if err == nil || len(err.Error()) > maxDiagnosticBytes+128 ||
			!strings.Contains(err.Error(), "(truncated)") {
			t.Fatalf("Replay error was not bounded: len=%d err=%.120s", len(err.Error()), err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		script := writeScript(t, "#!/bin/sh\nexec sleep 30\n")
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := Replay(ctx, ReplayOptions{
			Binary:    script,
			SessionID: "01234567-89ab-4cde-8f01-23456789abcd",
		})
		if err == nil || !strings.Contains(err.Error(), "cake replay timed out") {
			t.Fatalf("Replay error = %v, want a timeout", err)
		}
	})
}

func writeScript(t *testing.T, body string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-cake")
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestReplayCancelsOversizedOutput(t *testing.T) {
	temp := t.TempDir()
	big := filepath.Join(temp, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(temp, "fake-cake")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$FAKE_BIG_FILE\"\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_BIG_FILE", big)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	start := time.Now()
	_, err := Replay(ctx, ReplayOptions{
		Binary:    script,
		SessionID: "01234567-89ab-4cde-8f01-23456789abcd",
		MaxBytes:  64,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded 64 bytes") {
		t.Fatalf("Replay error = %v, want the output cap error", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Replay took %s to stop after overflow, want it canceled promptly", elapsed)
	}
}

func TestReuseCancelsOversizedCompletion(t *testing.T) {
	temp := t.TempDir()
	big := filepath.Join(temp, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", maxCompletionBytes+1024)), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(temp, "fake-cake")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\ncat \"$FAKE_BIG_FILE\"\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_BIG_FILE", big)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	start := time.Now()
	_, _, err := Reuse(ctx, ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "exceeded 4194304 bytes") {
		t.Fatalf("Reuse error = %v, want the completion cap error", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Reuse took %s to stop after overflow, want it canceled promptly", elapsed)
	}
}

func TestSuggestionCompletionsReportTimeout(t *testing.T) {
	script := writeScript(t, "#!/bin/sh\nexec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err := Reuse(ctx, ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "request reuse timed out") {
		t.Fatalf("Reuse error = %v, want a timeout", err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err = Resume(ctx, ResumeOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil || !strings.Contains(err.Error(), "suggestion resume timed out") {
		t.Fatalf("Resume error = %v, want a timeout", err)
	}
}

func TestCompletionBoundsCleanupAfterInheritedPipe(t *testing.T) {
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := "#!/bin/sh\ncat >/dev/null\nsleep 5 &\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, _, err := Reuse(context.Background(), ReuseOptions{
		Binary:       script,
		SessionID:    "01234567-89ab-4cde-8f01-23456789abcd",
		OutputSchema: `{"type":"object"}`,
		Instructions: "instructions",
	})
	if err == nil {
		t.Fatal("expected a wait-delay error from a child that left its output pipe open")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("completion waited %s for inherited I/O, want about %s", elapsed, childWaitDelay)
	}
}
