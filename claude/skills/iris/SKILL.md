---
name: iris
description: >-
  Use ONLY inside an argus sandbox (cwd under ~/.argus/worktrees/ or
  ARGUS_TASK_ID set), where iris registers `mcp__argus__iris_*` tools. Reach for
  this when you need to act on the canonical source repo on the HOST — push a
  branch, open/merge/comment on a GitHub PR, merge to the default branch,
  cherry-pick, tag, or run the project build — i.e. anything `Bash(git push)` or
  `Bash(gh ...)` would do but can't from inside the sandbox. Not in an argus
  sandbox? The iris MCP tools are not registered; do not use this skill.
---

# iris — host-side git/GitHub bridge for argus sandboxes

## 1. Gate: are you actually in an argus sandbox?

Before anything else, confirm ONE of these holds:

- your current working directory is under `~/.argus/worktrees/` (equivalently `$HOME/.argus/worktrees/`), **or**
- the `ARGUS_TASK_ID` environment variable is set.

If **neither** holds, stop: **the `mcp__argus__iris_*` tools are not registered in this session.** This skill does not apply. If you genuinely need iris's behavior outside a sandbox, call the `iris` CLI binary directly (e.g. `iris merge-to-master <task-id>`, `iris status`) — it runs the same Go functions the MCP handlers do. Do not try to call `mcp__argus__iris_*` tools; they will not exist.

If the gate holds, continue.

## 2. What iris is

Iris is an argus plugin daemon running on the **host**. It performs a fixed, allowlisted set of git and GitHub operations on the canonical source repo on behalf of agents trapped inside argus worktrees. You call an MCP tool like `mcp__argus__iris_merge_to_master(task_id=...)`; iris resolves your `task_id` to the source repo on the host, performs the operation there under a per-source-repo lock, and returns a structured result. It is **not** a general shell — there is no command-passthrough verb, ever.

## 3. Core mental model — why you need iris at all

Your worktree is a real git checkout, and **local git inside it is fine**: `git status`, `git diff`, `git log`, `git add`, `git commit`, `git branch`, creating/switching your own feature branch — all of that works in the sandbox and you should just use `Bash` for it.

What you **cannot** reach from inside the sandbox is everything that lives on the host *outside* your worktree:

