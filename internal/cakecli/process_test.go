//go:build !windows

package cakecli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
