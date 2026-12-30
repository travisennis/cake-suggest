package cakecli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoundDiagnosticTrimsAndCapsText(t *testing.T) {
	if got := boundDiagnostic("  hello \n"); got != "hello" {
		t.Fatalf("boundDiagnostic(short) = %q, want %q", got, "hello")
	}
	long := strings.Repeat("é", maxDiagnosticBytes)
	got := boundDiagnostic(long)
	const marker = " ... (truncated)"
	if !strings.HasSuffix(got, marker) {
		t.Fatalf("boundDiagnostic(long) does not end with the truncation marker")
	}
	if len(got) > maxDiagnosticBytes+len(marker) {
		t.Fatalf("boundDiagnostic(long) length = %d, want at most %d", len(got), maxDiagnosticBytes+len(marker))
	}
	if !utf8.ValidString(got) {
		t.Fatal("boundDiagnostic split a UTF-8 rune")
	}
}

func TestBoundDiagnosticExactBoundaryAndInvalidUTF8(t *testing.T) {
	exact := strings.Repeat("x", maxDiagnosticBytes)
	if got := boundDiagnostic(exact); got != exact {
		t.Fatalf("boundDiagnostic(exact) length = %d, want unchanged", len(got))
	}
	invalid := strings.Repeat("\xff", maxDiagnosticBytes+10)
	got := boundDiagnostic(invalid)
	if !strings.HasSuffix(got, " ... (truncated)") {
		t.Fatalf("boundDiagnostic(invalid) = %q, want the truncation marker", got)
	}
	if len(got) > maxDiagnosticBytes+len(" ... (truncated)") {
		t.Fatalf("boundDiagnostic(invalid) length = %d, want bounded", len(got))
	}
}

func TestCompletionErrorBoundsLargeDiagnostics(t *testing.T) {
	big := strings.Repeat("x", 4*maxDiagnosticBytes)
	err := completionError(context.Background(), "request reuse", errors.New("boom"), big, big)
	failure, ok := err.(*completionFailure)
	if !ok {
		t.Fatalf("completionError returned %T, want *completionFailure", err)
	}
	if len(failure.message) > maxDiagnosticBytes+128 {
		t.Fatalf("failure message length = %d, want bounded", len(failure.message))
	}
	if !strings.Contains(failure.message, "(truncated)") {
		t.Fatalf("failure message was not marked truncated: %q", failure.message[:80])
	}
	if strings.Contains(failure.message, big) {
		t.Fatal("failure message contains the unbounded diagnostic")
	}
}
