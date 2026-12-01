# iris-push-ref Specification

## Purpose
Publishes an exact Git object to a branch or tag on a configured remote and reports the destination's before and after SHAs.
## Requirements
### Requirement: Push one explicit Git ref

Iris SHALL expose `iris_push_ref` via MCP and `iris push-ref` via CLI. The operation SHALL accept `task_id`, `source`, `destination`, optional `remote` defaulting to `origin`, optional `force_with_lease` defaulting to false, and optional `expected_sha` requiring `force_with_lease`. It SHALL resolve the source in the task's allowlisted source repo and push that object to the exact destination under the source-repo lock. It SHALL accept local or tracking refs, full or abbreviated object IDs that resolve unambiguously, and tag or ref sources suffixed with `^{commit}`. Destinations SHALL be valid fully qualified `refs/heads/*` or `refs/tags/*` names, including the default branch. The operation SHALL reject leading-dash inputs, malformed refs and unknown remotes, and MUST use a remote configured in the source repo. It SHALL update only the destination ref and let Git enforce ordinary fast-forward and tag-update semantics by default. On successful completion it SHALL return `pushed`, `source`, `destination`, `remote`, `before_sha`, and `after_sha`. An absent ref SHALL be represented by an empty SHA. Endpoint observations SHALL use configured push URLs. For multiple push URLs, return per-endpoint SHAs in configured order and mirror the first endpoint's SHAs at the top level.

#### Scenario: Push a specific object to a new branch

- **WHEN** an agent pushes a SHA to a valid new branch on a configured remote
- **THEN** the destination is created at that SHA
- **AND** the before SHA is empty and the after SHA is the pushed object ID

#### Scenario: Fast-forward production or the default branch

- **WHEN** an agent pushes a tag's peeled commit to a branch that can fast-forward
- **THEN** the named branch advances to that exact commit, including for the default branch

#### Scenario: Preserve an annotated tag

- **WHEN** the source names an annotated tag and the destination is a new tag
- **THEN** the pushed object ID is the tag object ID

#### Scenario: Check leases on rewrites

- **WHEN** a push would rewrite a branch
- **THEN** the plain push is rejected
- **AND** a force-with-lease push succeeds only if the remote still meets the explicit expected SHA or the before-push observation used as its lease

#### Scenario: Reject invalid endpoints and refs

- **WHEN** the remote is a URL or unknown name, or the source or destination has a leading dash or fails validation
- **THEN** the verb returns an error before pushing
