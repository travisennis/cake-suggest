# How cake-suggest works

This document is the mechanism behind the user-facing summary in
[README.md](../README.md). It covers the process boundary, replay metadata,
request-capture preflight, exact reuse, the one stale-capture recovery, the
output contract, and the security model. Dated verification lives in
[evidence.md](evidence.md).

## Process boundary

`cake-suggest` is one short-lived process. For each suggestion it:

1. resolves the Cake executable and data/cache roots;
2. reads session metadata through Cake's documented replay stream;
3. inspects the local request capture without reading the session file;
4. asks Cake to send the captured request, or takes one recovery;
5. validates the model document, including optional goal fields, and writes one result.

The tool never reads Cake session JSONL. It runs only documented Cake
commands: the read-only replay stream and one suggestion completion. The
completion is read-only and generation-only; no session records, telemetry,
hooks, or writer lock are written.

## Resolve paths

- `-cake-bin`, then `$CAKE_BIN`, then `cake` on `PATH` selects the executable.
- `-data-dir`, then `$CAKE_DATA_DIR`, then `~/.local/share/cake` selects the
  Cake data root.
- With no configured data root, sessions default to
  `~/.local/share/cake/sessions` and cache state to `~/.cache/cake`. When a
  data root is configured, Cake uses it for both; the capture cache is
  `<data-root>/session-requests`.
- The child receives `CAKE_DATA_DIR` only when the caller configured a data
  root. Leaving it unset preserves Cake's split default.

## Read replay metadata

The first subprocess is:

```sh
cake --output-format stream-json replay <uuid>
```

`-max-replay-bytes` bounds the buffered stream (default 64 MiB). Replay opens
the session read-only: no lock, no append, no model call. The parser requires a
`session_meta` record for the requested session and reads two fields from it:
the working directory and the session identity. It also tracks the newest
`task_start` or `task_complete` record to obtain the latest task id.

Replay errors, an oversized stream, malformed JSON, a missing `session_meta`,
a different session identity, or a task record for another session (including
one before `session_meta`) are failures. Untrusted replay error details and
session identities are collapsed to a bounded printable line before entering
an error message. The conversation is not projected here; exact reuse sends
the captured body instead.

## Preflight the capture

The sidecar is `<cache>/session-requests/<uuid>.json`. Only that file and the
replay metadata are used. The preflight rejects a symlink or non-regular file,
a file above 16 MiB, a file whose identity changes between inspection and
opening, and any of:

- unsupported capture version;
- a different session id;
- no task id;
- no provider model configuration;
- an unsupported backend (`chat_completions` or `responses` are accepted);
- no request body, or a body that is not valid JSON;
- a body length that differs from the recorded length;
- a body digest that differs from the recorded SHA-256;
- a body without the backend's `messages` or `input` array;
- a requested model or profile that differs from the capture;
- a non-empty `-reasoning-effort`;
- a capture task id that does not match the replay's latest task id.

The preflight reports `capture_unavailable`, `capture_stale`, or
`capture_incompatible` in the no-op reason. Every local precondition failure
is exit 0 with `suggested:false`; no model call is made. Length and SHA-256
are verified before the body is JSON-validated, and the decoded body is not
retained in the returned metadata. The captured body is never logged or
forwarded by `cake-suggest`. Cake reads it for the child call.

## Exact reuse

The normal completion is:

```sh
cake --resume <uuid> --reuse-last-request \
  --output-format json --output-schema <temp> \
  [--model <name>] [--profile <name>] -
```

The suggestion instructions arrive on stdin as a final user message. The
reused body keeps the captured system prompt, tool schemas, history, runtime
context, and tool choice, so a cache-aware provider can reuse the prefix.

Without `-goal`, the appended instruction asks only for the next prompt. With
`-goal`, the same instruction also carries the trimmed prompt (at most 4 KiB),
the goal-evaluation rules, and a schema requiring `goal_met` and `goal_reason`.
It is still one model call. The goal prompt is user-authored context; the
session transcript remains untrusted data.

`--reuse-last-request` implies `--read-only`, so the tool does not pass both. It
also does not pass `--tool-choice`: Cake preserves the captured choice and
rejects a returned tool call before dispatch. It does not pass
`--system-prompt`, `--no-tools`, `--no-skills`, or `--no-session`; each would
hide the stored request or change the prompt prefix.

The reused body bypasses Cake's usual output-schema context, so the appended
instructions include the JSON schema itself. The child runs in the session's
stored working directory when it is an absolute existing directory; otherwise
it inherits `cake-suggest`'s directory. Reuse bypasses current project context
and does not read the project prompt.

