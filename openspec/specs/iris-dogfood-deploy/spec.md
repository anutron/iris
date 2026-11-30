# Iris dogfood deploy specification

## Purpose

Deploy a lease-protected composite dogfood ref, restart on that checkout, and wait for project-configured service readiness with pollable results.
## Requirements
### Requirement: One-step dogfood deployment

Iris SHALL expose `iris_dogfood_deploy(task_id, ref, compose, force, lease_override, wait_seconds)` and `iris dogfood-deploy`. It SHALL resolve the target, require a configured dogfood branch and clean host tree, resolve ref to a commit, and deploy that commit on the dogfood branch. Direct deployment SHALL refuse dropping existing dogfood commits unless force is explicit. Composition SHALL merge the requested commit with `--no-ff` onto the current dogfood tip under the source lock, abort conflicts, and preserve the prior dogfood tip on conflict. Composition SHALL preserve existing manifest base/layers and append the requested layer when a prior manifest exists. Without a prior manifest, the generated record SHALL describe the prior dogfood tip and added layer. The source lock SHALL span composition, ref movement, build, restart and readiness. The host SHALL remain on dogfood after deployment.

#### Scenario: Deploy a composed ref

- **WHEN** the lease holder deploys a reachable descendant ref
- **THEN** build and restart execute with dogfood checked out, the host stays there, and the result includes the deployed SHA, readiness outcome and warnings

#### Scenario: Preserve existing work by composition

- **WHEN** compose is true and ref diverges from dogfood
- **THEN** iris merges ref onto dogfood with --no-ff and deploys the resulting merge commit

#### Scenario: Conflict aborts safely

- **WHEN** composition conflicts
- **THEN** iris aborts the merge, retains the prior dogfood tip, and does not build or restart

### Requirement: Configured readiness with evidence

Shared-kind `[dogfood_ready]` configuration SHALL support ports, health_urls, timeout_seconds and interval_seconds. Ports MUST be in 1–65535, URLs MUST be HTTP or HTTPS with a host, and timing values MUST be non-negative (zero uses the default of 120 seconds for timeout and 1 second for interval). Timing values SHALL be at most 86400 seconds and the interval MUST be finite. After restart iris SHALL poll localhost TCP ports and HTTP URLs until all pass together or the configured timeout expires. HTTP readiness SHALL require 2xx without following redirects. A dogfood branch checked out in another worktree SHALL be refused without resetting that worktree. A timeout SHALL fail with one line naming expected versus found checks plus evidence. Results SHALL include a post-cleanup dogfood_lease snapshot for successful deployments, exposing the lease holder and effective expiry supplied by the lease view, along with readiness evidence and the built commit; served_commit SHALL only be populated on successful cross-restart readiness. Without readiness checks, iris SHALL warn that service readiness is unverified and SHALL not claim a served commit.

#### Scenario: Wait for delayed readiness

- **WHEN** one configured port opens before another health URL returns 2xx
- **THEN** deploy waits until both pass before reporting readiness success

#### Scenario: Readiness timeout

- **WHEN** a configured check remains unavailable
- **THEN** deploy returns a failure containing expected and found checks and their latest evidence

#### Scenario: Invalid readiness config

- **WHEN** iris_validate_config reads an invalid port, URL, or timing value
- **THEN** it returns structured field validation errors

### Requirement: Dogfood-only commits are unsigned

Every commit iris itself writes to build the dogfood branch (the `compose` merge commit and the post-ship recompose cherry-picks) SHALL be created with commit signing disabled for that git invocation only, so the commit does not depend on the host's signing program. Iris MUST NOT modify any git config file (system, global, repository or worktree). All other iris verbs, including `iris_cherry_pick`, `iris_merge_to_master`, `iris_merge_to_branch` and `iris_complete_task`, SHALL keep honoring the host's signing configuration.

#### Scenario: Compose succeeds while the signer is unavailable

- **WHEN** the repository requires commit signing, the signing program always fails, and a `compose` deployment merges a diverged ref
- **THEN** the deployment succeeds with an unsigned merge commit, the signing program is not invoked, and the git config is unchanged

