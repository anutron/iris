# iris-publish Specification

## Purpose

Publishes a worktree's HEAD to a managed system's source repo branch, then builds and restarts the system, with pre-flight refusals and an audit log.
## Requirements
### Requirement: `iris:publish` verb

The plugin SHALL expose `iris:publish` as both an MCP tool and CLI subcommand accepting `task_id` (string, required), `branch` (string, optional – defaults to the source repo's currently-checked-out branch), `push` (bool, default false), and `reset` (bool, default false). On success the verb SHALL return a structured result naming the target source repo, the branch updated, the worktree HEAD applied, whether a push happened, and the full build + restart output. On failure it SHALL return a structured error and SHALL NOT advance the source repo's ref or working tree past pre-flight.

#### Scenario: Successful ff-only publish updates source repo and rebuilds

- **GIVEN** an argus task whose worktree has a commit ahead of the source repo's currently-checked-out branch, and the worktree's HEAD is a descendant of the source repo's branch tip
- **WHEN** `iris:publish` is invoked with the task_id and no other flags
- **THEN** iris acquires the per-source-repo lock, runs `git -C <source-repo> merge --ff-only <worktree-sha>`, runs the configured build, dispatches the configured restart mechanism, writes an audit entry with `mode = "publish"`, releases the lock, and returns a structured success result

#### Scenario: `--reset` performs a hard reset of ref and working tree

- **GIVEN** a worktree whose HEAD is NOT a descendant of the source repo's branch tip (the histories have diverged)
- **WHEN** `iris:publish` is invoked with `reset = true`
- **THEN** iris runs `git -C <source-repo> reset --hard <worktree-sha>`, then rebuilds and restarts; the source repo's ref AND working tree both move to the worktree's HEAD

#### Scenario: `--push` also pushes the target branch to origin

- **WHEN** `iris:publish` is invoked with `push = true` after a successful local update
- **THEN** iris runs `git -C <source-repo> push origin <branch>` after the local ref update but before the build, and includes the resulting remote SHA in the structured result

### Requirement: Pre-flight refusals before any side effect

`iris:publish` SHALL perform pre-flight checks before acquiring the lock or mutating any state, and SHALL refuse with a structured error if any fails. Because `iris:publish` advances the source repo to the **worktree's** HEAD, the configuration that will run after the update is the worktree's `.iris.toml`; the `.iris.toml` pre-flight check therefore SHALL load and validate the worktree's `.iris.toml` (the configuration being published), not the source repo's pre-publish `.iris.toml`. The structured `valid: false` / `errors` shape is preserved.

#### Scenario: Refuses dirty worktree

- **WHEN** the argus worktree has uncommitted changes (`git status --porcelain` returns non-empty)
- **THEN** iris returns a structured error naming the dirty paths and does NOT acquire the lock or touch the source repo

#### Scenario: Refuses dirty source repo

- **WHEN** the source repo's working tree has uncommitted changes
- **THEN** iris returns a structured error naming the dirty paths and does NOT acquire the lock (avoids clobbering operator's in-progress work via `--reset` or surprising the operator with a half-applied state via `--ff`)

#### Scenario: Refuses missing or invalid published `.iris.toml`

- **WHEN** the worktree root does not contain a readable `.iris.toml`, or the worktree's `.iris.toml` fails schema validation
- **THEN** iris returns a structured error naming the expected path and validation errors and does NOT acquire the lock or mutate the source repo

#### Scenario: Refuses source repo outside argus project allowlist

- **WHEN** the resolved source-repo path does not match any allowlisted argus project
- **THEN** iris returns a structured error naming the rejected path and does NOT acquire the lock

#### Scenario: Refuses when target branch is not source repo's current HEAD

- **WHEN** the resolved `branch` (either supplied or defaulted) is NOT the source repo's currently-checked-out branch
- **THEN** iris returns a structured error naming both the requested branch and the source repo's actual current branch, and does NOT mutate the source repo (v1.2 constraint – a future flag may add checkout behavior)

#### Scenario: Refuses non-ancestor worktree HEAD without --reset

- **WHEN** the worktree's HEAD is NOT an ancestor-descendant of the source repo's branch tip and `reset = false`
- **THEN** iris returns a structured error naming both SHAs and pointing at `--reset`, and does NOT advance the ref

### Requirement: Per-source-repo lock spans git update, build, and restart

`iris:publish` SHALL acquire the per-source-repo mutex immediately after pre-flight and SHALL hold it through git update, optional push, build, and restart. The lock SHALL be released before the verb returns.

#### Scenario: Concurrent publish + reload on same source repo serialize

- **WHEN** `iris:publish` and `iris:reload` are invoked concurrently against the same source repo
- **THEN** the second call blocks until the first releases the lock; neither sees a partial state from the other

#### Scenario: Lock released on every failure path

- **WHEN** any step (ff merge, reset, push, build, restart) fails
- **THEN** iris writes a failure audit entry, releases the lock, and returns the structured error

### Requirement: Build and restart delegate to reload's helpers

`iris:publish` SHALL invoke the same build and restart implementations as `iris:reload` (`runBuildBlock` and `dispatchRestart`), reading the configuration from the source repo's `.iris.toml`. Output capture, timeout enforcement, and restart-mechanism dispatch SHALL be identical to reload.

#### Scenario: Build failure aborts before restart

- **WHEN** the configured build command exits non-zero
- **THEN** iris captures the combined output into `build_output`, writes a failure audit entry, releases the lock, and returns a structured error; the restart is NOT attempted

#### Scenario: Restart mechanism dispatch matches reload

- **WHEN** the source repo's `.iris.toml` declares `[restart] mechanism = "launchagent"` (or signal, exec, none, launchdaemon)
- **THEN** iris dispatches via the same `dispatchRestart` helper used by reload, returning the same output / warnings / errors

#### Scenario: Cross-repo restart works; self-publish refused for exit_code

- **WHEN** the source repo's `.iris.toml` declares `[restart] mechanism = "exit_code"` and the resolved source repo is iris's own deployed repo
- **THEN** iris refuses with a structured error stating that `exit_code` is only meaningful from `iris:reload` (publish is always cross-repo by construction – the worktree is the iris-managed task's workspace, not the iris source repo)

### Requirement: Audit log uses `mode: "publish"`

`iris:publish` SHALL append one JSON line per call to the same audit log used by `iris:reload` (`~/.iris/reload-history.jsonl`), with `mode = "publish"`. The schema SHALL match reload's `AuditEntry`; absent fields (e.g., `pulled`, which doesn't apply) are left at zero values.

#### Scenario: Success writes an audit entry with mode=publish

- **WHEN** a publish succeeds
- **THEN** iris appends a JSON line containing `{ timestamp, caller, target_source_repo, mode: "publish", pre_pull_sha, post_pull_sha, build_output, restart_mechanism, restart_output, restart_pending, outcome: "success" }` where `pre_pull_sha` is the source repo's HEAD before the update and `post_pull_sha` is the worktree HEAD that was applied

#### Scenario: Failure writes an audit entry with outcome=failure

- **WHEN** publish fails at any step
- **THEN** iris appends a JSON line with `mode: "publish"`, `outcome: "failure"`, and the error captured in `failure_reason`

#### Scenario: `iris ls` surfaces publish events alongside reloads

- **WHEN** the operator runs `iris ls`
- **THEN** publish entries appear in the same listing as reload entries, distinguishable by their `mode` value

### Requirement: Optional `--push` matches v1.0 `iris:push` guardrails

When `--push` is set, `iris:publish` SHALL push `<branch>` to origin from the source repo using the same guardrails as v1.0 `iris:push`: no force-push, default-branch refusal applies. Push happens AFTER the local ref update but BEFORE the build.

#### Scenario: Push runs after local update

- **WHEN** `iris:publish` is invoked with `push = true`
- **THEN** iris updates the local ref first (ff or reset), then runs `git push origin <branch>`, then builds + restarts; push failure aborts before the build runs

#### Scenario: Push refuses default branch even in publish

- **WHEN** the target branch equals the source repo's default branch and `push = true`
- **THEN** iris returns a structured error (same posture as `iris:push`) and does NOT push; the local update (ff or reset) has already happened

#### Scenario: Push failure surfaces git output

- **WHEN** `git push` exits non-zero (e.g., non-fast-forward, network failure)
- **THEN** iris returns a structured error containing git's stderr, writes a failure audit entry, and aborts before the build

### Requirement: `task_id` is required

`iris:publish` SHALL require `task_id`. The verb SHALL NOT support a no-arg / self-target invocation.

#### Scenario: Missing task_id is refused

- **WHEN** `iris:publish` is invoked with no `task_id`
- **THEN** iris returns a structured error naming the missing parameter

#### Scenario: Unknown task_id is refused

- **WHEN** `iris:publish` is invoked with a `task_id` that argus does not recognize
- **THEN** iris returns a structured error naming the task ID and performs no mutation

### Requirement: CLI mirrors MCP behavior

The plugin SHALL expose `iris publish <task_id> [--branch=X] [--push] [--reset]` as a cobra subcommand that calls the same `verbs.Publish` Go function as the MCP handler, against the live host shell, with the same structured result and exit-code-on-failure semantics.

#### Scenario: CLI invocation produces same structured result

- **WHEN** the user runs `iris publish <task-id> --reset --push` from any shell
- **THEN** the same `verbs.Publish` Go function executes and prints the structured result (JSON, by convention with other iris verbs); a failure returns a non-zero exit code

### Requirement: Validation targets the published configuration

`iris:publish` SHALL validate the `.iris.toml` it is about to publish — the worktree's `.iris.toml` at the worktree HEAD — rather than the source repo's stale pre-publish `.iris.toml`. Because the clean-worktree pre-flight check guarantees the worktree's working tree equals its HEAD, and the publish sets the source repo to that same HEAD, the worktree's `.iris.toml` is exactly the configuration the rebuilt binary will consume after the update. This validates the post-update truth without reordering past the (potentially destructive `--reset`) mutation.

#### Scenario: Worktree config is the validated config

- **WHEN** the worktree's `.iris.toml` differs from the source repo's current `.iris.toml` (the worktree is ahead)
- **THEN** iris validates the worktree's `.iris.toml`, and the publish succeeds or fails based on the worktree's config — the one that will run after the update

#### Scenario: Invalid worktree config is refused before the mutation

- **WHEN** the worktree's `.iris.toml` fails schema validation
- **THEN** iris refuses before acquiring the lock and before any `merge --ff-only` or `reset --hard`, leaving the source repo untouched

### Requirement: Forward-compatible unknown fields are tolerated during publish pre-flight

During publish pre-flight, `iris:publish` SHALL decode the worktree's `.iris.toml` in a forward-compatible mode in which unknown fields (top-level or nested) are downgraded from validation errors to non-fatal warnings, surfaced in the structured result's `warnings` and in the audit-log entry. This makes publishing a worktree that introduces an additive `.iris.toml` field succeed in a single call: the old running daemon tolerates the new field, then the rebuilt binary understands it. The tolerance applies to unknown fields only; `schema_version` mismatch and malformed TOML remain hard refusals, and `iris:validate_config` remains strict.

#### Scenario: Unknown field in the worktree config is tolerated

- **WHEN** the worktree's `.iris.toml` contains a field the running binary does not recognise, but is otherwise valid
- **THEN** iris does NOT refuse; it records a warning naming the unknown field, performs the update, build, and restart, and includes the warning in the result and audit entry

#### Scenario: schema_version mismatch in the worktree config is not tolerated

- **WHEN** the worktree's `.iris.toml` sets `schema_version` to an unsupported value
- **THEN** iris still refuses with a structured `schema_version` error before mutating the source repo

### Requirement: Clean-tree pre-flight ignores `.iris.local.toml`

`iris:publish`'s pre-flight working-tree cleanliness checks — on both the argus worktree and the source repo — SHALL NOT treat the presence of `.iris.local.toml` as a dirty working tree. `.iris.local.toml` is iris's own managed per-developer overlay; publish MUST tolerate it. Any other uncommitted change SHALL still make the tree dirty and SHALL still cause publish to refuse before acquiring the lock or touching the source repo.

#### Scenario: Untracked `.iris.local.toml` alone does not block publish

- **GIVEN** a source repo (or argus worktree) whose only uncommitted change is an untracked `.iris.local.toml`
- **WHEN** `iris:publish` runs its pre-flight clean-tree checks
- **THEN** the checks pass — publish does NOT refuse as "dirty" on account of `.iris.local.toml`

#### Scenario: A real uncommitted change still refuses

- **GIVEN** a source repo (or argus worktree) with another uncommitted change alongside `.iris.local.toml`
- **WHEN** `iris:publish` runs its pre-flight clean-tree checks
- **THEN** publish still refuses as "dirty", naming the real change but not `.iris.local.toml`

### Requirement: Secrets resolution matches reload

`iris:publish` SHALL inject resolved `[secrets.env]` mappings from the source repo's
`.iris.local.toml` into its build step and (when `[restart] mechanism = "exec"`) its restart step,
identically to `iris:reload` — because it invokes the same `runBuildBlock` and `dispatchRestart`
implementations.

#### Scenario: Resolved secrets reach a publish's build and exec-restart steps

- **GIVEN** the source repo's `.iris.local.toml` declares a resolvable `[secrets.env]` mapping and
  `[restart] mechanism = "exec"`
- **WHEN** `iris:publish` runs its build and restart steps
- **THEN** both subprocess environments include the resolved mapping, identically to `iris:reload`

#### Scenario: An unresolved secret does not abort the publish

- **GIVEN** a `[secrets.env]` mapping whose source fails to resolve
- **WHEN** `iris:publish` runs
- **THEN** the publish proceeds (subject to its own existing success/failure semantics), with that
  target variable left unset and a warning logged naming the variable and its source descriptor

### Requirement: Deploy hooks with automatic rollback

`iris:publish` SHALL run the worktree's `[deploy]` hooks (`pre`, `post`, `rollback`) around its build and restart with the same semantics, environment (`IRIS_DEPLOY_DIR`, `IRIS_DEPLOY_ID`, `IRIS_DEPLOY_SHA` = the published SHA), timeout, logging and result reporting as `iris:reload`, with the source repo as working directory. Without a `[deploy]` hook the result and behavior are unchanged.

#### Scenario: Post failure rolls back and publish fails

- **GIVEN** `[deploy]` declares `pre`, `post` and `rollback`, and `post` exits non-zero
- **WHEN** `iris:publish` runs
- **THEN** `pre`, build, restart, `post`, `rollback` run in that order, publish returns an error, and the result carries a `deploy` report with status `rolled_back`

#### Scenario: No deploy table

- **WHEN** `.iris.toml` has no `[deploy]` hooks
- **THEN** the publish result has no `deploy` field

