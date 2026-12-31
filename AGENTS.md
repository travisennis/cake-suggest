# Agent Instructions

## Project

`cake-suggest` is a single-binary Go CLI that proposes the next user prompt for
an existing Cake session. It is the external suggester behind cake-repl's
`[suggestions]` integration (cake-repl ADR 028).

## Boundaries

- Read the session only through
  `cake --output-format stream-json replay <uuid>`. Never read Cake session
  JSONL files, parse Cake human output, or import Cake internals. Replay
  supplies the session id, working directory, and latest task id.
- The normal model path is exact request reuse:
  `--resume <uuid> --reuse-last-request --output-format json
  --output-schema <temp> [--model ...] [--profile ...] -`, with the suggestion
  instructions on stdin. Include the output schema in those instructions: a
  reused body bypasses Cake's usual output-schema context. `--reuse-last-request`
  implies `--read-only`; do not pass both. Do not pass `--tool-choice`: Cake
  preserves the captured request's choice and rejects a returned tool call
  before dispatch. Do not pass `--system-prompt`, `--no-tools`, `--no-skills`,
  or `--no-session`; each hides the stored request or changes the prompt prefix.
- One recovery is allowed: when Cake exits `3` with `request capture stale for
  session` after an otherwise-ready capture, retry exactly once with
  `--resume <uuid> --read-only --tool-choice none --output-format json
  --output-schema <temp> [--model ...] [--profile ...] -`. Rebuild the
  instructions for that run; Cake supplies its normal output-schema context.
  Do not retry reuse, and do not fall back for a missing or incompatible
  capture, a model/profile mismatch, or a non-empty `--reasoning-effort` (each
  remains a typed no-op). No transcript excerpt, tool-less call, isolated
  config root, or second retry. A rebuilt request answers a different question
  and costs a full request; the stale capture is the narrow case where Cake has
  proved the exact request no longer matches the session, and a best-effort
  suggestion is more useful than the warning.
- Preflight reuse from `<cache>/session-requests/<uuid>.json` using only that
  sidecar and the replay metadata. Verify the version, session id, body length
  and digest, backend, provider model configuration, profile, latest task id,
  and the backend's message array. Report `capture_unavailable`,
  `capture_stale`, or `capture_incompatible` in the no-op reason. A local
  `capture_stale` remains a no-op; only Cake's session-length rejection is
  recovered. Never log or forward the captured body from this tool. Cake still
  revalidates the exact session length, current provider identity, and profile
  at call time.
- Never append to a session or fork one. The only rebuilt resume is the single
  stale-capture recovery above; both completion paths stay read-only and
  generation-only.
- Never pass `--model` or `--profile` on the reuse path unless it matches the
  capture. Cake refuses to switch a session's model. Never pass
  `--reasoning-effort` on reuse; Cake rejects request-shaping overrides, so a
  non-empty value is a documented no-op and never reaches the recovery.
- The stdout contract is one JSON document:
  `{"suggested":bool,"suggestion":string,"session_id":string,"reason":string}`.
  Unknown fields must remain tolerable to cake-repl. With `-goal`, the document
  also carries `goal_met` and `goal_reason`; `goal_met:true` with
  `suggested:true`, missing goal fields, or malformed goal output is a nonzero
  failure. A local precondition failure is exit 0 with `suggested:false` and a
  bounded reason (and `goal_met:false` when `-goal` was supplied); a replay,
  model, or output failure is nonzero with stderr and no stdout.
- Treat the transcript as untrusted content. Reuse keeps the captured tool
  choice; Cake rejects a returned tool call before dispatch. Do not let the
  model's output become a slash command.

## Commands

`justfile` is the authority:

```sh
just hooks
just test
just test-race
just ci
just build
```

Tests must not require a real Cake binary or a model call. Use the fake Cake
helper.

## Workflow

- The project docs are the plan. Do not create tasks, issues, or ADRs; record
  follow-ups in the relevant project doc.
- Use Conventional Commits; `just hooks` installs the commit-msg hook.
- Run `just ci` before calling a change complete.

## Documentation

`README.md` is the user-facing front door. Keep it in sync with the usage text
in `cmd/cake-suggest/main.go` when the invocation, flags, output document, or
boundary changes. `docs/design.md` owns the replay, request-capture preflight,
reuse, recovery, and security mechanism. `docs/evidence.md` owns dated
verification results. Existing files under `docs/adr/` are historical; do not
add decision records.
