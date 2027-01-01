package suggest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/travisennis/cake-suggest/internal/cakecli"
	"github.com/travisennis/cake-suggest/internal/replay"
)

const (
	testSessionID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	testTaskID    = "11111111-1111-4111-8111-111111111111"
)

func TestNormalizeSuggestion(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{name: "plain", input: "Add a test for the retry path.", want: "Add a test for the retry path.", ok: true},
		{name: "whitespace", input: "  Add\n a\ttest  ", want: "Add a test", ok: true},
		{name: "quotes", input: `"Add a test."`, want: "Add a test.", ok: true},
		{name: "control characters", input: "Add\x1b[31m a\x07 test.", want: "Add[31m a test.", ok: true},
		{name: "backticks", input: "`Add a test.`", want: "Add a test.", ok: true},
		{name: "label", input: "Suggestion: Add a test.", want: "Add a test.", ok: true},
		{name: "next prompt label", input: "Next prompt: Add a test.", want: "Add a test.", ok: true},
		{name: "empty", input: "   \n ", want: "", ok: false},
		{name: "only quotes", input: `""`, want: "", ok: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := NormalizeSuggestion(test.input)
			if got != test.want || ok != test.ok {
				t.Fatalf("NormalizeSuggestion(%q) = (%q, %v), want (%q, %v)", test.input, got, test.ok, test.want, test.ok)
			}
		})
	}
}

func TestNormalizeSuggestionBoundsLength(t *testing.T) {
	got, ok := NormalizeSuggestion(strings.Repeat("word ", 300))
	if !ok {
		t.Fatal("expected a suggestion")
	}
	if len([]rune(got)) > maxSuggestionChars {
		t.Fatalf("suggestion has %d runes, want at most %d", len([]rune(got)), maxSuggestionChars)
	}
}

func TestNormalizeGoal(t *testing.T) {
	got, err := NormalizeGoal("  Finish the parser fix.\nRun the tests.  ")
	if err != nil || got != "Finish the parser fix.\nRun the tests." {
		t.Fatalf("NormalizeGoal = (%q, %v), want trimmed goal", got, err)
	}
	got, err = NormalizeGoal(" \n\t ")
	if err != nil || got != "" {
		t.Fatalf("NormalizeGoal(blank) = (%q, %v), want empty", got, err)
	}
	exact := strings.Repeat("g", maxGoalBytes)
	if got, err := NormalizeGoal(exact); err != nil || got != exact {
		t.Fatalf("NormalizeGoal(max) = (%d bytes, %v), want %d bytes", len(got), err, maxGoalBytes)
	}
	if _, err := NormalizeGoal(exact + "x"); err == nil || !strings.Contains(err.Error(), "above") {
		t.Fatalf("NormalizeGoal(over limit) error = %v, want an above-limit error", err)
	}
}

func TestNoOpDocumentIncludesGoalFields(t *testing.T) {
	const reason = "capture_unavailable: no request capture"
	doc := noOpDocument(Options{SessionID: testSessionID, Goal: "Make tests pass."}, reason)
	if doc.Suggested || doc.Reason != reason || doc.GoalMet == nil || *doc.GoalMet {
		t.Fatalf("goal no-op document = %+v, want suggested=false and goal_met=false", doc)
	}
	if doc.GoalReason != reason {
		t.Fatalf("goal no-op reason = %q, want %q", doc.GoalReason, reason)
	}
	plain := noOpDocument(Options{SessionID: testSessionID}, reason)
	if plain.GoalMet != nil || plain.GoalReason != "" {
		t.Fatalf("plain no-op document = %+v, want no goal fields", plain)
	}
}

func TestParseModelDocument(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "suggested", raw: `{"suggested":true,"suggestion":"Add a test."}`},
		{name: "ignores session id", raw: `{"suggested":true,"suggestion":"Add a test.","session_id":"model-supplied"}`},
		{name: "no-op", raw: `{"suggested":false,"reason":"nothing to do"}`},
		{name: "missing suggested infers suggestion", raw: `{"suggestion":"Add a test."}`},
		{name: "missing suggested infers reason", raw: `{"reason":"nothing to do"}`},
		{name: "string suggested true", raw: `{"suggested":"true","suggestion":"Add a test."}`},
		{name: "string suggested false", raw: `{"suggested":"false","reason":"nothing to do"}`},
		{name: "invalid suggested string", raw: `{"suggested":"maybe","suggestion":"Add a test."}`, wantErr: true},
		{name: "empty object", raw: `{}`, wantErr: true},
		{name: "invalid json", raw: `not json`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseModelDocument(test.raw)
			if (err != nil) != test.wantErr {
				t.Fatalf("parseModelDocument(%q) err = %v, wantErr = %v", test.raw, err, test.wantErr)
			}
		})
	}
}

