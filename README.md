# cake-suggest

An external prompt suggester for [Cake](https://github.com/travisennis/cake)
sessions, used by cake-repl to offer the next prompt as ghost text after a
completed turn. It reads session metadata through Cake's read-only replay
stream and normally reuses the exact provider request captured after that turn.
With `-goal`, the same call also reports whether a user-supplied goal is met.
If Cake rejects the capture because the session changed, it retries once with a
read-only resume. It never writes to a session and never reads Cake session
files.

> **Status:** Active. The suggester side of cake-repl's opt-in after-turn
> suggestion flow.

```sh
brew install travisennis/tap/cake-suggest
# Then enable [suggestions] in cake-repl's trusted config.
```

- Exact reuse preserves the captured system prompt, tools, history, and tool
  choice, so prompt caching has the best chance and the session stays untouched.
- Missing or incompatible captures are deliberate no-ops with a bounded reason.
  There is no transcript excerpt, tool-less fallback, or second retry.
- A Cake-side stale-length rejection is the one recovery: one read-only resume
  that rebuilds the request from the current session.
- A suggestion is untrusted model output. cake-repl bounds it and never
  executes it as a command.
- With `-goal`, the same single model call also returns `goal_met` and a bounded
  `goal_reason`; there is no second prompt or extra model call.

## Install

Homebrew is shown above. Direct install from the latest release, checksum-verified:

```sh
curl -fsSL https://raw.githubusercontent.com/travisennis/homebrew-tap/master/install.sh |
  sh -s -- cake-suggest
go install github.com/travisennis/cake-suggest/cmd/cake-suggest@latest  # Go 1.26+
```

A Cake build must support `replay`, `--reuse-last-request`, a read-only
`--resume`, and `--output-schema`. For a pinned release or the manual
download/checksum/extract procedure, see the
[shared verification guide](https://github.com/travisennis/homebrew-tap/blob/master/docs/verify.md).

## Enable in cake-repl

In trusted cake-repl config (`~/.config/cake-repl/config.toml` or an explicit
`-config`):

```toml
[suggestions]
enabled = true
cake-suggest-bin = "cake-suggest"
```

Suggestions are off by default. The project-local `.cake-repl.toml` may only
disable them; it cannot enable them or choose the binary. `-no-session`
disables them. Leave `model`, `profile`, and `reasoning-effort` unset unless
they match the session: cake-repl passes its effective model and profile, and a
mismatch makes the run a no-op.

## Usage

```sh
# The shape cake-repl uses.
cake-suggest suggest -json -- 01234567-89ab-4cde-8f01-23456789abcd

# Human-readable output; a no-op reason goes to stderr.
cake-suggest suggest -- <session-id>

# Show the suggest command usage.
cake-suggest suggest -h

# Show timings, token usage, and a no-op reason.
cake-suggest suggest -json -verbose -- <session-id>

# Evaluate a goal in the same suggestion call.
cake-suggest suggest -json -goal "Make the tests pass." -- <session-id>

# Point at another Cake build or data root.
cake-suggest suggest -json -cake-bin /path/to/cake \
  -data-dir /path/to/cake-data -- <session-id>

# Write diagnostics to a specific log file (- disables the log).
cake-suggest suggest -json -log /tmp/cake-suggest.log -- <session-id>
```

## Contract

cake-repl invokes exactly:

```sh
cake-suggest suggest -json [-cake-bin <path>] [-model <name>] [-profile <name>]
  [-reasoning-effort <effort>] [-goal <text>] -- <session-id>
```

The session argument follows `--` so it is never parsed as a flag. Every
optional empty value is omitted. The session id is a lowercase UUID. The goal
prompt is trimmed, must be at most 4 KiB, and is treated as omitted when empty.

Exit `0` with one JSON object on stdout:

```json
{"suggested":true,"suggestion":"Add a regression test for the retry path.","session_id":"01234567-89ab-4cde-8f01-23456789abcd"}
```

```json
{"suggested":false,"reason":"capture_unavailable: no request capture for session ...","session_id":"01234567-89ab-4cde-8f01-23456789abcd"}
```

With `-goal`, the same document also carries `goal_met` (boolean) and
`goal_reason` (string):

```json
{"suggested":true,"suggestion":"Run the parser test.","session_id":"01234567-89ab-4cde-8f01-23456789abcd","goal_met":false,"goal_reason":"The parser test has not been rerun."}
```

```json
{"suggested":false,"session_id":"01234567-89ab-4cde-8f01-23456789abcd","goal_met":true,"goal_reason":"The parser test passed after the latest edit."}
```

`goal_met` is required whenever `-goal` is supplied. The model must base it on
concrete session evidence and must not assume an unrun check passed. When
`goal_met` is true, `suggested` must be false. A conflicting document, a missing
goal field, malformed JSON, or an empty `goal_reason` is an output failure.
`goal_met:false` with `suggested:false` is a valid stalled result. A local
capture preflight no-op exits `0` with `suggested:false`, `goal_met:false`, and
the same bounded reason in `goal_reason`. Without `-goal`, behavior and output
are unchanged.

`suggested:false` is a deliberate stop, not a failure. It covers no next step,
a met goal, or the local preflight deciding the capture cannot be reused. The
`reason` field names which. Unknown fields are ignored by cake-repl. A failure
exits nonzero, writes a diagnostic to stderr, and writes nothing to stdout. The
suggestion and `goal_reason` are normalized to one line and at most 300
characters before they are returned.

Without `-json`, the suggestion is printed to stdout; `goal met: <reason>` is
printed to stdout for a met goal; no-op and stalled-goal details go to stderr.
Exit `2` means invalid usage.

The model-facing schema is lenient: a missing or `null` `suggested` field is
inferred from a non-empty `suggestion` (true) or `reason` (false), `suggested`
may be a `"true"`/`"false"` string, `null` optional fields are treated as
absent, and overlong text is truncated rather than rejected. The emitted
document always contains the boolean `suggested` and bounded strings.

### No-op reasons

The run is a no-op without a model call when:

| Reason | Meaning |
| --- | --- |
| `capture_unavailable` | No capture exists for the session. A session older than the capture feature, a failed last turn, or a deleted sidecar all qualify. |
| `capture_stale` | The local capture does not match the session's latest task. This stays local; only Cake's later stale-length rejection is recovered. |
| `capture_incompatible` | The capture version, backend, body length or digest, message array, model configuration, or profile is unusable. |
| model mismatch | `-model` names a different `[[models]]` entry than the capture. |
| profile mismatch | `-profile` differs from the capture, including empty versus non-empty. |
| reasoning effort | `-reasoning-effort` is non-empty; a reused request cannot be reshaped. |

## Diagnostics

Every `suggest` run appends content-free diagnostic lines to
`~/.cache/cake/cake-suggest.log` by default, or to
`<data-root>/cake-suggest.log` when `-data-dir` or `$CAKE_DATA_DIR` selects a
data root. `-log <path>` or `$CAKE_SUGGEST_LOG` redirects it; `-log -`
disables it. The file is owner-only and rotates to `cake-suggest.log.1` at
1 MiB.

Each line starts with a timestamp and carries `key=value` fields: session id,
mode, outcome (`suggestion`, `noop`, `recovery`, or `error`), error or no-op
class, timings, token usage, and a bounded reason or error diagnostic. A
stale-capture reuse logs a `recovery` line before the recovery outcome. A
failed reuse or resume keeps the token counters from Cake's `--output-format
json` completion document: Cake writes that one document with the error and
accumulated usage before exiting nonzero. A failure before the model call (a
replay or input rejection) produces no document, so its counters stay zero.
The log never contains the captured body or a successful suggestion. For
example:

```sh
tail -n 20 ~/.cache/cake/cake-suggest.log
rg 'outcome=error' ~/.cache/cake/cake-suggest.log
```

## Flags

| Flag | Meaning |
| --- | --- |
| `-cake-bin <path>` | Cake executable. Default `$CAKE_BIN`, then `cake` on `PATH`. |
| `-data-dir <path>` | Cake data root. Default `$CAKE_DATA_DIR`, then `~/.local/share/cake`; when set, the capture cache also lives under it. With no configured data root, captures are read from `~/.cache/cake/session-requests`. |
| `-model <name>` | Model entry for the suggestion. Empty uses the capture's model configuration; a different name is a no-op. |
| `-profile <name>` | Profile for the suggestion. Empty requires the capture to have no profile; otherwise it must match. |
| `-reasoning-effort <effort>` | Accepted for caller compatibility. A non-empty value makes the run a no-op. |
| `-goal <text>` | Optional goal prompt, at most 4 KiB. The same model call adds `goal_met` and `goal_reason` to the JSON document. Empty or whitespace-only is treated as omitted. |
| `-timeout <duration>` | Whole-request deadline, including replay and model calls. Default `50s`. cake-repl allows `60s`. |
| `-max-replay-bytes <n>` | Replay stream bound. Default `67108864` (64 MiB). |
| `-log <path>` | Append content-free diagnostics. Default `$CAKE_SUGGEST_LOG`, then `<cache>/cake-suggest.log` (`~/.cache/cake/cake-suggest.log`, or `<data-root>/cake-suggest.log` when a data root is configured). `-` disables it. |
| `-json` | Emit one JSON document. |
| `-verbose` | Print content-free timings, mode, token usage (including cached tokens), and a no-op reason to stderr. |

## Limitations

- Reuse needs a capture from the latest successful persisted task. Sessions
  created before the capture feature, sessions whose last turn failed, and
  sessions whose capture was deleted produce no suggestion. Continue the
  session once to write a capture.
- Settings drift is caught by Cake, not the local preflight. A changed provider
  identity or model entry makes the reuse call fail (exit 1); the local
  preflight cannot see current settings without reading Cake's config.
- A non-empty `-reasoning-effort` disables suggestions. The captured request
  already carries the reasoning settings the main turn used.
- The run sends the captured request, so cost follows the session's context
  size. The timeout bounds latency, not provider spend. Prompt caching is not
  guaranteed; cached-token counters are provider-reported. The call is metered
  after every completed turn and skipped when the capture is unusable.
- Model suggestion quality is not evaluated here. The project proves the
  contract, subprocess behavior, and document shape, not that suggestions are
  useful for every session.
- Goal completion is model-judged from the session transcript and tool
  results; it is not a deterministic verifier. The tool instructs the model to
  require concrete evidence and never assume an unrun check passed, but a
  caller must still treat `goal_met` as model output and enforce its own turn
  and cancellation limits.
- The suggestion is not editable in place. cake-repl accepts it with `Ctrl+S`
  or discards it when the user types; editing one word means accepting it first
  or typing a new prompt.
- `--output-schema` is required. An older Cake build without request reuse
  fails the suggestion call rather than silently using a different path.

## Development

```sh
just hooks          # install the commit-msg hook (Conventional Commits)
just build          # bin/cake-suggest
just install        # go install ./cmd/cake-suggest
just test
just test-race
just lint           # pinned golangci-lint via go run
just vuln           # pinned govulncheck via go run
just ci             # fmt-check, vet, lint, test, vuln, build, revision check
just release-check  # goreleaser check and snapshot build
```

Tests use a fake Cake process for replay and request reuse. They require no real
Cake binary and no model call.

`cake-suggest -version` (also `version`, `-V`, and `--version`) prints the
binary version, embedded VCS revision, and commit time. After `just install`,
this shows which commit produced the installed binary; a dirty worktree is
marked `(modified)`. A `go install ...@version` build without release ldflags
reports the module version. `just ci` asserts that the output contains a
revision line.

## Docs

| Need | Authority |
| --- | --- |
| Replay, capture preflight, reuse, recovery, and security | [docs/design.md](docs/design.md) |
| Dated test evidence and measured results | [docs/evidence.md](docs/evidence.md) |
| Historical decisions and removed paths | [ADR index](docs/adr/index.md) |
| REPL trigger and `Ctrl+S` behavior | [cake-repl prompt suggestions](https://github.com/travisennis/cake-repl/blob/master/README.md#prompt-suggestions-experimental) |
| Manual download, checksum, and installation | [shared verification guide](https://github.com/travisennis/homebrew-tap/blob/master/docs/verify.md) |

## License

MIT. See [LICENSE](LICENSE).
