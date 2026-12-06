## Why

A project's dogfood branch (for example Sketch's `dev-aaron`) is a host-local composite of unmerged work and dogfood-only commits. It must never reach GitHub, but no iris push verb refuses it. The guard was written in iris PR #32, which was closed by accident.

## What Changes

- Every iris verb that pushes refuses the configured `dogfood_branch`, naming the branch and saying why: `iris_push`, `iris_push_ref`, `iris_publish` with `push=true`, `iris_ship_feature`, `iris_merge_to_branch`, `iris_tag` and `iris_complete_task`.
- Verbs that accept a free-form commit (`iris_push_ref`, `iris_tag`, `iris_merge_to_branch`) also refuse commits that only the dogfood branch holds or held.
- Deleting a remote ref stays allowed, so a leaked branch can be cleaned up.
- Compose signing is unchanged (PR #32's other half is deliberately not restored).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `iris-push`: adds the dogfood-never-pushed requirement covering all push paths.

## Impact

`internal/verbs`, tool descriptions in `internal/daemon/run.go`, README and the iris skill. Takes effect once iris is rebuilt and restarted.
