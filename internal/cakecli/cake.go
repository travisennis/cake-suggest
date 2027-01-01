// Package cakecli is the process boundary between cake-suggest and Cake.
//
// It runs only documented Cake commands: the read-only
// `cake --output-format stream-json replay <uuid>` stream and one exact
// request-reuse completion. It never reads or writes Cake session files.
package cakecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// defaultMaxReplayBytes bounds the replay stream this tool will buffer.
	// Metadata only needs the head; a session larger than this is likely
	// corrupt, not merely long.
	defaultMaxReplayBytes = 64 << 20
	// maxCompletionBytes bounds one completion JSON document.
	maxCompletionBytes = 4 << 20
	// maxStderrBytes bounds the retained diagnostic tail.
	maxStderrBytes = 8 << 10
	// maxDiagnosticBytes bounds any subprocess detail placed in an error.
	maxDiagnosticBytes = 2 << 10
	// childWaitDelay bounds how long a command waits for inherited I/O pipes
	// after the process exits or its context is canceled.
	childWaitDelay = time.Second
)

// ResolveBinary returns the Cake executable to use. An explicit path or a
// value from CAKE_BIN wins over PATH.
func ResolveBinary(override string) (string, error) {
	binary := override
	if binary == "" {
		binary = os.Getenv("CAKE_BIN")
	}
	if binary == "" {
		binary = "cake"
	}
	if strings.ContainsRune(binary, filepath.Separator) {
		return filepath.Abs(binary)
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		return "", fmt.Errorf("cannot find the cake executable %q: %w", binary, err)
	}
	return path, nil
}

// ResolveDataDir returns the Cake data root. It matches Cake's own resolution:
// an explicit override, then CAKE_DATA_DIR, then ~/.local/share/cake.
func ResolveDataDir(override string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	if env := os.Getenv("CAKE_DATA_DIR"); env != "" {
		return filepath.Abs(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot locate the home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "cake"), nil
}

// ResolveCacheDir returns the Cake cache root. When a data root is configured
// explicitly or through CAKE_DATA_DIR, Cake uses it for both cache and session
// data. Otherwise the cache defaults to ~/.cache/cake while sessions stay in
// ~/.local/share/cake/sessions.
func ResolveCacheDir(dataDir string, dataDirConfigured bool) (string, error) {
	if dataDirConfigured || os.Getenv("CAKE_DATA_DIR") != "" {
		return dataDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot locate the home directory: %w", err)
	}
	return filepath.Join(home, ".cache", "cake"), nil
}

// ValidSessionID reports whether id is the lowercase UUID Cake uses for
// session identity. It also keeps a caller-supplied value from escaping the
// capture directory path.
func ValidSessionID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !isLowerHex(c) {
				return false
			}
		}
	}
	return true
}

func isLowerHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f'
}

// ReplayOptions describes one read-only session replay.
type ReplayOptions struct {
	Binary    string
	DataDir   string
	SessionID string
	MaxBytes  int64
}

