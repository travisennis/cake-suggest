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
