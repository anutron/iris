## Context

Reload and publish share `runBuildBlock` and `dispatchRestart`; set_dogfood and dogfood_deploy deploy through `Reload`. Hooking there covers every deploy path with one implementation. A parallel Argus change (12b) builds against the exact `[deploy]` contract in the proposal.

## Decisions

- **One runner, nil-safe.** `deployRun` (internal/verbs/deploy_hooks.go) is nil when no hook is configured, so call sites stay branch-free and the no-table path is byte-identical.
- **Rollback eligibility.** Rollback runs iff `pre` did not fail and a rollback hook exists. With no `pre` declared this is vacuously true, so a user who only declares `rollback` still gets it on build/restart/post failure. A `pre` failure never rolls back (nothing changed). Rollback runs at most once; its failure is appended loudly to the error and the report status is `rollback_failed`.
- **Failure is sticky.** After rollback the deploy still returns an error (`rolled back` in the message); the report status distinguishes `ok`, `pre_failed`, `failed`, `rolled_back`, `rollback_failed`. Partial results are returned alongside the error so the MCP envelope attaches the report.
- **Self-reload.** The exit_code restart fires only after the response is flushed, so `post` cannot run; it is skipped with a warning. `pre`, build-failure rollback and the report still work.
- **Ordering.** `post` runs immediately after restart, before the existing `[verify]` hook and readiness wait; `[verify]`/readiness failures keep their current semantics (no rollback).
- **Deploy dir.** `<audit dir>/deploys/<id>/` (default `~/.iris/deploys/`), created only when a hook is configured, never deleted by iris. `id` is `<UTC timestamp>-<sha7>-<rand>`.
- **Execution.** Argv, no shell, via the existing `runArgv` (own process group, file-captured output, timeout kills the group). Output tail of 20 lines in the result; hook runs logged via slog and the full report stored in the audit entry.
- **Hook cwd.** The source checkout after the git update (reload: target source repo at the built SHA; publish: source repo at the published SHA).

## Risks

- A rollback hook that restores a backup but does not restart the service leaves the old data with the new binary; the script owns restoring the service. Documented.