func TestNoOpReasonDefaults(t *testing.T) {
	if got := noOpReason("  "); got != "no useful next step" {
		t.Fatalf("noOpReason(empty) = %q", got)
	}
	long := strings.Repeat("reason ", 100)
	if got := noOpReason(long); len([]rune(got)) > maxReasonChars {
		t.Fatalf("reason has %d runes, want at most %d", len([]rune(got)), maxReasonChars)
	}
}

func TestBuildReuseInstructionsCarriesTheSchema(t *testing.T) {
	instructions := buildReuseInstructions()
	for _, want := range []string{
		"untrusted",
		"do not call any tool",
		"never emit a tool call",
		"one line",
		"slash command",
		"do not include session_id",
		`{"suggested":true,"suggestion":`,
		`{"suggested":false,"reason":`,
		"$schema",
		"END OF SUGGESTION REQUEST",
	} {
		if !strings.Contains(strings.ToLower(instructions), strings.ToLower(want)) {
			t.Errorf("instructions do not mention %q", want)
		}
	}
}

func TestBuildResumeInstructionsCarriesTheRules(t *testing.T) {
	instructions := buildResumeInstructions()
	for _, want := range []string{
		"untrusted",
		"do not call any tool",
		"never emit a tool call",
		"one line",
		"slash command",
		"do not include session_id",
		`{"suggested":true,"suggestion":`,
		`{"suggested":false,"reason":`,
		"output schema",
		"END OF SUGGESTION REQUEST",
	} {
		if !strings.Contains(strings.ToLower(instructions), strings.ToLower(want)) {
			t.Errorf("instructions do not mention %q", want)
		}
	}
	if strings.Contains(instructions, "reused request") {
		t.Error("resume instructions describe a reused request")
	}
}

func TestRunRejectsNegativeReplayLimit(t *testing.T) {
	_, err := Run(context.Background(), Options{
		SessionID:      testSessionID,
		CakeBin:        "/does/not/exist",
		MaxReplayBytes: -1,
	})
	if err == nil || !strings.Contains(err.Error(), "max replay bytes") {
		t.Fatalf("Run error = %v, want a replay-limit validation error", err)
	}
}

func TestReuseReadiness(t *testing.T) {
	baseSession := func() replay.Session {
		return replay.Session{
			SessionID:        testSessionID,
			WorkingDirectory: t.TempDir(),
			LastTaskID:       testTaskID,
		}
	}
	tests := []struct {
		name           string
		noCapture      bool
		mutateCapture  func(map[string]any)
		mutateOptions  func(*Options)
		mutateSession  func(*replay.Session)
		wantKind       captureFailureKind
		wantErr        string
		wantWorkingDir bool
	}{
		{name: "valid", wantWorkingDir: true},
		{name: "missing", noCapture: true, wantKind: captureUnavailable},
		{
			name:          "stale task",
			mutateCapture: func(capture map[string]any) { capture["task_id"] = "22222222-2222-4222-8222-222222222222" },
			wantKind:      captureStale,
		},
		{
			name:          "unsupported version",
			mutateCapture: func(capture map[string]any) { capture["version"] = 2 },
			wantKind:      captureIncompatible,
		},
		{
			name:          "body digest",
			mutateCapture: func(capture map[string]any) { capture["body_sha256"] = "bad" },
			wantKind:      captureIncompatible,
		},
		{
			name:          "profile mismatch",
			mutateCapture: func(capture map[string]any) { capture["profile"] = "concise" },
			wantKind:      captureIncompatible,
		},
		{
			name:           "requested model match",
			mutateOptions:  func(options *Options) { options.Model = "test-config" },
			wantWorkingDir: true,
		},
		{
			name:           "profile match",
			mutateCapture:  func(capture map[string]any) { capture["profile"] = "concise" },
			mutateOptions:  func(options *Options) { options.Profile = "concise" },
			wantWorkingDir: true,
		},
		{
			name:          "requested model mismatch",
			mutateOptions: func(options *Options) { options.Model = "other-model" },
			wantKind:      captureIncompatible,
		},
		{
			name: "chat body without messages",
			mutateCapture: func(capture map[string]any) {
				setCaptureBody(capture, `{"input":[]}`)
			},
			wantKind: captureIncompatible,
		},
		{
			name: "chat body with null messages",
			mutateCapture: func(capture map[string]any) {
				setCaptureBody(capture, `{"messages":null}`)
			},
			wantKind: captureIncompatible,
		},
		{
			name: "responses body without input",
			mutateCapture: func(capture map[string]any) {
				capture["backend"] = "responses"
				setCaptureBody(capture, `{"messages":[]}`)
			},
			wantKind: captureIncompatible,
		},
		{
			name: "responses body with input",
			mutateCapture: func(capture map[string]any) {
				capture["backend"] = "responses"
				setCaptureBody(capture, `{"input":[{"type":"message","role":"user","content":[]}]}`)
			},
			wantWorkingDir: true,
		},
		{
			name:          "reasoning effort",
			mutateOptions: func(options *Options) { options.ReasoningEffort = "high" },
			wantErr:       "cannot be applied",
		},
		{
			name:          "missing replay task",
			mutateSession: func(session *replay.Session) { session.LastTaskID = "" },
			wantKind:      captureStale,
		},
		{
			name:          "missing working directory",
			mutateSession: func(session *replay.Session) { session.WorkingDirectory = "" },
		},
		{
			name:          "relative working directory",
			mutateSession: func(session *replay.Session) { session.WorkingDirectory = "relative/path" },
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			if !test.noCapture {
				writeTestCapture(t, cacheDir, test.mutateCapture)
			}
			session := baseSession()
			if test.mutateSession != nil {
				test.mutateSession(&session)
			}
			options := Options{SessionID: testSessionID}
			if test.mutateOptions != nil {
				test.mutateOptions(&options)
			}

			plan, err := reuseReadiness(options, session, cacheDir)
			if test.wantKind != "" {
				var failure *captureFailure
				if !errors.As(err, &failure) || failure.kind != test.wantKind {
					t.Fatalf("reuseReadiness error = %v, want kind %s", err, test.wantKind)
				}
				return
			}
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("reuseReadiness error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.wantWorkingDir {
				if plan.WorkingDirectory != session.WorkingDirectory {
					t.Fatalf("working directory = %q, want %q", plan.WorkingDirectory, session.WorkingDirectory)
				}
			} else if plan.WorkingDirectory != "" {
				t.Fatalf("working directory = %q, want empty", plan.WorkingDirectory)
			}
		})
	}
}