#### Scenario: Recompose succeeds while the signer is unavailable

- **WHEN** signing is required, the signing program always fails, and a post-ship recompose replays the remaining layers
- **THEN** the recompose succeeds without invoking the signing program

#### Scenario: Other commit verbs still sign

- **WHEN** signing is required, the signing program always fails, and a non-dogfood verb that creates a commit runs
- **THEN** that verb fails because the commit could not be signed

### Requirement: The dogfood branch is never pushed

Iris MUST NOT push the configured dogfood branch to any remote. `iris_push`, `iris_publish` with `push`, `iris_ship_feature` and `iris_merge_to_branch` SHALL refuse before any side effect, with a one-line error that names the dogfood branch and states that it carries unsigned dogfood-only commits. The refusal SHALL apply whether the dogfood branch is the pushed source or the remote destination, including when it is spelled `refs/heads/<branch>` or `heads/<branch>`. Names SHALL compare ignoring case. `iris_merge_to_branch` SHALL also refuse it as `source_ref`, and SHALL refuse any `source_ref` spelling (revision expression or SHA) that resolves to a commit which, among local branches, remote-tracking refs and tags, only the dogfood branch contains (iris compose scratch branches SHALL NOT count as another ref), or which no such ref contains but a past dogfood tip in the branch reflog did; a commit another such ref also contains SHALL be allowed. `iris_merge_to_branch` SHALL refuse a `target_branch` that does not check out as exactly that local branch, and SHALL push it by its fully qualified ref. `iris_push` SHALL refuse a task worktree with a detached HEAD, and SHALL push the task branch by its fully qualified ref. `iris_push` and `iris_ship_feature` SHALL refuse a branch argument that is not a valid branch name. A dry run, which pushes nothing, is not affected. If `.iris.local.toml` exists but cannot be parsed and no dogfood branch is otherwise known, these pushes SHALL be refused. Pushing other branches, and deleting a remote branch, are unaffected. Repositories with no dogfood branch are unaffected.

#### Scenario: Push of the dogfood branch is refused

- **WHEN** `iris_push` would send the dogfood branch to any configured remote, as either source or destination
- **THEN** iris returns the one-line refusal and no remote ref changes

#### Scenario: Other push paths refuse too

- **WHEN** `iris_publish` with `push`, `iris_ship_feature` or a non-dry-run `iris_merge_to_branch` names the dogfood branch
- **THEN** iris refuses before updating, merging or pushing anything

#### Scenario: Spelled dogfood commit is refused

- **WHEN** `iris_merge_to_branch` receives a `source_ref` such as `<dogfood>^0` or a raw SHA naming a commit only the dogfood branch contains
- **THEN** iris refuses and no ref changes

#### Scenario: Replaced composite is refused

- **WHEN** a composite commit has been replaced on dogfood, no ref contains it, and `iris_merge_to_branch` names it by SHA or reflog expression
- **THEN** iris refuses and no ref changes

#### Scenario: Target is not a branch

- **WHEN** `iris_merge_to_branch` receives a `target_branch` such as `main-worktree/HEAD`
- **THEN** iris refuses and no ref changes

#### Scenario: Shared commit stays mergeable

- **WHEN** `source_ref` names a commit that dogfood and another branch both contain
- **THEN** the merge and push proceed

#### Scenario: Detached worktree cannot push the host checkout

- **WHEN** `iris_push` runs for a task whose worktree has a detached HEAD
- **THEN** iris refuses and no remote ref changes

#### Scenario: Refspec is not a branch name

- **WHEN** `iris_push` or `iris_ship_feature` receives a branch such as `<dogfood>:<path>`
- **THEN** iris refuses it as an invalid branch name

#### Scenario: Other branches still push

- **WHEN** a dogfood branch is configured and a different branch is pushed
- **THEN** the push succeeds as before

#### Scenario: Unreadable local config

- **WHEN** `.iris.local.toml` cannot be parsed and no dogfood branch is otherwise known
- **THEN** iris refuses the push and names the file

