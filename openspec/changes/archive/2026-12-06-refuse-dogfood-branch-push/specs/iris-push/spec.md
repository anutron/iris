## ADDED Requirements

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
