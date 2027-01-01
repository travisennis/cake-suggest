# Evidence

This is the dated verification record for `cake-suggest`. Reproduce the offline
checks with the commands in [README.md](../README.md#development); the tests use
a fake Cake process and require no real Cake binary or model call.

## Verification record

- 2027-01-01 production log observation: the installed `5ff83ae` binary's
  `~/.cache/cake/cake-suggest.log` held 29 `suggestion:` lines: 26 suggestions,
  1 no-op, and 2 failures. The failure for session
  `a3dd71dc-95f3-460c-991d-6fc7de31182b` logged `stage=reuse outcome=error
  class=schema_unsatisfied mode=reuse replay_ms=25 model_ms=3660
  tokens_in=20924 tokens_out=161 cached_tokens=11008 cache_write_tokens=0`
  with error `request reuse failed: Error: Final response did not conform to
  the output schema after 1 attempt(s): the response is not a single valid
  JSON document: expected value at line 1 column 1`. The token counters came
  from Cake's error document, so single-attempt usage is visible; the earlier
  `no_final_message` failure was logged by the pre-fix binary with zero
  counters. At that observation the installed Cake build validated a reused
  final message once with no schema-correction turn (see the follow-up entry
  below), and the sessions involved had produced earlier successful
  suggestions. No cake-suggest code changed.
- 2027-01-01 Cake reuse schema-correction follow-up: Cake `8a94546`
  (`fix(agent): correct one invalid reused output before failing`, pushed to
  `master`) adds one bounded schema-correction follow-up to the reuse path. A
  reused final message that is not a single JSON document or does not satisfy
  the schema now gets the rejected message and Cake's corrective instruction
  appended to the request body and resent; a second failure reports
  `attempts: 2` with accumulated usage from both responses, and Cake's JSON
  error document keeps carrying the combined counters for `cake-suggest`'s
  log. A `Completed` response with no assistant text is still not eligible for
  the semantic continuation, so `no_final_message` remains terminal and
  unretried. This is a `cake-suggest` docs-only update; `just ci` passes.
- 2026-12-31 failed-completion usage verification: `just ci` and
  `just test-race` pass. Fake-Cake tests cover parsing usage from Cake's
  `--output-format json` error document on a nonzero exit, zero usage for an
  input rejection with no document and for undecodable output, and the
  `suggest` log lines for a failed reuse (`stage=reuse`,
  `class=no_final_message`, token counters), a failed stale recovery
  (`stage=resume`, `class=schema_unsatisfied`, token counters), and a rejected
  model document (`class=model_document`, token counters). No real model call
  was made.
- 2026-12-31 diagnostic log and lenient model-document verification:
  `just ci` and `just test-race` pass. New `internal/logfile` tests cover
  owner-only creation and 1 MiB rotation; `suggest` tests cover missing
  `suggested` inferred from `suggestion`/`reason`, string boolean and `null`
  tolerance, empty-document rejection, stale-recovery logging, error classes,
  and bounded errors; CLI tests cover the default
  `<data-dir>/cake-suggest.log`, `-log` override, `-log -` disable,
  replay-failure logging, and that a successful suggestion's text never
  enters the log. A real-session smoke run of the
  working-tree binary on a session with no capture exited 0 with one no-op
  JSON document, `mode=none` on stderr, and a log line carrying
  `outcome=noop class=capture_unavailable`. The real Cake binary loaded the new
  output schema with `cake --output-format json --output-schema <temp>
  --resume <uuid> --reuse-last-request -` and reached `request capture
  unavailable`, confirming the schema compiles before any model call.
- 2026-12-30 goal mode verification: `just ci` (format check, vet, pinned
  lint, tests, vulnerability check, build, and revision check) and
  `go test -race ./...` pass after adding the optional `-goal` prompt and the
  required `goal_met`/`goal_reason` fields. Fake-Cake tests cover reuse and
  stale-recovery schema and instruction propagation, goal-met confirmation,
  stalled and local no-op goal documents, conflict rejection, non-JSON goal
  output, goal size bounds, and unchanged output without `-goal`. No real model
  call was made.
- 2026-12-30 real-session smoke verification: using a build from `6677ea1`,
  `cake-suggest suggest -verbose` on a real session with no capture sidecar
  wrote no stdout and exactly two stderr lines: the timing line and one
  `capture_unavailable` reason. Adding `-json` wrote one JSON document to
  stdout and the timing and reason lines to stderr. For stale-capture
  recovery, a fresh real Cake session created in an isolated temporary
  `CAKE_DATA_DIR` was copied into a second temporary data root, and only the
  copied capture sidecar's `session_file_len` was set to `1`. A direct Cake
  reuse call on that fixture exited 3 with `Error: request capture stale for
  session ...: session file is 14069 bytes but the capture was written at 1
  bytes`. `cake-suggest suggest -json -verbose` exited 0 with `mode=resume`,
  `tokens_in=2650`, `tokens_out=74`, and one JSON document with
  `suggested:false`; the returned reason noted that the seed prompt only
  asked for an "OK" reply. The copied session's SHA-256 was unchanged before
  and after, and no new session or telemetry files appeared in the fixture;
  the recovery commands used only the temporary data roots. An earlier
  attempt on a copied older session reached recovery, but Cake rejected the
  read-only resume because `system_prompt.digest` and
  `tool_catalog_digest` had changed since session creation; the successful
  recovery above used a fresh session created under the same Cake context.
- 2026-12-30 rebuilt-binary smoke rerun: after rebuilding from `4b4f9a3`,
  `cake-suggest suggest -verbose` on the no-capture session again emitted no
  stdout and one `capture_unavailable` reason line. A fresh isolated real
  session copy (13,933 bytes; only the copied capture's `session_file_len`
  set to `1`) again triggered Cake's exit-3 stale-length rejection, and
  `cake-suggest suggest -json -verbose` exited 0 with `mode=resume`,
  `tokens_in=5598`, `tokens_out=81`, `cached_tokens=4864`, and one JSON
  document with `suggested:false` that passed the output-contract check. The
  copied session's SHA-256 was unchanged, and the temporary data roots were
  removed.
- 2026-12-30 follow-up verification: `just ci` and `just test-race` pass
after a Unicode label-stripping fix (U+0130), consistent control-character
handling in reasons, bounded and sanitized replay diagnostics, pre-meta task
session validation, non-JSON and verbose output fixes with stdout write-error
checks, bounded CLI argument echoes, clearer capture decode diagnostics,
schema permission and cleanup tests, process-timeout tests, and a 473,107-exec
differential fuzz run of `FuzzValidateBodyJSONMatchesEncodingJSON` with no
divergence from `encoding/json`. README, usage text, and CI workflow were
synced in the same pass.
- 2026-12-30 hardening and coverage verification: `just ci` and
  `just test-race` pass after bounded diagnostics, prompt child cancellation
  and cleanup, capture file-identity and integrity-ordering checks, replay task
  session validation, reason sanitization and debug logging, schema/quote
  normalization, CLI help, module-version fallback, a push/PR CI workflow, and
  new boundary and capture-preflight tests. Two-second differential fuzz runs
  of `FuzzSkipValueMatchesEncodingJSON` (321,541 execs) and
  `FuzzScanStringMatchesEncodingJSON` (161,593 execs) found no divergence from
  `encoding/json`.
- 2026-12-23 internals rewrite verification: on an Apple M5 with Go 1.27.5,
  benchmarks against `master` (`go test ./internal/... -bench . -benchmem`
  with identical fixtures) reduced the 10-message replay parse from 49.1 µs /
  1.06 MB to 1.04 µs / 80 B (47x), the 47 MiB replay parse from 89.3 ms /
  122 MB / 540,026 allocations to 14.7 ms / 80 B / 4 allocations (6.1x), the
  1 MiB capture preflight from 2.68 ms / 8.59 MB to 0.67 ms / 2.11 MB (4.0x),
  and the 8 KiB stderr tail from 1.37 ms / 18.9 MB to 18.5 µs / 16 KiB (74x).
  `just ci`, `just test-race`, and `GOTOOLCHAIN=go1.26.0 go test ./...` pass.
- 2026-12-23 review fix verification: on the same Apple M5 with Go 1.27.5,
  `BenchmarkScanStringEscaped` (1 MiB of escaped newlines) fell from 2.55 s to
  ~0.8 ms with 0 allocations, and the escape-heavy 1 MiB capture preflight
  benchmark completes in ~6 ms. Nesting-depth boundary tests in `jsonx`,
  `replay`, and `suggest` match `encoding/json` (10,000 containers at top
  level; 9,999 inside a manually parsed object). `just ci`, `just test-race`,
  and `GOTOOLCHAIN=go1.26.0 go test ./...` pass.
- `just ci` and `go test -race ./...` pass. `just ci` covers `gofmt`, `go vet`,
  the pinned linter, tests, the pinned vulnerability check, a build, and the
  revision assertion. The revision assertion covers present and dirty build
  metadata; table tests cover the output shape.
- Against a real Cake build and a mock provider, request reuse preserved the
  captured system prompt, tools, and `tool_choice`, returned the JSON document,
  and left the session file, telemetry sidecar, request capture, and hook log
  unchanged; only Cake's daily diagnostic log grew.
- Phase 4 real-session validation: after replacing a 50 KB project `AGENTS.md`,
  request reuse sent 12,849 input tokens with 12,800 cached, while a read-only
  resume rebuilt the request with 12,226 input tokens and 0 cached. With
  unchanged context, both paths warmed to 1,920 cached tokens and reuse saved
  the 56-token difference in the appended instructions.
- The tool-choice fix was validated 2026-11-23 with a normal `tool_choice: auto`
  seed: the first reuse preserved `auto` and sent 9,671 input tokens with 9,088
  cached; rewriting the same capture to `none` sent 6,521 with 0 cached.
- Capture preflight failures (missing, incompatible, model mismatch, non-empty
  reasoning effort) produce a no-op and do not invoke Cake's model call. Local
  task-id staleness remains a no-op. A Cake-side stale-length rejection is
  retried exactly once with a read-only resume. Tests cover the no-op document,
  the reuse arguments, the read-only recovery arguments, and the one-recovery
  bound.

## Scope

The token counts above are observations from the named run, not guarantees.
Model suggestion quality is not evaluated here. The project proves the
contract, subprocess behavior, and document shape; it does not claim that
suggestions are useful for every session. Live provider caching behavior and
cost remain provider- and request-dependent.