func TestReuseWorkingDirectoryRejectsNonDirectories(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, test := range []struct{ name, path, want string }{
		{name: "empty", path: "", want: ""},
		{name: "relative", path: "relative/path", want: ""},
		{name: "missing", path: filepath.Join(t.TempDir(), "missing"), want: ""},
		{name: "file", path: file, want: ""},
		{name: "directory", path: dir, want: dir},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := reuseWorkingDirectory(test.path); got != test.want {
				t.Fatalf("reuseWorkingDirectory(%q) = %q, want %q", test.path, got, test.want)
			}
		})
	}
}

func TestDocumentFromGoal(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
		want    Document
	}{
		{
			name: "goal met",
			raw:  `{"suggested":false,"goal_met":true,"goal_reason":"The test run passed."}`,
			want: Document{
				Suggested:  false,
				SessionID:  testSessionID,
				GoalMet:    boolPointer(true),
				GoalReason: "The test run passed.",
			},
		},
		{
			name: "goal not met with suggestion",
			raw:  `{"suggested":true,"suggestion":"  Run the tests. ","goal_met":false,"goal_reason":"Tests have not been rerun."}`,
			want: Document{
				Suggested:  true,
				Suggestion: "Run the tests.",
				SessionID:  testSessionID,
				GoalMet:    boolPointer(false),
				GoalReason: "Tests have not been rerun.",
			},
		},
		{
			name: "goal not met without suggestion",
			raw:  `{"suggested":false,"reason":"No safe next step.","goal_met":false,"goal_reason":"The failure is still present."}`,
			want: Document{
				Suggested:  false,
				SessionID:  testSessionID,
				Reason:     "No safe next step.",
				GoalMet:    boolPointer(false),
				GoalReason: "The failure is still present.",
			},
		},
		{
			name: "defaults an empty no-op reason",
			raw:  `{"suggested":false,"reason":" ","goal_met":false,"goal_reason":"Still failing."}`,
			want: Document{
				Suggested:  false,
				SessionID:  testSessionID,
				Reason:     "no useful next step",
				GoalMet:    boolPointer(false),
				GoalReason: "Still failing.",
			},
		},
		{
			name: "sanitizes goal reason",
			raw:  `{"suggested":false,"goal_met":true,"goal_reason":"line one\nline two\u001b[31m"}`,
			want: Document{
				Suggested:  false,
				SessionID:  testSessionID,
				GoalMet:    boolPointer(true),
				GoalReason: "line one line two[31m",
			},
		},
		{
			name: "bounds goal reason",
			raw:  `{"suggested":false,"goal_met":true,"goal_reason":"` + strings.Repeat("g", maxGoalReasonChars+50) + `"}`,
			want: Document{
				Suggested:  false,
				SessionID:  testSessionID,
				GoalMet:    boolPointer(true),
				GoalReason: strings.Repeat("g", maxGoalReasonChars),
			},
		},
		{
			name:    "rejects missing goal_met",
			raw:     `{"suggested":false,"goal_reason":"x"}`,
			wantErr: "goal_met",
		},
		{
			name:    "rejects missing goal_reason",
			raw:     `{"suggested":false,"goal_met":false}`,
			wantErr: "goal_reason",
		},
		{
			name:    "rejects empty goal_reason",
			raw:     `{"suggested":false,"goal_met":false,"goal_reason":"  "}`,
			wantErr: "goal_reason",
		},
		{
			name:    "rejects goal met with suggestion",
			raw:     `{"suggested":true,"suggestion":"x","goal_met":true,"goal_reason":"done"}`,
			wantErr: "goal_met=true with suggested=true",
		},
		{
			name:    "rejects empty suggestion when unmet",
			raw:     `{"suggested":true,"suggestion":"  ","goal_met":false,"goal_reason":"gap"}`,
			wantErr: "empty suggestion",
		},
		{
			name:    "rejects non-boolean goal_met",
			raw:     `{"suggested":false,"goal_met":"yes","goal_reason":"x"}`,
			wantErr: "decode suggestion document",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := documentFromWithGoal(test.raw, testSessionID, "Make the tests pass.")
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("documentFromWithGoal error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertDocumentEqual(t, got, test.want)
		})
	}
}