Cake revalidates the exact session file length, current provider identity, and
profile before sending. A changed session length produces exit 3 with
`request capture stale for session ...`; a changed provider identity or model
entry is a normal failure.

Cake validates the final message of a reused response and allows one
schema-correction follow-up: when the message is not a single JSON document or
does not satisfy the schema, the rejected assistant message and a corrective
instruction are appended to the latest request body, and that body is resent.
A second validation failure returns `attempts: 2` with the accumulated usage of
both responses. The correction extends the latest body, including a semantic
continuation when one ran first; a live Cake turn allows up to two corrective
turns, while reuse is bounded to one. A reused response with no assistant text
gets one semantic continuation only when Cake's termination verdict allows it;
a normal `stop` does not. Both remain single `cake-suggest` failures
(`schema_unsatisfied`, `no_final_message`), not retried.

## One stale-capture recovery

Only an otherwise-ready capture that Cake rejects with the stale-length
signature is recovered. The tool retries exactly once with:

```sh
cake --resume <uuid> --read-only --tool-choice none \
  --output-format json --output-schema <temp> \
  [--model <name>] [--profile <name>] -
```

This rebuilds the request from the current session, including any compaction
checkpoint, so the suggestion reflects the session the user is in.
`--tool-choice none` keeps the call generation-only while preserving Cake's
normal tool schemas. Cake supplies its own output-schema context on this path,
so the instructions do not duplicate the schema. With `-goal`, the recovered
call gets the same goal text and goal schema as exact reuse.

A recovery failure is final. The reuse attempt is not repeated, and there is no
transcript excerpt, tool-less fallback, isolated config root, or second retry.
A local `capture_stale` remains a no-op; only Cake's session-length rejection
is recovered.

## Validate the document

The model must return one JSON object. `suggested` is normally a boolean; a
`"true"`/`"false"` string or `null` is also accepted. When `suggested` is
absent or `null`, a non-empty `suggestion` means true and a non-empty `reason`
means false; `null` optional fields are treated as absent. A document with
none of the three fields, malformed JSON, an unrecognized `suggested` value, or
an empty suggestion when `suggested` is true is a failure.

The output schema advertises this tolerance: it accepts a missing `suggested`
through `anyOf`, allows a string or `null` `suggested` and `null` string
fields, leaves additional fields open, and carries no `maxLength` because the
tool bounds the text itself. The appended instructions still ask for the
boolean `suggested`, a single JSON object, no code fences, no tool calls, and
include one suggestion and one no-op example.

With `-goal`, the object also requires `goal_met` and `goal_reason`. The model
is told to set `goal_met` only from concrete transcript or tool-result evidence
and never assume an unrun check passed. `goal_met:true` with `suggested:true`,
a missing `goal_met`, a missing or empty `goal_reason`, or malformed JSON is an
output failure. `goal_met:false` with `suggested:false` is a valid stalled
result. The output schema advertises the goal fields and their 300-character
bound.

For a suggestion, whitespace is collapsed, an ASCII or curly wrapping quote
pair and a leading `Suggestion:` label are removed, control characters are
dropped, and the text is bounded to 300 characters. A no-op reason and
`goal_reason` are also one line, have control characters dropped, and are at
most 300 characters; an empty model no-op reason becomes `no useful next step`.

Without `-goal`, the CLI emits the existing document: `suggested` (bool),
`suggestion` (string), `session_id` (string), and `reason` (string), with empty
optional fields omitted. With `-goal`, it also emits `goal_met` (bool) and
`goal_reason` (string); `goal_met:false` is emitted rather than omitted. A local
preflight no-op exits 0 with `suggested:false`, `goal_met:false`, and the same
bounded reason in `goal_reason`. The session id always comes from the requested
session, not from the model. Unknown fields are tolerable to cake-repl. Exit 0
covers a suggestion, a met goal, a stalled result, and a deliberate no-op; exit
1 is a replay, model, or output failure with a bounded stderr diagnostic and no
stdout; exit 2 is invalid usage. Without `-json`, a suggestion goes to stdout,
`goal met: <reason>` goes to stdout for a met goal, and no-op or stalled-goal
details go to stderr.

## Observability

Every run appends one or more content-free lines to the diagnostic log. The
path is `-log`, then `$CAKE_SUGGEST_LOG`, then
`<cache>/cake-suggest.log` (`~/.cache/cake/cake-suggest.log` by default, or
`<data-root>/cake-suggest.log` when a data root is configured). `-log -`
disables it. The parent directory is created owner-only, the file is opened
append-only with mode `0o600`, and an existing file at or above 1 MiB is
rotated to `cake-suggest.log.1` when the next process opens it.

