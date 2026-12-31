// Command cake-suggest proposes the next user prompt for an existing Cake
// session.
//
// It reads the session metadata through Cake's read-only replay stream and
// normally asks Cake to reuse the exact request captured after the completed
// turn. A Cake-side stale-capture rejection is retried once with a read-only
// resume that rebuilds the request; missing or incompatible captures are
// no-ops. It never writes to the session and never reads Cake session files.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/travisennis/cake-suggest/internal/cakecli"
	"github.com/travisennis/cake-suggest/internal/logfile"
	"github.com/travisennis/cake-suggest/internal/suggest"
	"github.com/travisennis/cake-suggest/internal/version"
)

const (
	defaultTimeout     = 50 * time.Second
	defaultReplayBytes = 64 << 20
	maxArgDisplay      = 80
)

func main() {
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "suggest":
		return commandSuggest(args[1:])
	case "help", "-h", "--help":
		usage()
		return 0
	case "version", "-version", "-V", "--version":
		if _, err := fmt.Println(version.Text()); err != nil {
			fmt.Fprintln(os.Stderr, "cake-suggest: write version:", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", displayArg(args[0]))
		usage()
		return 2
	}
}

// displayArg bounds a caller-supplied argument echoed in a usage diagnostic.
func displayArg(arg string) string {
	runes := []rune(arg)
	if len(runes) <= maxArgDisplay {
		return arg
	}
	return string(runes[:maxArgDisplay]) + "..."
}

// resolveLogPath selects the diagnostic log: the -log flag, then
// CAKE_SUGGEST_LOG, then <cache>/cake-suggest.log.
func resolveLogPath(flagValue, dataDir string) string {
	if flagValue != "" {
		return flagValue
	}
	if env := os.Getenv("CAKE_SUGGEST_LOG"); env != "" {
		return env
	}
	dataDirConfigured := dataDir != "" || os.Getenv("CAKE_DATA_DIR") != ""
	resolvedDataDir, err := cakecli.ResolveDataDir(dataDir)
	if err != nil {
		return ""
	}
	cacheDir, err := cakecli.ResolveCacheDir(resolvedDataDir, dataDirConfigured)
	if err != nil {
		return ""
	}
	return filepath.Join(cacheDir, "cake-suggest.log")
}

func usage() {
	fmt.Fprintf(os.Stderr, `cake-suggest - propose the next user prompt for a Cake session

Usage:
  cake-suggest suggest [flags] -- <session-id>
  cake-suggest suggest -h | --help
  cake-suggest version | -version | -V | --version
  cake-suggest help | -h | --help

The session is read through Cake's read-only replay stream. The suggestion
call normally reuses the exact provider request captured after the completed
turn, preserving its system prompt, tools, history, and tool choice. If Cake
rejects that capture because the session file changed, the tool retries once
with a read-only resume that rebuilds the request from the current session.
It never appends to the session and nothing is written to the session.

With -goal, the same read-only model call also reports whether the
user-supplied goal is met. Without -goal the behavior and output are unchanged.

When the capture is missing, incompatible with the requested model or profile,
from an older task, or cannot be reused for another local reason, the run is a
no-op with a reason. The single stale-length recovery is the only fallback.
Replay, recovery, and model-call failures exit nonzero.

Flags:
  -cake-bin <path>             cake executable (default: $CAKE_BIN or cake)
  -data-dir <path>             cake data root (default: $CAKE_DATA_DIR or ~/.local/share/cake)
  -model <name>                model for the suggestion; must match the capture
  -profile <name>              profile for the suggestion; must match the capture
  -reasoning-effort <effort>   accepted for caller compatibility; a non-empty
                               value makes the run a no-op because a reused
                               request cannot be reshaped
  -goal <text>                 goal prompt (4 KiB max); also report goal_met and goal_reason
  -timeout <duration>          whole-request deadline (default %s)
  -max-replay-bytes <n>        replay stream bound (default %d)
  -log <path>                  append content-free diagnostics to this file
                               (default: $CAKE_SUGGEST_LOG or
                               <cache>/cake-suggest.log; - disables)
  -json                        emit one JSON document
  -verbose                     print content-free timings and usage (including cached tokens) on stderr

JSON result:
  {"suggested":true,"suggestion":"...","session_id":"..."}
  {"suggested":false,"reason":"...","session_id":"..."}

With -goal, goal_met and goal_reason are added:
  {"suggested":true,"suggestion":"...","session_id":"...","goal_met":false,"goal_reason":"..."}
  {"suggested":false,"session_id":"...","goal_met":true,"goal_reason":"..."}

goal_met=true with suggested=true, missing goal fields, or malformed output is
an output failure. A local no-op with -goal reports goal_met=false and repeats
the no-op reason in goal_reason.

Exit codes:
  0  a suggestion or a deliberate no-op
  1  replay, model, or output failure
  2  invalid usage

Version output:
  cake-suggest 0.1.1
  revision <commit>
  time <commit-time>

Examples:
  cake-suggest suggest -json -- 01234567-89ab-4cde-8f01-23456789abcd
  cake-suggest suggest -json -goal "Make the tests pass." -- <session-id>
  cake-suggest suggest -json -verbose -model <name> -- <session-id>
`, defaultTimeout, defaultReplayBytes)
}

func commandSuggest(args []string) int {
	fs := flag.NewFlagSet("suggest", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {}
	var (
		cakeBin         string
		dataDir         string
		model           string
		profile         string
		reasoningEffort string
		goal            string
		timeout         time.Duration
		maxReplayBytes  int64
		logPath         string
		jsonOut         bool
		verbose         bool
	)
	fs.StringVar(&cakeBin, "cake-bin", "", "cake executable")
	fs.StringVar(&dataDir, "data-dir", "", "cake data root")
	fs.StringVar(&model, "model", "", "model for the suggestion; must match the capture")
	fs.StringVar(&profile, "profile", "", "profile for the suggestion; must match the capture")
	fs.StringVar(&reasoningEffort, "reasoning-effort", "", "accepted for compatibility; a non-empty value makes the run a no-op")
	fs.StringVar(&goal, "goal", "", "goal prompt; also report goal_met and goal_reason")
	fs.DurationVar(&timeout, "timeout", defaultTimeout, "whole-request deadline")
	fs.Int64Var(&maxReplayBytes, "max-replay-bytes", defaultReplayBytes, "replay stream bound")
	fs.StringVar(&logPath, "log", "", "append content-free diagnostics to this file; - disables")
	fs.BoolVar(&jsonOut, "json", false, "emit one JSON document")
	fs.BoolVar(&verbose, "verbose", false, "print timings and usage on stderr")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage()
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "suggest requires exactly one session id after --")
		return 2
	}
	sessionID := fs.Arg(0)
	if !cakecli.ValidSessionID(sessionID) {
		fmt.Fprintf(os.Stderr, "invalid session id %q: expected a lowercase UUID\n", displayArg(sessionID))
		return 2
	}
	if timeout <= 0 {
		fmt.Fprintln(os.Stderr, "-timeout must be positive")
		return 2
	}
	if maxReplayBytes <= 0 {
		fmt.Fprintln(os.Stderr, "-max-replay-bytes must be positive")
		return 2
	}
	normalizedGoal, err := suggest.NormalizeGoal(goal)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signalCtx, timeout)
	defer cancel()

	logFile, logErr := logfile.Open(resolveLogPath(logPath, dataDir), logfile.MaxBytes)
	if logErr != nil && verbose {
		fmt.Fprintf(os.Stderr, "cake-suggest: cannot open log: %v\n", logErr)
	}
	if logFile != nil {
		defer func() { _ = logFile.Close() }()
	}

	options := suggest.Options{
		CakeBin:         cakeBin,
		DataDir:         dataDir,
		SessionID:       sessionID,
		Model:           model,
		Profile:         profile,
		ReasoningEffort: reasoningEffort,
		MaxReplayBytes:  maxReplayBytes,
		Goal:            normalizedGoal,
	}
	if logFile != nil {
		options.DebugLog = logFile
	}
	result, err := suggest.Run(ctx, options)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cake-suggest:", err)
		return 1
	}

	if verbose {
		fmt.Fprintf(os.Stderr,
			"cake-suggest: mode=%s replay_ms=%d model_ms=%d tokens_in=%d tokens_out=%d cached_tokens=%d cache_write_tokens=%d\n",
			result.Mode,
			result.ReplayElapsed.Milliseconds(),
			result.ModelElapsed.Milliseconds(),
			result.Usage.InputTokens,
			result.Usage.OutputTokens,
			result.Usage.InputTokensDetails.CachedTokens,
			result.Usage.InputTokensDetails.CacheWriteTokens,
		)
		if jsonOut && !result.Suggested && result.Reason != "" {
			fmt.Fprintf(os.Stderr, "cake-suggest: reason: %s\n", result.Reason)
		}
	}

	if jsonOut {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(result.Document); err != nil {
			fmt.Fprintln(os.Stderr, "cake-suggest: write result:", err)
			return 1
		}
		return 0
	}

	if result.Suggested {
		if _, err := fmt.Println(result.Suggestion); err != nil {
			fmt.Fprintln(os.Stderr, "cake-suggest: write result:", err)
			return 1
		}
		return 0
	}
	if result.GoalMet != nil && *result.GoalMet {
		if _, err := fmt.Fprintln(os.Stdout, "goal met:", result.GoalReason); err != nil {
			fmt.Fprintln(os.Stderr, "cake-suggest: write result:", err)
			return 1
		}
		return 0
	}
	if result.GoalMet != nil && result.GoalReason != "" && result.GoalReason != result.Reason {
		fmt.Fprintln(os.Stderr, "cake-suggest: goal not met:", result.GoalReason)
	}
	if result.Reason != "" {
		fmt.Fprintln(os.Stderr, "cake-suggest:", result.Reason)
	}
	return 0
}