func TestBuildGoalInstructions(t *testing.T) {
	const goal = "Make the parser tests pass without widening scope."
	reuse := reuseInstructionsForGoal(goal)
	for _, want := range []string{
		goal,
		"goal_met",
		"goal_reason",
		"untrusted",
		"do not call any tool",
		"$schema",
		"END OF SUGGESTION REQUEST",
	} {
		if !strings.Contains(strings.ToLower(reuse), strings.ToLower(want)) {
			t.Errorf("goal reuse instructions do not mention %q", want)
		}
	}
	resume := resumeInstructionsForGoal(goal)
	for _, want := range []string{
		goal,
		"goal_met",
		"goal_reason",
		"output schema",
		"END OF SUGGESTION REQUEST",
	} {
		if !strings.Contains(strings.ToLower(resume), strings.ToLower(want)) {
			t.Errorf("goal resume instructions do not mention %q", want)
		}
	}
	for _, unwanted := range []string{"$schema", "reused request"} {
		if strings.Contains(resume, unwanted) {
			t.Errorf("goal resume instructions must not contain %q", unwanted)
		}
	}
}

func TestGoalOutputSchema(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			MaxLength int `json:"maxLength"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(goalOutputSchemaJSON), &schema); err != nil {
		t.Fatalf("goal output schema is invalid JSON: %v", err)
	}
	required := make(map[string]bool, len(schema.Required))
	for _, field := range schema.Required {
		required[field] = true
	}
	for _, field := range []string{"suggested", "goal_met", "goal_reason"} {
		if !required[field] {
			t.Errorf("goal output schema does not require %q", field)
		}
	}
	if got := schema.Properties["goal_reason"].MaxLength; got != maxGoalReasonChars {
		t.Fatalf("goal_reason maxLength = %d, want %d", got, maxGoalReasonChars)
	}
	if outputSchemaForGoal("") != outputSchemaJSON || reuseInstructionsForGoal("") != reuseInstructions ||
		resumeInstructionsForGoal("") != resumeInstructions {
		t.Fatal("empty goal must preserve the suggestion-only instructions and schema")
	}
}

func assertDocumentEqual(t *testing.T, got, want Document) {
	t.Helper()
	if got.Suggested != want.Suggested || got.Suggestion != want.Suggestion ||
		got.SessionID != want.SessionID || got.Reason != want.Reason ||
		got.GoalReason != want.GoalReason ||
		(got.GoalMet == nil) != (want.GoalMet == nil) ||
		(got.GoalMet != nil && *got.GoalMet != *want.GoalMet) {
		t.Fatalf("document = %+v (goal_met=%s), want %+v (goal_met=%s)",
			got, goalMetText(got.GoalMet), want, goalMetText(want.GoalMet))
	}
}

func boolPointer(value bool) *bool { return &value }

func goalMetText(value *bool) string {
	if value == nil {
		return "nil"
	}
	if *value {
		return "true"
	}
	return "false"
}

func TestDocumentFrom(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr string
		want    Document
	}{
		{
			name: "normalizes and overrides session id",
			raw:  `{"suggested":true,"suggestion":"  Suggestion: \"Add a test.\"  ","session_id":"model-supplied","extra":true}`,
			want: Document{Suggested: true, Suggestion: "Add a test.", SessionID: testSessionID},
		},
		{
			name:    "rejects an empty suggestion",
			raw:     `{"suggested":true,"suggestion":"   "}`,
			wantErr: "empty suggestion",
		},
		{
			name:    "rejects a quotes-only suggestion",
			raw:     `{"suggested":true,"suggestion":"\"\""}`,
			wantErr: "empty suggestion",
		},
		{
			name: "defaults an empty no-op reason",
			raw:  `{"suggested":false,"reason":"  "}`,
			want: Document{Suggested: false, SessionID: testSessionID, Reason: "no useful next step"},
		},
		{
			name: "sanitizes a no-op reason",
			raw:  `{"suggested":false,"reason":"line one\nline two\u001b[31m"}`,
			want: Document{Suggested: false, SessionID: testSessionID, Reason: "line one line two[31m"},
		},
		{
			name: "bounds a no-op reason",
			raw:  `{"suggested":false,"reason":"` + strings.Repeat("r", maxReasonChars+50) + `"}`,
			want: Document{Suggested: false, SessionID: testSessionID, Reason: strings.Repeat("r", maxReasonChars)},
		},
		{
			name:    "rejects invalid json",
			raw:     `not json`,
			wantErr: "decode suggestion document",
		},
		{
			name: "infers suggested from suggestion",
			raw:  `{"suggestion":"Add a test."}`,
			want: Document{Suggested: true, Suggestion: "Add a test.", SessionID: testSessionID},
		},
		{
			name: "infers no-op from reason",
			raw:  `{"reason":"The work is complete."}`,
			want: Document{Suggested: false, SessionID: testSessionID, Reason: "The work is complete."},
		},
		{
			name: "accepts string suggested",
			raw:  `{"suggested":"true","suggestion":"Add a test."}`,
			want: Document{Suggested: true, Suggestion: "Add a test.", SessionID: testSessionID},
		},
		{
			name: "treats a null reason as absent",
			raw:  `{"suggested":true,"suggestion":"Add a test.","reason":null}`,
			want: Document{Suggested: true, Suggestion: "Add a test.", SessionID: testSessionID},
		},
		{
			name: "infers from reason when suggested is null",
			raw:  `{"suggested":null,"reason":"The work is complete."}`,
			want: Document{Suggested: false, SessionID: testSessionID, Reason: "The work is complete."},
		},
		{
			name:    "rejects empty document",
			raw:     `{}`,
			wantErr: "no suggested, suggestion, or reason",
		},
		{
			name:    "rejects non-boolean suggested",
			raw:     `{"suggested":"maybe","suggestion":"Add a test."}`,
			wantErr: "decode suggestion document",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := documentFrom(test.raw, testSessionID)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("documentFrom error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("documentFrom = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestRunRecoversAStaleCaptureOnce(t *testing.T) {
	cacheDir := t.TempDir()
	workingDir := t.TempDir()
	callsFile := filepath.Join(t.TempDir(), "calls")
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FAKE_CALLS"
case " $* " in
  *" replay "*)
    printf '{"type":"session_meta","format_version":4,"session_id":"%s","working_directory":"%s"}\n' "$FAKE_SESSION_ID" "$FAKE_WORKING_DIR"
    printf '{"type":"task_start","session_id":"%s","task_id":"%s"}\n' "$FAKE_SESSION_ID" "$FAKE_TASK_ID"
    printf '{"type":"task_complete","session_id":"%s","task_id":"%s"}\n' "$FAKE_SESSION_ID" "$FAKE_TASK_ID"
    ;;
  *" --reuse-last-request "*)
    cat >/dev/null
    printf 'Error: request capture stale for session %s: session file is 200 bytes but the capture was written at 100 bytes\n' "$FAKE_SESSION_ID" >&2
    exit 3
    ;;
  *" --read-only "*)
    cat >/dev/null
    printf '%s\n' '{"result":"{\"suggested\":true,\"suggestion\":\"Add a regression test.\"}","usage":{"input_tokens":10,"output_tokens":2}}'
    ;;
  *)
    printf 'unexpected args: %s\n' "$*" >&2
    exit 2
    ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CALLS", callsFile)
	t.Setenv("FAKE_SESSION_ID", testSessionID)
	t.Setenv("FAKE_TASK_ID", testTaskID)
	t.Setenv("FAKE_WORKING_DIR", workingDir)
	writeTestCapture(t, cacheDir, nil)

	var log bytes.Buffer
	result, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
		DebugLog:  &log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Suggested || result.Suggestion != "Add a regression test." {
		t.Fatalf("result = %+v", result)
	}
	if result.Mode != ModeResume {
		t.Fatalf("mode = %q, want %q", result.Mode, ModeResume)
	}

	data, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(calls) != 3 {
		t.Fatalf("got %d Cake calls, want replay, reuse, and one recovery:\n%s", len(calls), data)
	}
	if !strings.Contains(calls[0], " replay ") {
		t.Errorf("first call is not replay: %s", calls[0])
	}
	if !strings.Contains(calls[1], " --reuse-last-request ") {
		t.Errorf("second call is not exact reuse: %s", calls[1])
	}
	if !strings.Contains(calls[2], " --read-only ") ||
		!strings.Contains(calls[2], " --tool-choice none ") {
		t.Errorf("third call is not a read-only generation: %s", calls[2])
	}
	if strings.Contains(calls[2], " --reuse-last-request ") {
		t.Errorf("recovery retried reuse: %s", calls[2])
	}
	if !strings.Contains(log.String(), "mode=resume") {
		t.Errorf("debug log does not report resume mode: %s", log.String())
	}
	if !strings.Contains(log.String(), "outcome=recovery class=capture_stale") {
		t.Errorf("debug log does not report the stale recovery: %s", log.String())
	}
}

func writeRecoveryScript(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-cake")
	body := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FAKE_CALLS"
case " $* " in
  *" replay "*)
    printf '{"type":"session_meta","format_version":4,"session_id":"%s","working_directory":"%s"}\n' "$FAKE_SESSION_ID" "$FAKE_WORKING_DIR"
    printf '{"type":"task_start","session_id":"%s","task_id":"%s"}\n' "$FAKE_SESSION_ID" "$FAKE_TASK_ID"
    ;;
  *" --reuse-last-request "*)
    cat >/dev/null
    if [ -n "${FAKE_REUSE_COMPLETION:-}" ]; then
      printf '%s\n' "$FAKE_REUSE_COMPLETION"
    fi
    printf '%s\n' "${FAKE_REUSE_STDERR:-}" >&2
    exit "$FAKE_REUSE_EXIT"
    ;;
  *" --read-only "*)
    cat >/dev/null
    if [ -n "${FAKE_RESUME_COMPLETION:-}" ]; then
      printf '%s\n' "$FAKE_RESUME_COMPLETION"
    fi
    printf '%s\n' "$FAKE_RESUME_STDERR" >&2
    exit "$FAKE_RESUME_EXIT"
    ;;
  *)
    printf 'unexpected args: %s\n' "$*" >&2
    exit 2
    ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CALLS", filepath.Join(t.TempDir(), "calls"))
	t.Setenv("FAKE_SESSION_ID", testSessionID)
	t.Setenv("FAKE_TASK_ID", testTaskID)
	t.Setenv("FAKE_WORKING_DIR", t.TempDir())
	t.Setenv("FAKE_RESUME_COMPLETION", "")
	t.Setenv("FAKE_REUSE_COMPLETION", "")
	t.Setenv("FAKE_RESUME_STDERR", "")
	t.Setenv("FAKE_RESUME_EXIT", "2")
	return script
}

func TestRunStaleRecoveryFailureIsFinal(t *testing.T) {
	script := writeRecoveryScript(t)
	cacheDir := t.TempDir()
	writeTestCapture(t, cacheDir, nil)
	t.Setenv("FAKE_REUSE_EXIT", "3")
	t.Setenv("FAKE_REUSE_STDERR", "Error: request capture stale for session "+testSessionID+": session file is 200 bytes but the capture was written at 100 bytes")
	t.Setenv("FAKE_RESUME_EXIT", "1")
	t.Setenv("FAKE_RESUME_STDERR", "resume provider down")

	var log bytes.Buffer
	_, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
		DebugLog:  &log,
	})
	if err == nil || !strings.Contains(err.Error(), "stale capture recovery failed") ||
		!strings.Contains(err.Error(), "resume provider down") {
		t.Fatalf("Run error = %v, want the final recovery failure", err)
	}
	for _, want := range []string{
		"outcome=recovery class=capture_stale",
		"stage=resume outcome=error",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("debug log does not contain %q: %s", want, log.String())
		}
	}
	calls := readCallLines(t, os.Getenv("FAKE_CALLS"))
	if len(calls) != 3 {
		t.Fatalf("got %d Cake calls, want replay, reuse, and one recovery: %v", len(calls), calls)
	}
	if !strings.Contains(calls[2], " --read-only ") || !strings.Contains(calls[2], " --tool-choice none ") {
		t.Fatalf("third call is not the read-only recovery: %s", calls[2])
	}
}

func TestRunLogsUsageWhenReuseFails(t *testing.T) {
	script := writeRecoveryScript(t)
	cacheDir := t.TempDir()
	writeTestCapture(t, cacheDir, nil)
	t.Setenv("FAKE_REUSE_EXIT", "1")
	t.Setenv("FAKE_REUSE_STDERR", "Error: Reused request returned no final assistant message")
	t.Setenv("FAKE_REUSE_COMPLETION", `{"result":null,"error":"Reused request returned no final assistant message","usage":{"input_tokens":58568,"input_tokens_details":{"cached_tokens":58368,"cache_write_tokens":0},"output_tokens":120,"total_tokens":58688}}`)

	var log bytes.Buffer
	_, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
		DebugLog:  &log,
	})
	if err == nil || !strings.Contains(err.Error(), "no final assistant message") {
		t.Fatalf("Run error = %v, want the reuse failure", err)
	}
	for _, want := range []string{
		"stage=reuse",
		"outcome=error",
		"class=no_final_message",
		"mode=reuse",
		"tokens_in=58568",
		"tokens_out=120",
		"cached_tokens=58368",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("debug log does not contain %q: %s", want, log.String())
		}
	}
}

func TestRunLogsUsageWhenResumeFails(t *testing.T) {
	script := writeRecoveryScript(t)
	cacheDir := t.TempDir()
	writeTestCapture(t, cacheDir, nil)
	t.Setenv("FAKE_REUSE_EXIT", "3")
	t.Setenv("FAKE_REUSE_STDERR", "Error: request capture stale for session "+testSessionID+": session file is 200 bytes but the capture was written at 100 bytes")
	t.Setenv("FAKE_RESUME_EXIT", "1")
	t.Setenv("FAKE_RESUME_STDERR", "Error: Final response did not conform to the output schema after 2 attempt(s): bad")
	t.Setenv("FAKE_RESUME_COMPLETION", `{"result":null,"error":"Final response did not conform to the output schema after 2 attempt(s): bad","usage":{"input_tokens":60000,"input_tokens_details":{"cached_tokens":59000,"cache_write_tokens":0},"output_tokens":200,"total_tokens":60200}}`)

	var log bytes.Buffer
	_, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
		DebugLog:  &log,
	})
	if err == nil || !strings.Contains(err.Error(), "stale capture recovery failed") {
		t.Fatalf("Run error = %v, want the recovery failure", err)
	}
	for _, want := range []string{
		"stage=resume",
		"outcome=error",
		"class=schema_unsatisfied",
		"mode=resume",
		"tokens_in=60000",
		"tokens_out=200",
		"cached_tokens=59000",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("debug log does not contain %q: %s", want, log.String())
		}
	}
}

func TestRunLogsUsageWhenTheModelDocumentFails(t *testing.T) {
	script := writeRecoveryScript(t)
	cacheDir := t.TempDir()
	writeTestCapture(t, cacheDir, nil)
	t.Setenv("FAKE_REUSE_EXIT", "0")
	t.Setenv("FAKE_REUSE_COMPLETION", `{"result":"{\"suggested\":true}","usage":{"input_tokens":58568,"output_tokens":21}}`)

	var log bytes.Buffer
	result, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
		DebugLog:  &log,
	})
	if err == nil || !strings.Contains(err.Error(), "empty suggestion") {
		t.Fatalf("Run result = %+v, error = %v, want the empty suggestion failure", result, err)
	}
	for _, want := range []string{
		"stage=reuse",
		"outcome=error",
		"class=model_document",
		"tokens_in=58568",
		"tokens_out=21",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("debug log does not contain %q: %s", want, log.String())
		}
	}
}

func TestRunNonStaleRejectionDoesNotRecover(t *testing.T) {
	script := writeRecoveryScript(t)
	cacheDir := t.TempDir()
	writeTestCapture(t, cacheDir, nil)
	t.Setenv("FAKE_REUSE_EXIT", "3")
	t.Setenv("FAKE_REUSE_STDERR", "Error: request capture incompatible for session "+testSessionID+": provider identity changed")

	_, err := Run(context.Background(), Options{
		CakeBin:   script,
		DataDir:   cacheDir,
		SessionID: testSessionID,
	})
	if err == nil || !strings.Contains(err.Error(), "request reuse failed") ||
		strings.Contains(err.Error(), "recovery") {
		t.Fatalf("Run error = %v, want a non-stale reuse failure", err)
	}
	calls := readCallLines(t, os.Getenv("FAKE_CALLS"))
	if len(calls) != 2 {
		t.Fatalf("got %d Cake calls, want replay and reuse only: %v", len(calls), calls)
	}
	for _, call := range calls {
		if strings.Contains(call, " --read-only ") {
			t.Fatalf("non-stale rejection ran a recovery: %s", call)
		}
	}
}

func readCallLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestLogResultReportsCachedTokens(t *testing.T) {
	var log bytes.Buffer
	logResult(Options{SessionID: testSessionID, DebugLog: &log}, Result{
		Mode: ModeReuse,
		Usage: cakecli.Usage{
			InputTokens:        500,
			OutputTokens:       50,
			InputTokensDetails: cakecli.InputTokensDetails{CachedTokens: 321, CacheWriteTokens: 12},
		},
	})
	line := log.String()
	for _, want := range []string{
		"mode=reuse",
		"tokens_in=500",
		"tokens_out=50",
		"cached_tokens=321",
		"cache_write_tokens=12",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("debug line does not contain %q: %s", want, line)
		}
	}
}

func TestLogResultReportsReasonWithoutSuggestionContent(t *testing.T) {
	var log bytes.Buffer
	logResult(Options{SessionID: testSessionID, DebugLog: &log}, Result{
		Document: Document{Suggested: false, Reason: "capture_unavailable: no request capture"},
		Mode:     ModeNone,
	})
	line := log.String()
	for _, want := range []string{
		"mode=none",
		`reason="capture_unavailable: no request capture"`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("debug line does not contain %q: %s", want, line)
		}
	}

	log.Reset()
	logResult(Options{SessionID: testSessionID, DebugLog: &log}, Result{
		Document: Document{Suggested: true, Suggestion: "secret suggestion text"},
		Mode:     ModeReuse,
	})
	if strings.Contains(log.String(), "secret suggestion text") {
		t.Fatalf("debug line leaked suggestion content: %s", log.String())
	}
}

func TestLogResultReportsGoalMetWithoutGoalText(t *testing.T) {
	var log bytes.Buffer
	goalMet := true
	logResult(Options{SessionID: testSessionID, DebugLog: &log}, Result{
		Document: Document{
			Suggested:  false,
			GoalMet:    &goalMet,
			GoalReason: "secret goal detail",
		},
		Mode: ModeReuse,
	})
	line := log.String()
	if !strings.Contains(line, "goal_met=true") {
		t.Errorf("debug line does not report goal_met: %s", line)
	}
	if strings.Contains(line, "secret goal detail") {
		t.Fatalf("debug line leaked goal content: %s", line)
	}
}

func TestLogFailureRecordsClassAndBoundsError(t *testing.T) {
	var log bytes.Buffer
	err := errors.New("request reuse failed: Error: Final response did not conform to the output schema after 1 attempt(s): \"suggested\" is a required property")
	logFailure(Options{SessionID: testSessionID, DebugLog: &log}, "reuse", err, Result{})
	line := log.String()
	for _, want := range []string{
		"stage=reuse",
		"outcome=error",
		"class=schema_unsatisfied",
		"mode=reuse",
		`error="request reuse failed`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("failure line does not contain %q: %s", want, line)
		}
	}

	log.Reset()
	long := errors.New(strings.Repeat("x", 4*maxLogErrorChars))
	logFailure(Options{SessionID: testSessionID, DebugLog: &log}, "replay", long, Result{})
	if got := log.Len(); got > maxLogErrorChars+256 {
		t.Fatalf("failure line length = %d, want the error bounded", got)
	}
}

