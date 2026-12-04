# Evidence

This is the dated verification record for `cake-suggest`. Reproduce the offline
checks with the commands in [README.md](../README.md#development); the tests use
a fake Cake process and require no real Cake binary or model call.

## Verification record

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
