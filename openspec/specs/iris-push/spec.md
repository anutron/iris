# iris-push Specification

## Purpose

Lets a sandboxed agent push its task branch (or a named branch) from the host, with optional force-with-lease and guardrails on protected branches.
## Requirements
### Requirement: `iris:push` verb

The plugin SHALL expose `iris:push` as an MCP tool accepting `task_id` (string, required), `force_with_lease` (bool, default false), `branch` (string, optional), and `remote` (string, optional). When `branch` is provided and non-empty, the verb SHALL push that branch; when `branch` is omitted or empty, the verb SHALL push the task's resolved branch. The branch actually acted upon is the "effective branch". The verb SHALL resolve the effective branch as an exact local branch ref (`refs/heads/<effective-branch>`) from the calling task's worktree, push that commit ID to the same branch name on the remote, and report it as `remote_sha`. It SHALL NOT push the worktree's HEAD under another name, or let the host checkout's HEAD select the source. When the branch cannot be resolved (including a detached worktree with no `branch` argument, a tag, or a revision expression) the verb SHALL refuse without pushing. When `remote` is provided and non-empty, the verb SHALL push to that named git remote; when `remote` is omitted or empty, the verb SHALL push to `origin`. The remote actually acted upon is the "effective remote". The effective remote MUST be a remote already configured in the source repo — iris SHALL validate it exists (e.g. via `git remote get-url <remote>`) before pushing and SHALL NOT accept a URL or add remotes. On success the verb SHALL return `{pushed: true, branch, remote, remote_sha}` where `branch` is the effective branch and `remote` is the effective remote; on failure it SHALL return a structured error and leave the remote's refs unchanged. The default-branch refusal and source-repo allowlist SHALL apply to the effective branch. The verb SHALL reject an effective branch or an effective remote that begins with `-` before invoking git, so an override cannot smuggle flags into `git push`.

#### Scenario: Successful push of a task branch

- **WHEN** the verb is invoked without `branch` or `remote` for a task whose branch `argus/<task-slug>` has commits ahead of origin
- **THEN** iris pushes that branch's tip commit to `refs/heads/argus/<task-slug>` on origin and returns `{pushed: true, branch: "argus/<task-slug>", remote: "origin", remote_sha: "<sha>"}`

#### Scenario: Explicit branch override pushes the named branch

- **WHEN** the verb is invoked with `branch="feature-x"` for a task whose resolved branch is `argus/<task-slug>`, and `feature-x` exists in the source repo with commits ahead of origin
- **THEN** iris pushes the tip of `feature-x` (NOT the worktree's current commit or the host checkout's HEAD), and returns `{pushed: true, branch: "feature-x", remote: "origin", remote_sha: "<tip of feature-x>"}`

#### Scenario: Explicit remote override pushes to the named remote

- **WHEN** the verb is invoked with `remote="upstream"` for a task whose effective branch is `argus/<task-slug>`, and `upstream` is a remote configured in the source repo
- **THEN** iris pushes that branch's tip to `upstream` (NOT origin) and returns `{pushed: true, branch: "argus/<task-slug>", remote: "upstream", remote_sha: "<sha>"}`

#### Scenario: Refuses a remote that is not configured

- **WHEN** the verb is invoked with a `remote` that is not a remote configured in the source repo
- **THEN** iris returns a structured error naming the unknown remote, does NOT invoke `git push`, and no ref changes

#### Scenario: Rejects a remote override beginning with a dash

- **WHEN** the verb is invoked with a `remote` override that begins with `-`
- **THEN** iris returns a structured error stating the remote must not begin with `-`, does NOT invoke git, and no ref changes

#### Scenario: Rejects a branch override beginning with a dash

- **WHEN** the verb is invoked with a `branch` override that begins with `-` (e.g. `--upload-pack=evil`)
- **THEN** iris returns a structured error stating the branch must not begin with `-`, does NOT invoke git, and origin's refs are unchanged

#### Scenario: Refuses to push the default branch

