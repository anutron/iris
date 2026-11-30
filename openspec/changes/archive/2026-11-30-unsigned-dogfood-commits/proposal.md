## Why

`iris_dogfood_deploy(compose=true)` creates a merge commit on the host. The host's global git config requires SSH commit signing through 1Password, so a locked 1Password fails the merge (`1Password: failed to fill whole buffer` / `fatal: failed to write commit object`). This blocked dogfood deploys twice. These composite commits are throwaway, dogfood-only, and never reach the default branch, so signing them protects nothing.

## What Changes

- The commits iris itself writes for the dogfood branch (compose merge, post-ship recompose cherry-picks) disable signing for that single git invocation. No git config file is changed.
- Every other commit-creating verb keeps honoring the host's signing configuration.
- iris refuses to push the configured dogfood branch to any remote, so unsigned composite commits stay off GitHub.

## Capabilities

### Modified Capabilities

- `iris-dogfood-deploy`: unsigned dogfood-only commits, and the dogfood branch is never pushed.

## Impact

- Code: `internal/verbs` (dogfood_deploy, ship_feature, push, publish, merge_to_branch, a new push guard), `internal/config` (strict local dogfood_branch read), tool descriptions, README.
- Takes effect when the iris daemon is rebuilt and restarted.
