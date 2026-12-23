package suggest

import (
	"errors"
	"strings"
	"testing"

	"github.com/travisennis/cake-suggest/internal/replay"
)

func TestNormalizeSuggestionUnicodeAndControls(t *testing.T) {
	tests := []struct {
		input string
		want  string
		ok    bool
	}{
		{input: "a\u00a0b", want: "a b", ok: true},
		{input: "a\u2003\u2003b", want: "a b", ok: true},
		{input: "a\vb", want: "ab", ok: true},
		{input: "a\x1b\x7fb", want: "ab", ok: true},
		{input: "NEXT PROMPT:  do it ", want: "do it", ok: true},
		{input: "\"Suggestion: x\"", want: "Suggestion: x", ok: true},
		{input: "Suggestion: \"quoted\"", want: "quoted", ok: true},
		{input: strings.Repeat("é ", 301), want: strings.TrimSpace(strings.Repeat("é ", maxSuggestionChars/2)), ok: true},
		{input: "a\u0085b", want: "ab", ok: true},
	}
	for _, test := range tests {
		got, ok := NormalizeSuggestion(test.input)
		if got != test.want || ok != test.ok {
			t.Errorf("NormalizeSuggestion(%q) = (%q, %v), want (%q, %v)",
				test.input, got, ok, test.want, test.ok)
		}
	}
}

func TestOneLineCollapsesTabsAndNewlines(t *testing.T) {
	if got := oneLine("a\t\n b\u00a0c", 0); got != "a b c" {
		t.Fatalf("oneLine = %q, want %q", got, "a b c")
	}
}

func TestReuseReadinessAcceptsAnEmptyCaptureProfile(t *testing.T) {
	cacheDir := t.TempDir()
	empty := ""
	writeTestCapture(t, cacheDir, func(capture map[string]any) {
		capture["profile"] = &empty
	})
	session := replay.Session{SessionID: testSessionID, LastTaskID: testTaskID}
	if _, err := reuseReadiness(Options{SessionID: testSessionID}, session, cacheDir); err != nil {
		t.Fatalf("empty profile should match an empty request: %v", err)
	}
	_, err := reuseReadiness(Options{SessionID: testSessionID, Profile: "x"}, session, cacheDir)
	var failure *captureFailure
	if !errors.As(err, &failure) || failure.kind != captureIncompatible {
		t.Fatalf("err = %v, want capture_incompatible", err)
	}
}
