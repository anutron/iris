## Why

The Sketch 1.63.0 release needed to tag an approved commit after main advanced and fast-forward production to that exact commit. Iris could do neither operation directly, so Aaron ran both on the host.

## What Changes

- Add an optional commit target to `iris_tag`.
- Add `iris_push_ref` for publishing explicit refs and object IDs, including updates to production and default branches.
- Document both commands and add a GitHub Actions check that runs the existing race-enabled Go suite.

## Capabilities

### New Capabilities

- `iris-push-ref` lets agents publish explicit Git refs through a detached, pollable transfer.

### Modified Capabilities

- `iris-tag` accepts a ref or SHA for the tagged commit.
- `iris-worktree-runs` includes detached explicit-ref pushes.

## Impact

The Git verbs, MCP registration, CLI, Iris skill, and release documentation gain the new inputs. The GitHub workflow uses the repository's existing Go test target.