- **WHEN** the effective branch (resolved task branch, or the `branch` override) equals the source repo's default branch (`main` or `master`)
- **THEN** iris returns a structured error and performs no push (the remote's refs are unchanged)

#### Scenario: Refuses an unknown task ID

- **WHEN** the verb is invoked with a `task_id` that argus does not recognize
- **THEN** iris returns a structured error naming the task ID and performs no push

#### Scenario: `--force-with-lease` succeeds when remote tracks correctly

- **WHEN** the verb is invoked with `force_with_lease=true` after a `git commit --amend` on the effective branch
- **THEN** iris pushes the branch tip with `--force-with-lease`, the push succeeds, and the remote's ref advances to the amended SHA

#### Scenario: Non-fast-forward without `--force-with-lease` errors clearly

- **WHEN** the effective remote's branch has a commit the worktree does not, and the verb is invoked with `force_with_lease=false`
- **THEN** iris returns a structured error surfacing git's non-fast-forward message and the remote's ref remains at the competing commit

#### Scenario: Refuses a source repo outside the project allowlist

- **WHEN** the resolved source-repo path does not match any allowlisted argus project
- **THEN** iris returns a structured error naming the rejected path and performs no push

#### Scenario: Direct CLI invocation runs the same verb

- **WHEN** the user runs `iris push <task-id> [--force-with-lease] [--branch <name>] [--remote <name>]` from any shell on the host
- **THEN** the same `verbs.Push` Go function executes (bypassing the daemon process) and prints the structured result

#### Scenario: Detached worktree never publishes the host checkout

- **GIVEN** the calling worktree is in detached HEAD and the host checkout is on another commit
- **WHEN** the verb is invoked with `branch="feature-x"`
- **THEN** the remote receives the tip of `feature-x`
- **AND** without `branch` the verb refuses, naming the detached HEAD, and pushes nothing

#### Scenario: Unresolvable branch is refused

- **WHEN** `branch` does not name an existing local branch
- **THEN** iris returns an error naming it and changes no remote ref

### Requirement: The dogfood branch is never pushed

No iris verb SHALL push the repo's configured `dogfood_branch` to any remote. This covers `iris:push`, `iris:push_ref`, `iris:publish` with `push=true`, `iris:ship_feature`, `iris:merge_to_branch` (real runs), `iris:tag` and `iris:complete_task`. The branch name SHALL come from the repo's dogfood configuration and SHALL be compared ignoring case. A verb SHALL refuse when the dogfood branch is the source or the destination branch, before any local or remote ref changes, with an error that names the branch and says it is a host-local composite that must never reach a remote.

Verbs that accept a free-form commit (`iris:push_ref`, `iris:tag`, `iris:merge_to_branch`) SHALL also refuse when any commit the push would carry is dogfood-only: in the history of a current or past dogfood tip and on no other branch, remote-tracking ref or tag. `iris:publish` with `push=true` SHALL apply the same check to the worktree commit it publishes. A commit another branch or tag also contains SHALL be accepted.

When no dogfood branch is known because `.iris.local.toml` cannot be parsed, these verbs SHALL refuse. Deleting a remote ref SHALL remain allowed.

#### Scenario: Push of the dogfood branch is refused

- **WHEN** `dogfood_branch = "dev"` and `iris:push` is invoked with `branch="dev"` for any remote, with or without `force_with_lease`
- **THEN** iris returns an error naming `dev` and the reason, and no remote ref changes

#### Scenario: Push ref cannot publish the composite under another name

- **WHEN** `iris:push_ref` is invoked with the dogfood branch as source or destination, or with a source such as `dev^0`, `HEAD` or a SHA that only the dogfood branch contains
- **THEN** iris refuses and no remote ref changes

#### Scenario: A commit stacked on the composite is refused

- **WHEN** the source is a new commit whose parent only the dogfood branch contains
- **THEN** iris refuses and no remote ref changes

#### Scenario: Other push paths refuse

- **WHEN** `iris:publish` (`push=true`), `iris:ship_feature`, `iris:merge_to_branch`, `iris:tag` or `iris:complete_task` would push the dogfood branch or its dogfood-only commits
- **THEN** iris refuses before changing any local or remote ref

#### Scenario: A commit shared with a feature branch still pushes

- **WHEN** a feature commit was deployed to dogfood and is also on its own branch, and `iris:push_ref` pushes it by SHA
- **THEN** the push succeeds

#### Scenario: Unreadable local config fails closed

- **WHEN** `.iris.local.toml` does not parse and no dogfood branch is otherwise known
- **THEN** iris refuses the push and names the file