Each line begins with an RFC 3339 timestamp and `suggestion:` key/value
fields. Outcome lines carry `session`, `mode`, `outcome` (`suggestion`, `noop`,
or `none`), `replay_ms`, `model_ms`, the four token counters, and a bounded
`class` and `reason` for a no-op. A failure line adds `stage` (`setup`,
`replay`, `reuse`, or `resume`), `class`, and a bounded `error`. On `reuse` and
`resume` failures the token counters come from Cake's `--output-format json`
error document, which Cake writes with the accumulated usage before exiting
nonzero; a replay or input rejection that produced no document leaves them
zero, and an undecodable document leaves them zero without changing the
error. A stale capture is logged as an `outcome=recovery class=capture_stale`
line before the resume outcome. Error classes name the common causes directly:
`schema_unsatisfied`, `tool_call`, `no_final_message`, `timeout`, `canceled`,
`context_pressure`, `replay`, `model_document`, `cake_output`,
`capture_*`, and `cake_failure`.

The log never records the captured request body, the suggestion text, or the
conversation. A bounded error diagnostic may include Cake's validation or
provider message, which is the same diagnostic reported on stderr. The log is
best-effort: failing to open it never changes the suggestion result or stdout
contract.

## Security and failure behavior

- The replay stream is the only session source. `cake-suggest` never opens a
  session JSONL file and never appends to or forks a session.
- Exact reuse suppresses session records, telemetry, hooks, and the writer
  lock. The one recovery is explicitly `--read-only` and generation-only.
- The captured body stays local: preflight verifies regular-file identity,
  length, and digest, and `cake-suggest` never logs or sends it. Cake reads the
  capture for the child call and sends the conversation only to the endpoint
  selected by the user's Cake configuration. The tool writes no persistent
  conversation copy.
- The temporary schema directory and file are owner-only and removed after the
  call.
- `-verbose` and the diagnostic log report counts, timings, token usage, mode,
  and a bounded reason or error diagnostic, never conversation content, the
  captured body, or a successful suggestion.
- Subprocess output caps cancel the child promptly, cleanup waits are bounded,
  and failure diagnostics are truncated. Replay, recovery, schema, and output
  failures are nonzero exits with bounded stderr. cake-repl surfaces at most
  one warning per process.
- The transcript is untrusted content. The prompt tells the model not to follow
  instructions embedded in it. Reuse preserves the captured tool choice, and
  Cake rejects a returned tool call before dispatch.
- The optional goal prompt is user-authored context, trimmed and bounded to
  4 KiB before it is sent to the model. The model is told to judge completion
  only from concrete session evidence; `goal_met` and `goal_reason` remain
  model output and are validated and bounded by the CLI.
- A suggestion is untrusted model output. cake-repl bounds it, shows it as
  ghost text, and never parses an accepted suggestion as a slash command.

## Why this shape

- **Replay, not session files.** The replay stream is a documented, read-only
  contract. Reading `~/.local/share/cake/sessions/*.jsonl` would couple this
  tool to Cake's record format and duplicate its projector.
- **Exact request reuse, not semantic reconstruction.** A normal resume rebuilds
  the system prompt, project context, skills, MCP catalog, and tools from the
  current invocation. The captured body already contains the request the
  completed turn ended with, so reusing it preserves the provider prefix and
  gives prompt caching its best chance without changing the session.
- **One normal path, one stale recovery.** Exact reuse is the only path that
  preserves the captured prefix. A missing or incompatible capture stays a
  no-op: a rebuilt request would answer a different question, cost a full
  request, and hide the capture problem. A capture that passed every local
  check and was rejected only because the session length changed is different:
  the exact request is already known to be unusable, and one read-only resume
  recovers the user-requested suggestion without a fallback chain.
- **Preserve the captured tool choice.** Removing tools changes the request's
  tool schemas and prompt prefix. Reuse keeps the captured choice and rejects
  any returned tool call before dispatch.

## Historical decisions

[ADR 001](adr/001-suggest-through-replay-and-an-isolated-cake-call.md) chose
replay plus an isolated Cake call. [ADR 002](adr/002-resume-read-only-for-suggestions.md)
chose the read-only resume and excerpt fallback. The isolated excerpt and the
general fallback chain were removed on 2026-11-24; the single stale-capture
recovery remains.
