## Why

Two host-side bugs observed in production.

- `iris:push` with `branch` used the name only as the destination and pushed the worktree's current ref. From a detached worktree that ref was `HEAD`, read in the source repo, so the host's dogfood composite was published.
- A queue join sends an early check-in, and the 30s reply window started from it. A holder promised a check-in at 08:52:49 was released at 08:45:36.

## What Changes

- Push the exact tip of the named (or current) local branch, resolved from the calling worktree; refuse when it cannot be resolved.
- **BREAKING**: `branch` no longer renames the task's work on the remote. Use `iris:push_ref` for that.
- Start the silence countdown only from a check-in sent at or after the holder's due time.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `iris-push`: source of a push.
- `iris-dogfood-lease`: when the reply window starts.

## Impact

`internal/verbs/push.go`, `internal/verbs/dogfood_lease_state.go`, push tool/CLI descriptions. A silent holder with waiters is now released about 11 minutes after its last contact instead of about 1 minute after a join.
