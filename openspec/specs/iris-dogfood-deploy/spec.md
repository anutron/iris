# Iris dogfood deploy specification

## Purpose

Deploy a lease-protected composite dogfood ref, restart on that checkout, and wait for project-configured service readiness with pollable results.
## Requirements
### Requirement: One-step dogfood deployment

Iris SHALL expose `iris_dogfood_deploy(task_id, ref, compose, force, lease_override, wait_seconds)` and `iris dogfood-deploy`. It SHALL resolve the target, require a configured dogfood branch and clean host tree, resolve ref to a commit, and deploy that commit on the dogfood branch. Direct deployment SHALL refuse dropping existing dogfood commits unless force is explicit. Composition SHALL merge the requested commit with `--no-ff` onto the current dogfood tip under the source lock, abort unresolved conflicts, and preserve the prior dogfood tip on abort. Composition SHALL preserve existing manifest base/layers and append the requested layer when a prior manifest exists. Without a prior manifest, the generated record SHALL describe the prior dogfood tip and added layer. The source lock SHALL span composition, ref movement, build, restart and readiness. The host SHALL remain on dogfood after deployment.

#### Scenario: Deploy a composed ref

- **WHEN** the lease holder deploys a reachable descendant ref
- **THEN** build and restart execute with dogfood checked out, the host stays there, and the result includes the deployed SHA, readiness outcome and warnings

#### Scenario: Preserve existing work by composition

- **WHEN** compose is true and ref diverges from dogfood
- **THEN** iris merges ref onto dogfood with --no-ff and deploys the resulting merge commit

#### Scenario: Conflict aborts safely

- **WHEN** composition conflicts without an opt-in or conflicts in a path outside the configured outputs
- **THEN** Iris aborts the merge before running a generator, retains the prior dogfood tip and manifest, and skips build and restart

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

### Requirement: Opt-in generated conflict resolution

Shared configuration SHALL accept an optional `[dogfood.compose.regenerate]` table containing a nonempty list of unique, exact repository-relative generated file paths and a nonblank shell command. Iris SHALL attempt regeneration only after a compose merge fails with conflicts exclusively in those paths. Iris SHALL seed the conflicted outputs from the merge sides and run the configured command from the root of the composed tree. Iris SHALL require a successful command, generated files without conflict markers, and no unexpected changes outside the configured paths before committing the merge. A failed attempt SHALL discard the temporary composition before moving the live branch, writing its manifest, or building or restarting. When a command runs, the deploy result SHALL expose the command and its exit status, including on error.

#### Scenario: Regenerate generated-only conflicts

- **WHEN** every conflict is in a configured output and the command regenerates the outputs from the merged source inputs
- **THEN** Iris commits and deploys the merge with the regenerated files and reports the command and exit status zero

#### Scenario: Command fails

- **WHEN** an eligible command exits nonzero after writing partial output
- **THEN** Iris reports the command and exit status, discards the partial composition, and preserves the current dogfood tip and manifest

#### Scenario: Generator leaves an invalid tree

- **WHEN** a successful command leaves conflict markers or modifies files outside its configured outputs
- **THEN** Iris discards the composition and preserves the current dogfood tip and manifest