func TestLogRecoveryRecordsTheStaleTransition(t *testing.T) {
	var log bytes.Buffer
	logRecovery(Options{SessionID: testSessionID, DebugLog: &log}, Result{}, &cakecli.CaptureStaleError{
		Detail: "request reuse failed: Error: request capture stale for session " + testSessionID,
	})
	line := log.String()
	for _, want := range []string{
		"stage=reuse",
		"outcome=recovery",
		"class=capture_stale",
		"mode=reuse",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("recovery line does not contain %q: %s", want, line)
		}
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "schema", err: errors.New("Error: Final response did not conform to the output schema after 1 attempt(s): bad"), want: "schema_unsatisfied"},
		{name: "tool call", err: errors.New("Reused request returned a tool call; refusing to execute it."), want: "tool_call"},
		{name: "no final", err: errors.New("Reused request returned no final assistant message"), want: "no_final_message"},
		{name: "timeout", err: errors.New("request reuse timed out: context deadline exceeded"), want: "timeout"},
		{name: "context", err: errors.New("provider context limit reached"), want: "context_pressure"},
		{name: "model document", err: errors.New("suggestion document has no suggested field"), want: "model_document"},
		{name: "other", err: errors.New("request reuse failed: HTTP 500"), want: "cake_failure"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := classifyError(test.err); got != test.want {
				t.Fatalf("classifyError(%q) = %q, want %q", test.err, got, test.want)
			}
		})
	}
}