- the **canonical source repo** (the real clone the worktree was spun off from),
- the **`origin` remote** (pushing needs host credentials + network the sandbox doesn't have),
- **GitHub** (the host's `gh` auth).

Iris is the bridge to exactly those. Every iris verb that touches the source repo resolves it from your `task_id` — you never pass a filesystem path, and iris refuses paths outside argus's project allowlist. Branch-moving verbs refuse anything not prefixed `argus/` and refuse to clobber the default branch.

## 4. Tool surface

All tools are registered as `mcp__argus__<name>`. Names below omit the prefix. Unless noted, every verb takes `task_id` (required) and uses it to resolve the source repo.

### Ship (get your branch into the default branch / origin)

- **Never push the dogfood branch** — it is a host-local composite. Every pushing verb refuses the configured `dogfood_branch` (and, for `iris_push_ref`, `iris_tag` and `iris_merge_to_branch`, commits only it holds). Don't work around the refusal; push your feature branch instead.
- **`iris_push`** — publish the task's `argus/*` branch. `branch` pushes that local branch's tip under the same name instead (to rename on the remote, use `iris_push_ref`). Pass a configured `remote` name to override `origin`. Use `remote="upstream"` when opening a same-repo PR upstream for CI. Use `iris_push_ref` when you need an explicit source and destination or are updating the default branch.
- **`iris_push_ref`** — push a `source` ref, SHA, or tag to a full `destination` such as `refs/heads/production`, `refs/heads/main`, or `refs/tags/v1.63.0`. Append `^{commit}` to a tag to push its commit. The `remote` must be a configured name and defaults to `origin`. Branch updates require a fast-forward by default. To rewrite a ref, pass `force_with_lease=true` and optionally pin the destination's current SHA with `expected_sha`. Without an explicit SHA, Iris leases against its observed `before_sha`. The result includes `before_sha` and `after_sha` from the push endpoint. Both push tools use `git_transfer_timeout_seconds` (default 300s) and return a handle if they outlast `wait_seconds`. Poll `iris_run_result` for the result. Verify remote state after `[timeout]` or an unknown run ID, fix credentials or connectivity for `[auth_failure]` or `[network_failure]`, and check Git's rejection for `[other_failure]`.
- **`iris_merge_to_master`** — merge the task's branch into the source repo's default branch (master/main) under lock. Does **not** delete the branch or worktree. Pass `dry_run: true` to preview (`would_succeed`, `files_changed`, `conflicts`) without committing.
- **`iris_merge_to_branch`** — merge (not cherry-pick) an arbitrary `source_ref` (branch, tag, or SHA) into an arbitrary long-lived, non-default `target_branch`, then push it. Runs in a scratch `git worktree`, so the source repo's currently checked-out branch and working tree are never touched. Use this for integration/staging branches that repeatedly absorb whole feature branches — `iris_merge_to_master` is only for the default branch, and `iris_cherry_pick` is for a single commit. Pass `dry_run: true` to preview the same way as `iris_merge_to_master`; `no_ff` (default true) and `message` are optional.
- **`iris_complete_task`** — the composite ship-it: merge → push default branch → delete remote task branch → mark the argus task complete → archive. Each sub-step is a checkpoint; a partial failure returns checkpoints reached so a retry resumes. Use this when you're done and want one call to finish everything.

### PR lifecycle (host `gh` CLI)

- **`iris_gh_pr_create`** — open a PR for the task's branch (`title` required; `body`, `draft` optional). Refuses to open from the default branch. Returns PR number + URL. Target selection: pass `base_repo="owner/repo"` to open a **same-repo PR on that repo** (skips fork detection; the branch must already exist there — push it first with `iris_push remote=...`); otherwise, when `origin` is a fork, it opens a **cross-fork** PR into the upstream parent automatically (`--repo <upstream> --head <fork-owner>:<branch>`); otherwise a same-repo PR on `origin`. Pass `base="branch-name"` to independently select the target **branch** within whichever repo `base_repo`/fork-detection/origin selected — distinct from `base_repo`, which selects the target **repo**; omit it and each mode's default branch applies unchanged. **CI caveat:** GitHub does not run CI on cross-fork PRs from a fork — if you need CI, push to the upstream (`iris_push remote=...`) and use `base_repo` so the PR is same-repo there.
- **`iris_gh_pr_view`** — read a PR's state (`pr_number`); returns `gh`'s JSON (state, checks, reviews, mergeable, isDraft, statusCheckRollup, …). This is your polling tool for "is this PR green / ready to merge?".
- **`iris_gh_pr_ready`** — take a draft PR out of draft (idempotent; reports whether it changed state).
- **`iris_gh_pr_comment`** — post a comment to a PR (`body`). Returns the comment URL.
- **`iris_gh_pr_merge`** — merge a PR (`pr_number`, `strategy` = squash|merge|rebase). v1 does not pre-check CI; `gh` surfaces a failure if required checks are red — poll `iris_gh_pr_view` first. After the remote merge it fetches and fast-forwards the local default branch **without checking anything out**: a host on the dogfood branch (or any other non-default branch) stays put, a host on the default branch fast-forwards, and a diverged or worktree-held local default is left alone with a warning.
- **`iris_gh_pr_close`** — close a PR without merging (optional `delete_branch`).

### Branch & history (on the source repo)

- **`iris_fetch`** — `git fetch origin` in the source repo; returns refs whose tracking SHAs changed. Use before deciding whether you're behind. Same timeout/classification behavior as `iris_push` (above).
- **Long pushes and fetches return a handle.** Both MCP tools accept `wait_seconds` (default 20, max 25). A finished transfer returns its existing result; otherwise `{run_id, status}` means it is still in progress. `queued` means waiting for the source-repo lock; `running` means the operation holds it. Poll `iris_run_result(run_id)` until the final result; do this before opening a PR after a push. Repeating the same transfer options while in progress joins the same run. `running` does not establish that authentication is pending. The CLI remains synchronous.
- **Unattended token authentication is opt-in.** A source repo's `.iris.local.toml` can set top-level `git_auth_token_source = "op://claude/shell-env/GH_PUSH_TOKEN"`, using its existing `[secrets.op]` service-account bootstrap. Push/fetch then use HTTPS for the selected remote's same GitHub repo, with credentials only in subprocess memory and interactive prompts disabled. Missing/rejected tokens return `[auth_failure]` without SSH fallback. Never read a token yourself or put one in a URL, command, config or file. Keep the configured origin unchanged. Classic PATs with `repo` + `workflow` can cover multiple owners but grant broader access than fine-grained tokens. Enabling this setting is a human one-time step; the README has the bootstrap requirements.
- **`iris_branch_create`** — create a branch in the source repo from an arbitrary `base_ref` (e.g. `origin/master`). Does **not** change the source repo's checkout. Pair with `iris_checkout` to switch.
- **`iris_checkout`** — switch the source repo to a branch. `force=false` (default) propagates git's refusal on a dirty tree; `force=true` aborts any in-progress merge/cherry-pick/rebase and discards changes first — the recovery path for a stuck source repo. **Dogfood host:** if the host is on `dogfood_branch` and another task holds the dogfood lease, switching away is refused (names the holder) unless `lease_override=true` (warns first, notifies the holder).
- **`iris_cherry_pick`** — checkout `target_branch` then cherry-pick `commit` under lock; aborts cleanly on conflict (returns conflict paths, leaves a clean tree). Refuses the default branch as target — use `iris_merge_to_master` for that. Same dogfood-lease gate as `iris_checkout` when the target is `dogfood_branch` or the host is on it; `lease_override=true` bypasses it.
- **`iris_branch_delete_remote`** — delete a remote branch via `git push origin :<branch>`. Refuses the default branch. Returns the prior remote SHA.
- **`iris_tag`** — create and push an annotated tag to `origin`. Pass the required `tag` name and optionally a `target` commit ref or SHA and annotation `message`. The target defaults to `origin/<default-branch>`. The tool refuses an existing tag.

### Build & checks

Host commands include the user's Go bin directory in PATH. Cold calls immediately use exported GOBIN/GOPATH, otherwise `$HOME/go/bin`; background discovery starts at daemon startup and refines later calls with `go env GOBIN`, otherwise the first `go env GOPATH` entry plus `/bin`. Calls never wait for discovery. Existing PATH entries retain precedence. This also covers configured builds/restarts, hooks, git/gh, and secret helpers; both direct executable lookup and child processes use the augmented PATH.

- **`iris_run_build`** — run the project's build in the worktree (`script/iris-build` if present, else the Makefile `build` target). Returns command, exit code, and combined output; non-zero exit still carries the output so you see compile errors. Use to gate a PR/merge on a clean build.
- **`iris_run_checks`** — run a repo-defined quality check in the worktree via `script/iris-check <check>` (e.g. `check="lint"`, `"test"`, `"security"`). Script-only, no Makefile fallback; errors naming `script/iris-check` if it's absent or non-executable. Returns command, exit code, and combined output. Output over 64 KiB becomes a bounded tail with `output_truncated`, `output_bytes`, and `log_path` pointing to the full private host log. Recognized RSpec counts and a failure excerpt (at most 16 KiB, with `failure_section_truncated` when shortened) are included. Exit code remains authoritative. Large failures remain MCP errors and add a second JSON content block with this metadata; small responses keep their existing shape. `check` is a single token passed as an argv element to the repo-controlled script, not a shell string.
- **Full check logs** — oversized logs are stored byte-for-byte under the host user cache directory's `iris/check-logs/` with private file permissions. They survive the one-hour run-result expiry and daemon restarts; remove them manually when no longer needed. `log_path` is a host path, which may be outside the caller's sandbox. Timeout output uses the same bounds and preservation policy; failure to save a full log is an explicit error.
- **`iris_run_checks` `args`** — optional list of strings appended after `check` as separate argv entries (`script/iris-check <check> <arg>...`), for running a single spec or test file, e.g. `check="test", args=["spec/models/user_spec.rb"]`. No shell is involved and iris does not glob or expand. Rejected before anything runs: an arg starting with `-` (pass `./-name` for a path that really starts with a dash), containing NUL, or empty; more than 64 args; an arg over 512 bytes. The same check with different args is a different run, so it doesn't join another run's handle. Your repo's `script/iris-check` must treat the extra argv entries as test paths.
- **Long checks and builds return a handle, not a timeout.** Argus caps every iris call at 30 s, so `iris_run_checks` and `iris_run_build` run detached (30-minute ceiling) and wait at most `wait_seconds` (default 20, max 25). If the run finishes in time you get the result directly. Otherwise you get `{run_id, status}`, where `status` is `"queued"` while another check or build holds the worktree and `"running"` once yours is executing. The 30-minute ceiling counts time spent queued. At the ceiling iris SIGKILLs the script's whole process group, so test runners and workers it spawned don't leak (a process that deliberately starts its own session escapes).
- **`iris_run_result(run_id)`** — polls pushes, fetches, checks and builds, waiting up to 25 s more, then returns the original final result (including classified errors) or the handle again. Keep calling until it returns. Calling `iris_run_checks` again with the same check and args while one is running joins it rather than starting a second run. Results are in memory for an hour after completion; an unknown `run_id` means iris may have restarted or the run expired. The outcome is unknown: verify remote state before retrying a push/fetch; re-run checks/builds as needed.

### One-step dogfood deploy

Use `iris_dogfood_deploy(task_id, ref, compose=true)` after claiming the lease. This merges the reachable ref with `--no-ff` onto the current dogfood tip, builds and restarts while dogfood is checked out, and waits for the project's `[dogfood_ready]` ports/health URLs. Fetch first when using `origin/main`. Omit `compose` for a finished descendant ref. Conflicts abort without moving dogfood; resolve them in your worktree.

The host stays on dogfood. Never use the manual checkout-main → reload → checkout-dogfood dance; restarting on main can serve assets from the wrong tree. `iris_set_dogfood` is the lower-level verb for a caller who already composed a finished commit SHA and manifest; it also leaves dogfood selected, but prefer `iris_dogfood_deploy`. Reload from dogfood works under its lease and skips upstream pulls; use deploy for ref changes.

Deploy, set_dogfood and reload accept `wait_seconds` (default 20, clamped 0–25). A `{run_id, status}` response means keep polling `iris_run_result` until completion; caller disconnects do not cancel deployment. Results include a `dogfood_lease` snapshot (including `holder.expires_at` when available), `new_sha`, `reload.built_commit`, `reload.served_commit`, readiness evidence and warnings. No configured probes means unverified readiness and no served_commit. Probes establish configured runtime readiness, not independent process identity. Self-reload of iris reports `restart_pending`; its exit destroys all in-memory run handles, so verify its replacement externally rather than polling an unknown handle forever.

### Dogfood lease (required before deployment)

`iris_dogfood_deploy` replaces the running dogfood build, so only one task may do it at a time. Take turns through the lease:

1. `iris_dogfood_claim(task_id, sha="<commit you need live>")` — pass your required commit, or a host ref such as `main` (resolved once to a full SHA). Returns `already_deployed` if dogfood already contains it: no lease is granted or needed, so continue without deploying or releasing another task's lease. Otherwise returns `granted`, or `queued` with the `holder`, `position`, and `ahead`. Iris messages queued tasks when granted or when a deployment satisfies their commit; call claim again to poll, or use `wait_seconds` (max 25). Omitted `sha` retains a queued request; claims that never specify SHA keep task-only behavior. CLI: `iris dogfood claim --task <id> --sha <commit>`. `position` cuts in line (never affects the holder).
2. `iris_dogfood_deploy(task_id, ref="<ref or commit>", compose=true)` — refused with the holder, `ahead` and `position` (also as structured fields) unless you hold the lease.
3. `iris_dogfood_release(task_id)` — when you are done, so the next task gets it.

An existing holder's claim still returns `granted` even if its commit is contained; explicitly release when done. Ordinary descendant-only deploys preserve contained commits, but `--force` or an external branch rewrite can remove them. “Live” describes dogfood branch contents, not runtime health. Confirm a deployed notice with `iris_status` or another claim with the required SHA before acting; notices name the lease generation and issue time. Satisfied waiters are removed without acquiring ownership.

- Don't hold dogfood for a user who is away.
- Don't hold dogfood while fixing a problem you found: call `iris_dogfood_release`, fix it, then get back in line with a new `iris_dogfood_claim`.
- If the user is away and Iris asks for dogfood back or says someone is waiting, call `iris_dogfood_release` right away.

When an `[iris] Still using dogfood for <repo>?` message appears, answer with a **tool call**, not chat: `iris_dogfood_renew` only while actively using it with the user present, or `iris_dogfood_release`. If you are quiet while someone waits, iris warns once and then releases you; a holder with no word for 30 minutes is released regardless.

**Bounded holds and status.** The absolute hold limit is 30 minutes by default (`[dogfood_lease] max_hold_seconds = 1800` in `.iris.local.toml`, positive integer). Claim and renewal return a `dogfood_lease` snapshot; status exposes the same holder identity, `granted_at`, `last_contact_at` (last Iris activity), `expires_at`, queue positions and `estimated_by` upper handoff estimates. Renewals and restarts cannot extend absolute expiry. A valid deployment flight defers release until it finishes or its bounded mark expires (default 15 minutes). Queue estimates assume unchanged configuration and order. Completed, archived or stopped tasks release on the next scheduler evaluation (normally within five seconds, except protected flights); a bridge awaiting input counts as silent even if it also reports busy.

**Coordinator merge window.** Before the current holder finishes, call `iris_dogfood_claim(task_id=<coordinator>, position=1)` without a SHA to reserve the next slot. This uses existing queue ordering and leaves the current holder alone. If already queued with a SHA, first call `iris_dogfood_release` to leave that commit request, then claim position 1 without SHA; omitting SHA on an existing request retains its commit. Compose, deploy/test, then release promptly. Later explicit queue reordering can move this slot; there is no separate priority class.

**Advisory task metadata.** Iris best-effort writes a compact per-repo summary under namespace `iris`, key `dogfood_lease_<repo slug>`, via the existing Argus metadata API. Departed participants get an empty summary. Metadata can lag after an API failure; use `iris_status` as the source of truth. No Argus changes are required.

**Notices can arrive late.** Argus types an `[iris]` message into your session only when you are idle, so one can land after the situation changed (for example "you have the dogfood lease" after you already released it). Iris cancels notices it knows are obsolete, but every notice also ends with `[lease #N, <timestamp>]`. Before acting on any `[iris]` notice, confirm with `iris_status` (its `dogfood_lease.holder`) or the result of `iris_dogfood_claim` that it is still true. If it is stale, ignore it.

`lease_override` and `force` are different inputs on `iris_dogfood_deploy` and `iris_set_dogfood`: `lease_override=true` deploys without holding the lease (loud `LEASE OVERRIDE:` warning; the holder is told its tree was replaced), while `force=true` only allows a commit-dropping deploy. Neither implies the other. Prefer claiming; override only when the human asked. The same `lease_override` input gates the verbs that deliberately move the host's branch — `iris_checkout`, `iris_cherry_pick`, `iris_merge_to_master` (and `iris_complete_task`, which has no override: claim the lease or wait). They are checked only when the move would change what dogfood serves (host on `dogfood_branch` leaving it, or the dogfood ref being modified); `iris_status` shows `dogfood_branch` and `host_off_dogfood` when the host is on a different branch. `iris_tag`, `iris_ship_feature` and `iris_merge_to_branch` never touch the host checkout. `iris_dogfood_queue_move` and `iris_dogfood_force_release` (needs a `reason`) are for humans/coordinators.

### Self-management (rarely what a task agent wants)

These manage iris-style daemons via a repo's `.iris.toml` (and the optional per-developer `.iris.local.toml` overlay). A normal task agent shipping code almost never needs them; they're for operating iris (or another iris-managed daemon) itself.

- **`iris_status`** — for one managed system: resolved config, current HEAD/branch, default branch, origin SHA, clean-tree state, matching argus task, and last reload/publish outcome. `task_id` and `path` are mutually exclusive; omit both to target iris itself.
- **`iris_ls`** — list systems iris has reloaded/published recently (from the audit log).
- **`iris_validate_config`** — parse + cross-validate the resolved `.iris.toml` (+ `.iris.local.toml` overlay) with no side effects. Your edit→validate→fix loop when **authoring a config**.
- **`iris_set_local_config`** — write/merge `.iris.local.toml` (per-developer fields only, e.g. `dogfood_branch`). Refuses shared fields, validates per-field, writes atomically. Prefer this over hand-editing the local file.
- **`iris_reload`** — live-upgrade an iris-managed daemon (pull default branch, build, restart per `.iris.toml`). Omit `task_id`/`path` to reload iris itself.
- **`iris_publish`** — from a worktree, update the source repo's *current* branch to your HEAD, then rebuild+restart via `.iris.toml`. `reset=true` for hard reset; `push=true` also pushes (non-default branch). For the build-deploy-this-checkout loop, not for shipping a PR.

### Authoring `.iris.toml` / `.iris.local.toml`

When you need to **create, edit, or debug an iris config** (onboarding a repo to iris-managed reload, adding a dogfood/ship setup, or fixing a config `iris_validate_config`/`iris_reload` rejects), read **`config-authoring.md`** in this skill directory. It is the full schema reference: every field and which of the two files it belongs in, the `[build]`/`[restart]`/hook blocks, the six restart mechanisms and the `exit_code`-is-self-only rule, the overlay/merge semantics, the validate→fix authoring loop, and worked example configs. The 30-second version:

- `.iris.toml` (checked in, project-wide) declares **how to build + restart** the daemon: `schema_version = 1`, optional `default_branch`, a required `[build] command = [...]` (argv, no shell), and a required `[restart] mechanism = "..."`.
- `.iris.local.toml` (gitignored, per-developer) overlays **machine-specific** fields only — `dogfood_branch`, `ship_ci_timeout_seconds`. Write it via `iris_set_local_config`, not by hand.
- Validate every edit with `iris_validate_config`; it has **no side effects** and returns per-field errors with remediation hints.

## 5. When to use what

- **Done with the task, want it merged and cleaned up in one shot** → `iris_complete_task`.
- **Want a PR to live for review (not auto-merge)** → `iris_push` then `iris_gh_pr_create`. Mark ready later with `iris_gh_pr_ready`.
- **Merge straight to the default branch, no PR** → `iris_merge_to_master` (preview first with `dry_run: true` if unsure it's clean).
- **Merge a whole branch/tag/SHA into a long-lived integration/staging branch (not the default branch)** → `iris_merge_to_branch` (preview first with `dry_run: true`).
- **"Is the PR ready?"** → poll `iris_gh_pr_view`; merge with `iris_gh_pr_merge` only once checks are green.
- **Land a fix on a release/other branch** → `iris_branch_create` + `iris_cherry_pick` (or `iris_checkout` first), then `iris_push(branch=...)` naming that branch.
- **Source repo is wedged mid-operation** → `iris_checkout(force=true)`.
- **Just inspecting local state** → plain `Bash` git in your worktree. Don't call iris for `git status`/`git diff`/`git log`.

## 6. Common Bash mistakes (and the iris tool to use instead)

These `Bash` calls will fail or do the wrong thing inside the sandbox because they target host state outside your worktree:

| You're about to run… | Why it fails here | Use instead |
| --- | --- | --- |
| `git push` / `git push <remote> <source>:<dest>` | host credentials or network needed | `iris_push` for task branches, `iris_push_ref` for explicit refs |
| `gh pr create` / `gh pr merge` / `gh pr view` / `gh pr comment` | host `gh` auth lives outside the sandbox | `iris_gh_pr_create` / `iris_gh_pr_merge` / `iris_gh_pr_view` / `iris_gh_pr_comment` |
| `git checkout master && git merge argus/…` | the default branch + canonical repo aren't your worktree's to move | `iris_merge_to_master` |
| `git tag -a vX <commit>` and push that tag | tagging and push target `origin` | `iris_tag(target=<commit>)` |
| `git push origin :old-branch` | remote-branch delete needs `origin` | `iris_branch_delete_remote` |
| editing the *source repo's* checkout directly | it's not mounted in your sandbox | `iris_checkout` / `iris_branch_create` / `iris_cherry_pick` |

What is **fine** as plain `Bash` in your worktree: `git status`, `git diff`, `git log`, `git add`, `git commit`, `git branch`, `git switch -c argus/...`, building/running tests locally.

## 7. Composition with sibling plugins

- **hera** (`mcp__argus__hera_*`) — multi-agent orchestration. An orchestrator fans work out to worker sessions, each in its own worktree. The seam: a worker does the coding and local commits, then uses **iris** to push / open a PR / merge its branch back to the canonical repo. hera coordinates *who does what*; iris performs the *host-side landing*.
- **plannotator-argus** (`mcp__argus__plannotator_*`) — the review UI. Use it to get a PR or working-tree reviewed (`plannotator_review`) before you ship. Typical order: finish work → `plannotator_review` → address feedback → `iris_push` / `iris_gh_pr_create`.
- **argus core** (`mcp__argus__task_*`) — task lifecycle. `task_complete` marks an argus task done but does **not** touch git. `iris_complete_task` is the superset that also merges, pushes, deletes the remote branch, and archives. If you only need git landing without argus bookkeeping, use the individual iris ship verbs; if you want the whole thing finished, use `iris_complete_task` (it calls into argus to mark complete for you).

## 8. Worked workflows

### A. Ship a finished task (PR-gated merge)

```
iris_run_build(task_id)                       # confirm it compiles on the host
iris_push(task_id)                            # push argus/<task> to origin
iris_gh_pr_create(task_id, title="…")         # open the PR -> {number, url}
# poll until checks are green:
iris_gh_pr_view(task_id, pr_number=N)         # inspect statusCheckRollup / mergeable
iris_gh_pr_merge(task_id, pr_number=N, strategy="squash")
iris_branch_delete_remote(task_id, branch="argus/<task>")   # tidy origin
```

Or collapse the merge+push+delete+complete+archive tail into one call once the PR is green (or if you're merging without a PR):

```
iris_complete_task(task_id)
```

### B. Open a PR for review, then mark it ready

```
iris_push(task_id)
iris_gh_pr_create(task_id, title="…", draft=true)   # draft while review happens
# … reviewers comment; you push more commits via iris_push …
iris_gh_pr_ready(task_id, pr_number=N)               # take it out of draft
```

### C. Push to an upstream so CI runs (origin is your fork)

When `origin` is your fork but you have write access to the canonical upstream, a cross-fork PR won't run CI. Push the branch to the upstream and open a same-repo PR there:

```
iris_push(task_id, remote="upstream")                 # branch lands on the upstream (must be a configured remote)
iris_gh_pr_create(task_id, title="…", base_repo="drn/argus")   # same-repo PR on the upstream -> CI runs
```

`base_repo` only selects the target **repo**. If that repo's PR should also land on a non-default branch (e.g. a long-lived integration branch rather than `main`), add `base`:

```
iris_gh_pr_create(task_id, title="…", base_repo="drn/argus", base="integration/big-feature")
```

### D. Cherry-pick a hotfix onto a release branch

```
iris_branch_create(task_id, name="hotfix/x", base_ref="origin/release-1.2")
iris_cherry_pick(task_id, commit="<sha>", target_branch="hotfix/x")
iris_push(task_id, branch="hotfix/x")                                   # then open a PR if desired
```

If the source repo is stuck mid-merge from a prior failure, recover first:

```
iris_checkout(task_id, branch="master", force=true)  # abort in-progress op + discard
```

## 9. Gotchas

- **`task_id` is required** for every ship/PR/branch verb — it's how iris finds the source repo. You cannot pass a path. (Only the self-management verbs `status`/`ls`/`validate_config`/`reload`/`publish` may omit it to target iris itself.)
- **Branches must be `argus/`-prefixed** for merge/push, and iris refuses to move or delete the default branch.
- **iris never deletes your worktree or task branch** on merge — that's factual, not a bug. Use `iris_branch_delete_remote` + let argus archive, or `iris_complete_task` for the full cleanup.
- **A `task_id` from another argus project acts on that project's repo.** That's how a coordinator merges a worker's PRs elsewhere, but PR numbers repeat across repos. Every response names the repo it resolved (`repo: {name, path}` in JSON, or a trailing `repo:` line on errors), so check it. On `iris_gh_pr_merge` and `iris_gh_pr_close`, also pass `expected_repo="owner/name"`: iris then refuses, changing nothing, if the PR belongs to a different repo. Both verbs return `pr_url` and `pr_title` too.
- **`iris_gh_pr_merge` doesn't pre-check CI** — poll `iris_gh_pr_view` first.
- Results are structured JSON; on failure you get a structured error (often with captured git/gh output), not a thrown exception — read it.
