## Decisions

- **`git ... --no-gpg-sign`, per command.** It overrides global, repo and worktree `commit.gpgsign` for that command only. Unlike `git -c commit.gpgsign=false`, it does not propagate through `GIT_CONFIG_PARAMETERS` into git processes started by hooks.
- **Only two call sites write dogfood commits:** the compose `merge --no-ff` and the recompose `cherry-pick`. `iris_cherry_pick` onto the dogfood branch keeps signing: it is a general verb the approved scope leaves unchanged.
- **One guard, four push paths.** `push`, `publish` with push, `ship_feature` and `merge_to_branch` are the verbs that push a branch by a caller-chosen or checked-out name. Each calls one helper before any side effect.
- **Match both ends by name, ignoring case,** after stripping `refs/heads/` and `heads/`. `push` and `ship_feature` accept only valid branch names and push `refs/heads/...` sources, so a refspec (`dev:file`) or a detached worktree's `HEAD` cannot select the dogfood tip.
- **`merge_to_branch` sources need a commit check too,** because `source_ref` is any commit-ish (`dev^0`, `dev@{0}`, a SHA). It refuses a commit that only the dogfood branch contains, under the source lock, ignoring compose scratch branches. A commit on no ref is refused when the dogfood reflog shows a past tip contained it; this catches replaced composites without new state, and still allows other loose commits. Its reach ends when git expires the reflog (90 days by default, 30 for unreachable entries) or the branch is deleted.
- **`merge_to_branch` targets must check out as exactly `refs/heads/<target>`.** A syntactically valid name such as `main-worktree/HEAD` otherwise detaches, and `git push` follows it to another branch. Refusing any commit equal to the dogfood tip was rejected: a feature branch deployed directly would become unmergeable.
- **Fail closed on an unreadable local config.** If `.iris.local.toml` exists but cannot be parsed and no dogfood branch is otherwise known, iris cannot prove the branch is safe to push and refuses.
- **Remote deletion stays allowed.** `branch_delete_remote` and `complete_task` remote deletion publish no commits.

## Limits

The guard is by branch name. A differently named branch (or tag, or remote-tracking ref) created from a dogfood tip carries the composite commits and is not detected. Pushes made outside iris (a plain `git push` on the host, or project build hooks) are not covered.