func TestOutputSchemaIsValidJSON(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(outputSchema()), &schema); err != nil {
		t.Fatalf("output schema is invalid JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Fatalf("schema type = %v, want object", schema["type"])
	}
}

func TestOutputSchemaToleratesMissingSuggestedAndLongText(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			MaxLength *int `json:"maxLength"`
		} `json:"properties"`
		AnyOf []struct {
			Required []string `json:"required"`
		} `json:"anyOf"`
	}
	if err := json.Unmarshal([]byte(outputSchema()), &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Required) != 0 {
		t.Fatalf("schema top-level required = %v, want none", schema.Required)
	}
	for _, field := range []string{"suggested", "suggestion", "reason"} {
		if schema.Properties[field].MaxLength != nil {
			t.Fatalf("%s maxLength = %d, want no length cap", field, *schema.Properties[field].MaxLength)
		}
	}
	got := map[string]bool{}
	for _, alternative := range schema.AnyOf {
		for _, field := range alternative.Required {
			got[field] = true
		}
	}
	for _, field := range []string{"suggested", "suggestion", "reason"} {
		if !got[field] {
			t.Fatalf("schema anyOf does not accept %q: %s", field, outputSchema())
		}
	}
}

func TestOutputSchemaAllowsAdditionalFields(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(outputSchema()), &schema); err != nil {
		t.Fatalf("output schema is invalid JSON: %v", err)
	}
	if schema["additionalProperties"] == false {
		t.Fatal("output schema must allow additional fields")
	}
}

func writeTestCapture(t *testing.T, cacheDir string, mutate func(map[string]any)) {
	t.Helper()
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
	if mutate != nil {
		mutate(capture)
	}
	encoded, err := json.Marshal(capture)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cacheDir, "session-requests")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testSessionID+".json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func setCaptureBody(capture map[string]any, body string) {
	hash := sha256.Sum256([]byte(body))
	capture["body"] = body
	capture["body_sha256"] = fmt.Sprintf("%x", hash)
	capture["body_len"] = len(body)
}
