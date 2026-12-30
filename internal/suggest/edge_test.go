package suggest

import (
	"encoding/json"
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
		{input: "NEXT MESSAGE: do it", want: "do it", ok: true},
		{input: "Suggest\u0130on: Add a test.", want: "Add a test.", ok: true},
		{input: "Suggest\u0130on:", want: "", ok: false},
		{input: "\"Suggestion: x\"", want: "Suggestion: x", ok: true},
		{input: "Suggestion: \"quoted\"", want: "quoted", ok: true},
		{input: "“Add a test.”", want: "Add a test.", ok: true},
		{input: "‘Add a test.’", want: "Add a test.", ok: true},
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

func TestOneLineDropsControlCharacters(t *testing.T) {
	got := oneLine("ok\x1b[31m\x00 red\x7f\u0085", 0)
	if got != "ok[31m red" {
		t.Fatalf("oneLine = %q, want %q", got, "ok[31m red")
	}
	if got := oneLine("a\vb\fc", 0); got != "abc" {
		t.Fatalf("oneLine(vertical tab/form feed) = %q, want %q", got, "abc")
	}
	if reason := noOpReason("bad\x1b[31m\nreason"); reason != "bad[31m reason" {
		t.Fatalf("noOpReason = %q, want %q", reason, "bad[31m reason")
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

func TestCaptureScanNestingDepth(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		suffix string
		nested int
		valid  bool
	}{
		{"capture field", `{"extra":`, `}`, 9999, true},
		{"capture field too deep", `{"extra":`, `}`, 10000, false},
		{"provider field", `{"provider_identity":{"extra":`, `}}`, 9998, true},
		{"provider field too deep", `{"provider_identity":{"extra":`, `}}`, 9999, false},
	}
	for _, test := range tests {
		data := []byte(test.prefix + strings.Repeat("[", test.nested) + "1" +
			strings.Repeat("]", test.nested) + test.suffix)
		if got := json.Valid(data); got != test.valid {
			t.Fatalf("%s: json.Valid = %v, want %v", test.name, got, test.valid)
		}
		if _, _, fast := scanCapture(data); fast != test.valid {
			t.Errorf("%s: scanCapture fast = %v, want %v", test.name, fast, test.valid)
		}
	}
}

func TestValidateBodyJSONNestingDepth(t *testing.T) {
	for _, test := range []struct {
		nested int
		valid  bool
	}{
		{9999, true},
		{10000, false},
	} {
		body := []byte(`{"messages":` + strings.Repeat("[", test.nested) + "1" +
			strings.Repeat("]", test.nested) + `}`)
		if got := json.Valid(body); got != test.valid {
			t.Fatalf("json.Valid for %d nested arrays = %v, want %v", test.nested, got, test.valid)
		}
		reason, ok := validateBodyJSON(body, "chat_completions")
		if test.valid {
			if !ok || reason != "" {
				t.Fatalf("validateBodyJSON(%d) = (%q, %v), want empty reason and true", test.nested, reason, ok)
			}
		} else if ok {
			t.Fatalf("validateBodyJSON accepted excess nesting %d", test.nested)
		}
	}
}