// Replay returns the raw NDJSON replay stream. The command reads the session
// read-only: no lock, no append, and no model call.
func Replay(ctx context.Context, options ReplayOptions) ([]byte, error) {
	maxBytes := options.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxReplayBytes
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, options.Binary,
		"--output-format", "stream-json",
		"replay", options.SessionID,
	)
	cmd.WaitDelay = childWaitDelay
	if options.DataDir != "" {
		cmd.Env = environmentWith("CAKE_DATA_DIR", options.DataDir)
	}

	stdout := &capBuffer{limit: maxBytes, onOverflow: cancel}
	stderr := &tailBuffer{limit: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if stdout.overflow {
		return nil, fmt.Errorf(
			"cake replay output exceeded %d bytes; compact the session or start a new one",
			maxBytes,
		)
	}
	if err != nil {
		return nil, replayError(ctx, err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func replayError(ctx context.Context, err error, stderr string) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("cake replay timed out: %w", ctx.Err())
	case ctx.Err() != nil:
		return fmt.Errorf("cake replay canceled: %w", ctx.Err())
	}
	detail := boundDiagnostic(stderr)
	if detail == "" {
		detail = boundDiagnostic(err.Error())
	}
	return fmt.Errorf("cake replay failed: %s", detail)
}

// Usage is the provider-reported token usage for one Cake invocation. A zero
// value means the response carried no usage, not zero tokens.
type Usage struct {
	InputTokens        uint64             `json:"input_tokens"`
	InputTokensDetails InputTokensDetails `json:"input_tokens_details"`
	OutputTokens       uint64             `json:"output_tokens"`
	TotalTokens        uint64             `json:"total_tokens"`
}

// InputTokensDetails is the provider's prompt-cache breakdown. Providers may
// omit either counter; a missing field decodes as zero.
type InputTokensDetails struct {
	CachedTokens     uint64 `json:"cached_tokens"`
	CacheWriteTokens uint64 `json:"cache_write_tokens"`
}

// Completion is the subset of Cake's --output-format json document this tool
// reads.
type Completion struct {
	Result *string         `json:"result"`
	Error  *string         `json:"error"`
	Usage  json.RawMessage `json:"usage"`
}

// ReuseOptions describes one exact request-reuse completion.
type ReuseOptions struct {
	Binary           string
	DataDir          string
	SessionID        string
	WorkingDirectory string
	Model            string
	Profile          string
	OutputSchema     string
	Instructions     string
}

// ResumeOptions describes one rebuilt, read-only completion used to recover
// a stale request capture.
type ResumeOptions struct {
	Binary           string
	DataDir          string
	SessionID        string
	WorkingDirectory string
	Model            string
	Profile          string
	OutputSchema     string
	Instructions     string
}

// CaptureStaleError reports Cake's rejection of an exact request capture
// because the session file changed after the capture was written. The caller
// may recover from this once; it must not retry the same reuse.
type CaptureStaleError struct {
	Detail string
}

func (e *CaptureStaleError) Error() string { return e.Detail }

// Reuse asks Cake to send the captured next-request body for one suggestion.
//
// --reuse-last-request implies --read-only, so this path does not pass that
// flag. It also does not pass --tool-choice: Cake preserves the captured
// request's choice, and a returned tool call is rejected before dispatch. The
// working directory may be empty when the stored session directory is
// unavailable; reuse bypasses project context, so the child then inherits
// cake-suggest's directory.
func Reuse(ctx context.Context, options ReuseOptions) (string, Usage, error) {
	args := make([]string, 0, 12)
	args = append(args, "--resume", options.SessionID, "--reuse-last-request")
	if options.Model != "" {
		args = append(args, "--model", options.Model)
	}
	if options.Profile != "" {
		args = append(args, "--profile", options.Profile)
	}
	raw, usage, err := runSuggestionCompletion(ctx, suggestionCompletion{
		binary:           options.Binary,
		dataDir:          options.DataDir,
		workingDirectory: options.WorkingDirectory,
		outputSchema:     options.OutputSchema,
		instructions:     options.Instructions,
		label:            "request reuse",
		args:             args,
	})
	if err != nil {
		var failure *completionFailure
		if errors.As(err, &failure) && failure.staleCapture() {
			return "", usage, &CaptureStaleError{Detail: failure.Error()}
		}
		return "", usage, err
	}
	return raw, usage, nil
}

// Resume runs one rebuilt, read-only completion. It is used only after Cake
// rejects an exact reuse as stale, so the session is rebuilt from its current
// state, including any compaction checkpoint. --tool-choice none keeps the
// call generation-only while preserving the normal tool schemas.
func Resume(ctx context.Context, options ResumeOptions) (string, Usage, error) {
	args := make([]string, 0, 14)
	args = append(args, "--resume", options.SessionID, "--read-only", "--tool-choice", "none")
	if options.Model != "" {
		args = append(args, "--model", options.Model)
	}
	if options.Profile != "" {
		args = append(args, "--profile", options.Profile)
	}
	return runSuggestionCompletion(ctx, suggestionCompletion{
		binary:           options.Binary,
		dataDir:          options.DataDir,
		workingDirectory: options.WorkingDirectory,
		outputSchema:     options.OutputSchema,
		instructions:     options.Instructions,
		label:            "suggestion resume",
		args:             args,
	})
}

type suggestionCompletion struct {
	binary           string
	dataDir          string
	workingDirectory string
	outputSchema     string
	instructions     string
	label            string
	args             []string
}

// runSuggestionCompletion adds the shared output contract and runs one Cake
// completion.
func runSuggestionCompletion(
	ctx context.Context,
	options suggestionCompletion,
) (string, Usage, error) {
	tempDir, err := os.MkdirTemp("", "cake-suggest-call-*")
	if err != nil {
		return "", Usage{}, fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	schemaPath, err := writeOutputSchema(tempDir, options.outputSchema)
	if err != nil {
		return "", Usage{}, err
	}

	args := make([]string, 0, len(options.args)+6)
	args = append(args, options.args...)
	args = append(args,
		"--output-format", "json",
		"--output-schema", schemaPath,
		"-",
	)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout := &capBuffer{limit: maxCompletionBytes, onOverflow: cancel}
	stderr := &tailBuffer{limit: maxStderrBytes}

	cmd := exec.CommandContext(runCtx, options.binary, args...)
	cmd.WaitDelay = childWaitDelay
	if options.workingDirectory != "" {
		cmd.Dir = options.workingDirectory
	}
	if options.dataDir != "" {
		cmd.Env = environmentWith("CAKE_DATA_DIR", options.dataDir)
	}
	cmd.Stdin = strings.NewReader(options.instructions)
	return runCompletion(ctx, cmd, options.label, stdout, stderr)
}

func writeOutputSchema(dir, schema string) (string, error) {
	path := filepath.Join(dir, "output-schema.json")
	if err := os.WriteFile(path, []byte(schema), 0o600); err != nil {
		return "", fmt.Errorf("write output schema: %w", err)
	}
	return path, nil
}

// runCompletion executes one Cake completion and decodes its one-document
// JSON result. label names the call in diagnostics.
func runCompletion(
	ctx context.Context,
	cmd *exec.Cmd,
	label string,
	stdout *capBuffer,
	stderr *tailBuffer,
) (string, Usage, error) {
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	err := cmd.Run()
	if stdout.overflow {
		return "", Usage{}, fmt.Errorf("%s exceeded %d bytes", label, maxCompletionBytes)
	}
	if err != nil {
		return "", completionUsage(stdout.Bytes()), completionError(
			ctx, label, err, stderr.String(), stdout.String(),
		)
	}

	var completion Completion
	if err := json.Unmarshal(stdout.Bytes(), &completion); err != nil {
		return "", Usage{}, fmt.Errorf(
			"%s returned invalid completion JSON: %w: %s",
			label, err, boundDiagnostic(stdout.String()),
		)
	}
	usage := completionUsageValue(completion)
	if completion.Error != nil && strings.TrimSpace(*completion.Error) != "" {
		return "", usage, fmt.Errorf("%s failed: %s", label, boundDiagnostic(*completion.Error))
	}
	if completion.Result == nil || strings.TrimSpace(*completion.Result) == "" {
		return "", usage, fmt.Errorf("%s returned an empty result", label)
	}
	return strings.TrimSpace(*completion.Result), usage, nil
}

// completionUsage extracts diagnostic token usage from a Cake completion
// document. A failed --output-format json invocation writes its one JSON
// document with the error and the usage accumulated so far before exiting
// nonzero; an input rejection writes no document. Undecodable output leaves
// the counters zero because usage is diagnostic and never replaces the error.
func completionUsage(raw []byte) Usage {
	var completion Completion
	if err := json.Unmarshal(raw, &completion); err != nil {
		return Usage{}
	}
	return completionUsageValue(completion)
}

func completionUsageValue(completion Completion) Usage {
	var usage Usage
	if len(completion.Usage) > 0 {
		// Usage is diagnostic: an unfamiliar shape must not fail a run.
		_ = json.Unmarshal(completion.Usage, &usage)
	}
	return usage
}

type completionFailure struct {
	message  string
	exitCode int
	stderr   string
	cause    error
}

func (e *completionFailure) Error() string { return e.message }

func (e *completionFailure) Unwrap() error { return e.cause }

// staleCapture reports the exact Cake input-error shape for a capture whose
// session file length changed. Other input errors stay failures.
func (e *completionFailure) staleCapture() bool {
	return e.cause == nil && e.exitCode == 3 &&
		strings.Contains(e.stderr, "request capture stale for session")
}

func completionError(ctx context.Context, label string, err error, stderr, stdout string) error {
	failure := &completionFailure{exitCode: -1, stderr: strings.TrimSpace(stderr)}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		failure.exitCode = exitErr.ExitCode()
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		failure.message = fmt.Sprintf("%s timed out: %v", label, ctx.Err())
		failure.cause = ctx.Err()
		return failure
	case ctx.Err() != nil:
		failure.message = fmt.Sprintf("%s canceled: %v", label, ctx.Err())
		failure.cause = ctx.Err()
		return failure
	}
	detail := boundDiagnostic(stderr)
	if detail == "" {
		detail = boundDiagnostic(stdout)
	}
	if detail == "" {
		detail = boundDiagnostic(err.Error())
	}
	failure.message = fmt.Sprintf("%s failed: %s", label, detail)
	return failure
}

// boundDiagnostic trims subprocess output and caps it at maxDiagnosticBytes
// without splitting a UTF-8 rune, so an error message stays bounded.
func boundDiagnostic(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= maxDiagnosticBytes {
		return text
	}
	cut := maxDiagnosticBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimSpace(text[:cut]) + " ... (truncated)"
}

// capBuffer keeps at most limit bytes and records whether more arrived. It
// keeps the head, because a completion document is parsed from byte zero.
type capBuffer struct {
	limit      int64
	buf        bytes.Buffer
	overflow   bool
	onOverflow func()
}

func (w *capBuffer) markOverflow() {
	if w.overflow {
		return
	}
	w.overflow = true
	if w.onOverflow != nil {
		w.onOverflow()
	}
}

func (w *capBuffer) Write(p []byte) (int, error) {
	room := w.limit - int64(w.buf.Len())
	if room <= 0 {
		w.markOverflow()
		return len(p), nil
	}
	if int64(len(p)) > room {
		_, _ = w.buf.Write(p[:room])
		w.markOverflow()
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	return len(p), nil
}

func (w *capBuffer) Bytes() []byte  { return w.buf.Bytes() }
func (w *capBuffer) String() string { return w.buf.String() }

// tailBuffer retains the last limit bytes of diagnostics in a ring so a
// chatty process never causes quadratic copying.
type tailBuffer struct {
	limit int
	buf   []byte
	start int
	used  int
}

func (w *tailBuffer) Write(p []byte) (int, error) {
	if w.limit <= 0 {
		return len(p), nil
	}
	if len(w.buf) < w.limit {
		w.buf = make([]byte, w.limit)
	}
	if len(p) >= w.limit {
		copy(w.buf, p[len(p)-w.limit:])
		w.start = 0
		w.used = w.limit
		return len(p), nil
	}
	if len(p) == 0 {
		return 0, nil
	}
	free := w.limit - w.used
	if len(p) <= free {
		w.writeAt((w.start+w.used)%w.limit, p)
		w.used += len(p)
		return len(p), nil
	}
	drop := len(p) - free
	w.start = (w.start + drop) % w.limit
	w.writeAt((w.start+len(w.buf)-len(p))%w.limit, p)
	w.used = w.limit
	return len(p), nil
}

func (w *tailBuffer) writeAt(pos int, p []byte) {
	n := copy(w.buf[pos:], p)
	if n < len(p) {
		copy(w.buf, p[n:])
	}
}

func (w *tailBuffer) String() string {
	if w.used == 0 {
		return ""
	}
	if w.start == 0 {
		return string(w.buf[:w.used])
	}
	out := make([]byte, w.used)
	n := copy(out, w.buf[w.start:])
	if n < w.used {
		copy(out[n:], w.buf[:w.used-n])
	}
	return string(out)
}

// environmentWith returns the process environment with the supplied key/value
// pairs replaced, so the child sees the intended values.
func environmentWith(keyValues ...string) []string {
	env := os.Environ()
	if len(keyValues) == 0 {
		return env
	}
	out := make([]string, 0, len(env)+len(keyValues)/2)
	for _, entry := range env {
		if replacedEnvEntry(entry, keyValues) {
			continue
		}
		out = append(out, entry)
	}
	for i := 0; i+1 < len(keyValues); i += 2 {
		out = append(out, keyValues[i]+"="+keyValues[i+1])
	}
	return out
}

func replacedEnvEntry(entry string, keyValues []string) bool {
	for i := 0; i+1 < len(keyValues); i += 2 {
		key := keyValues[i]
		if len(entry) > len(key) && entry[len(key)] == '=' && entry[:len(key)] == key {
			return true
		}
	}
	return false
}
