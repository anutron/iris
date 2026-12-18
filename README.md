# iris

An argus plugin that performs allowlisted host-side operations on behalf of sandboxed agents.

Named for Ἶρις, Hera's personal messenger and goddess of the rainbow — the visible bridge between worlds. Iris is the typed bridge between an argus sandbox and the host shell: an agent inside a worktree calls `iris:merge_to_master(task_id=...)` and iris performs the merge in the canonical source repo, then returns the structured result.

Greek-pantheon naming continues from [argus](https://github.com/drn/argus) and [hera](https://github.com/anutron/hera).

## Status

Iris exposes host-side git/gh operations (`merge_to_master`, `merge_to_branch`, `push`, `push_ref`, `gh_pr_*`, `branch_*`, `cherry_pick`, `checkout`, `fetch`, `tag`, `complete_task`), build and check runners (`run_build`, `run_checks`, polled with `run_result` when they outlast a call), daemon self-management (`reload`, `publish`, `validate_config`, `ls`, `status`), and the dogfood/ship workflow (`dogfood_deploy`, `set_dogfood`, `ship_feature`, `set_local_config`). Base specs live under [`openspec/specs/`](./openspec/specs/).

GitHub Actions runs `make test` on pull requests and pushes to main. Run the same race-enabled Go suite locally with that command.

Read [`SKETCH.md`](./SKETCH.md) for the full design context. In-flight work lives in the active change folders under [`openspec/changes/`](./openspec/changes/).

## What iris is NOT

- Not a remote shell. No generic command-passthrough verb. Ever.
- Not a worktree-cleanup daemon. Argus owns lifecycle; iris performs the privileged ops cleanup needs.
- Not a CI runner. `iris:run_build` and `iris:run_checks` invoke a single repo-defined local script on demand (`script/iris-build`, `script/iris-check <check> [args...]`) in the task's worktree on the host. They let an agent build or run tests/lint without leaving the sandbox — but there are no triggers, no matrix, no parallelism, and no merge gating. They are a convenience, not a substitute for GitHub Actions; CI remains authoritative.
- Not a credential manager. Reuses `~/.ssh`, `~/.gitconfig`, `gh auth` as-is.

## Install

```bash
./setup.sh
```

The installer is idempotent. It builds the binary, copies it to `~/bin/iris`, creates `~/.iris/` (mode 0700), mints a scope token via `argus token mint --scope iris`, and bootstraps the `com.anutron.iris` LaunchAgent.

Uninstall the LaunchAgent only:

```bash
./setup.sh --uninstall-launchagent
```

## Agent-facing discoverability

A Claude session spawned inside an argus worktree sees only the `mcp__argus__iris_*` tool names and their one-line descriptions. To teach it what iris is, when to use it instead of plain `Bash`, how it composes with sibling plugins, and the intended workflows, iris ships two installable, runtime-gated assets:

- `claude/skills/iris/SKILL.md` — the agent-facing skill (the primary surface). Its frontmatter gates on being inside an argus sandbox, so the model only reaches for it there.
- `claude/snippets/iris.md` — an optional always-in-context orientation fragment for users who want a short reminder loaded every turn.

Install them with the dedicated script (also offered as the final Y/n step of `./setup.sh`):

```bash
./install-claude-skills.sh        # prompts Y/n for the skill, then for the snippet
./install-claude-skills.sh --yes  # accept both non-interactively
```

It prompts separately to (1) symlink the skill into `~/.claude/skills/iris` (idempotent — an existing correct symlink is left alone, any other pre-existing path is reported and not clobbered) and (2) append the snippet into `~/.claude/CLAUDE.md` between `# BEGIN IRIS (argus)` / `# END IRIS (argus)` markers (replaced in place on re-run; declining prints the snippet path). Both assets self-gate on `ARGUS_TASK_ID` or a cwd under `~/.argus/worktrees/`, so they stay inert outside an argus sandbox.

Undo with:

```bash
./uninstall-claude-skills.sh      # prompts Y/n to remove the symlink, then the snippet block
```

The skill symlink is only removed if it points at this repo. The snippet keeps `tags` / `audience` frontmatter so it also slots into a snippet-compilation pipeline; the installer strips that frontmatter before appending to `CLAUDE.md`. Shared logic lives in `claude/lib-claude-assets.sh`; `bash claude/install_test.sh` exercises install + uninstall against a throwaway `HOME`.

## CLI

```
iris start --foreground            Run the daemon (called by the LaunchAgent).
iris stop                          SIGTERM to the running daemon.
iris status                        Daemon health (no args) OR self-mgmt status (with target).
iris merge-to-master <task-id>     Merge an argus task's branch into the source repo's default branch (--dry-run previews).
iris merge-to-branch <task-id> <target-branch> <source-ref>
                                   Merge an arbitrary source-ref into an arbitrary long-lived target-branch and push, via a scratch worktree that never disturbs the source repo's checkout (--no-ff, -m, --dry-run). Refuses the default/protected branch as target.
iris push <task-id>                Push the task's branch tip, or --branch's, to origin (host-side; --force-with-lease, --remote <name>). Failures classify as [timeout]/[auth_failure]/[network_failure]/[other_failure].
iris push-ref <task-id> --source <ref-or-sha> --destination <full-ref>
                                   Push an exact source to a remote branch or tag, including the default branch. Supports --remote, --force-with-lease, and --expected-sha.
iris gh-pr-create <task-id> -t T   Create a GitHub PR via gh CLI (--title required; --body, --draft, --head, --base-repo <owner/repo>, --base <branch>).
iris gh-pr-merge <task-id> -p N    Merge a GitHub PR via gh CLI (--strategy squash|merge|rebase).
iris gh-pr-view <task-id> -p N     Read a GitHub PR's state via gh CLI (--json state/checks/reviews/...).
iris gh-pr-ready <task-id> -p N    Mark a draft PR as ready for review via gh CLI (idempotent).
iris gh-pr-comment <task-id> -p N --body B   Post a comment to a GitHub PR via gh CLI.
iris gh-pr-close <task-id> -p N    Close a GitHub PR without merging (--delete-branch optional).
iris run-build <task-id>           Run the worktree's build (script/iris-build or make build [target]).
iris run-checks <task-id> <check> [--arg <path>]...  Run a repo-defined check in the worktree (script/iris-check <check> [args...]; script-only).
iris complete-task <task-id>       Composite ship-it: merge + push default + delete remote branch + mark complete + archive.
iris fetch <task-id>               Run `git fetch origin` in the source repo; returns refs whose tracking SHAs changed. Same failure classification as `push`.
iris branch-delete-remote <task-id> --branch <name>
                                   Delete a remote branch on origin (refuses the default branch).
iris branch-create <task-id> <name> <base-ref>
                                   Create a branch in the source repo from an arbitrary ref (e.g. origin/master). Does NOT change the current checkout.
iris cherry-pick <task-id> <commit> <target-branch>
                                   Checkout target-branch and apply commit; aborts cleanly on conflict. Refuses default branch as target.
iris checkout <task-id> <branch> [--force]
                                   Switch the source repo to a branch. --force aborts in-progress merge/cherry-pick/rebase and discards uncommitted changes first (recovery path).
iris tag <task-id> --tag <name> [--message "..."] [--target <ref-or-sha>]
                                   Create and push an annotated tag at the chosen commit. Defaults to origin/<default-branch>.
iris dogfood-deploy --ref <ref> [--compose] [--task <id>]
                                   Build/restart on dogfood, wait for readiness, and leave dogfood checked out. Requires its lease.
iris set-dogfood --sha <sha> --manifest <path|json> [--task <id>]
                                   Hard-reset .iris.toml's dogfood_branch to <sha>, record the manifest, then rebuild + restart. Refuses repos without dogfood_branch.
iris ship-feature --branch <name> --via pr|pr-auto [--title T] [--body B] [--merge-method squash|merge|rebase]
                                   Ship a feature branch to origin's default branch via a GitHub PR. pr-auto also waits for CI, approves, merges, fetches, and re-composes the dogfood branch.
iris reload [target]               Live-upgrade an iris-managed daemon via .iris.toml (--no-pull, --timeout).
iris validate-config [target]      Parse + cross-validate a .iris.toml; no side effects.
iris set-local-config <task-id> --field k=v [--delete k]
                                   Write/merge per-developer fields into .iris.local.toml at the source repo root.
iris ls                            List managed systems iris has reloaded (--limit, --since).
```

Direct invocation bypasses argus + MCP and calls the same Go function the MCP handler does — useful when debugging.

Host commands append the user's Go install directory to PATH. Cold calls immediately use exported GOBIN, otherwise the first exported GOPATH entry's `bin`, otherwise `$HOME/go/bin`. Background discovery starts at daemon startup and refines later calls using `go env GOBIN`, otherwise the first `go env GOPATH` entry's `bin`. Calls never wait for discovery. This applies to builds, checks, restart commands, hooks, git/gh, and secret helpers, including direct executable lookup and child processes. Existing PATH entries retain precedence. Discovery is bounded and cached by environment settings; persisted `go env -w` changes take effect in a new iris process. Export GOBIN/GOPATH if a custom directory must be available on the very first call.

### Pushing to an upstream so CI runs

When `origin` is your fork (e.g. `anutron/argus`) but you have write access to the canonical upstream (`drn/argus`), GitHub will not run CI on a cross-fork PR. The CI-gated motion is to push the branch **to the upstream** and open a **same-repo PR there**:

```
iris push <task-id> --remote upstream
iris gh-pr-create <task-id> --title "..." --base-repo drn/argus
```

- `--remote` targets any **configured** remote (a name, never a URL — iris validates it exists and never adds remotes). Defaults to `origin`.
- `--base-repo` opens a same-repo PR on that `owner/repo` and **bypasses fork auto-detection** (the head is not fork-qualified; the branch must already exist there). Without it, `iris:gh_pr_create` opens a same-repo PR on origin, or — when origin is a fork — a cross-fork PR into the upstream parent (which won't run CI).
- `--base <branch>` independently selects the target **branch** (e.g. a long-lived integration branch) within whichever repo `--base-repo`/fork-detection/origin selected. Omit it and each mode's existing default branch applies unchanged.

`iris push`, `iris push-ref`, and `iris fetch` use iris's `git_transfer_timeout_seconds` deadline per Git network operation (default 300s, configurable in `.iris.toml`). Verify remote state after a `[timeout]` before retrying. Fix credentials or connectivity for `[auth_failure]` or `[network_failure]`. Git rejections such as non-fast-forward are `[other_failure]`.

The MCP tools `iris_push`, `iris_push_ref`, and `iris_fetch` wait up to `wait_seconds` (default 20, max 25), then return a `{run_id, status}` handle if still in progress. Status is `queued` before acquiring the source-repo lock and `running` afterward. Poll `iris_run_result(run_id)` for the final payload or classified error. Identical in-progress requests join the same run. Iris retains results in memory for one hour after completion. If a run ID is unknown, verify remote state before retrying.

### Publishing an exact release commit

```bash
iris tag <task-id> --tag v1.63.0 --target 82f5aab03
iris push-ref <task-id> --source 'v1.63.0^{commit}' --destination refs/heads/production
```

`iris_push_ref` takes `source` and `destination` plus an optional configured remote name, which defaults to `origin`. It uses Git's ordinary fast-forward checks for branch updates. To opt into a rewrite, pass `force_with_lease=true`. Use `expected_sha` to pin the current remote object ID, or omit it to use the observed `before_sha`. The result includes the push endpoint's `before_sha` and `after_sha`. An empty SHA means the ref was absent. For a remote with multiple push URLs, the result also lists each endpoint's observations in configured order, and a leased push requires a common before SHA.

Check results returned inline or through `iris_run_result` keep `{command, exit_code, output}`. For output over 64 KiB, `output` is a UTF-8-safe tail; `output_truncated`, `output_bytes`, and `log_path` identify the truncation and full log. Large RSpec logs also include recognized summary counts and a failure excerpt capped at 16 KiB (`failure_section_truncated` indicates shortening). Exit code is authoritative. Non-zero exits remain MCP errors; large failures add a second JSON content block containing the result metadata. Small success and failure responses are unchanged. Timeouts preserve output under the same policy, with exit code -1.

Full check logs are stored byte-for-byte with private permissions under the host user cache's `iris/check-logs/` directory (on macOS, `~/Library/Caches/iris/check-logs/`). They survive run-result expiry and daemon restarts, and require manual deletion. The returned host path may be outside an agent's sandbox. Failure to save the full log returns an explicit error. All encoded callback responses are capped at 1 MiB; oversized responses from other tools return a clear MCP size error before Argus's 4 MiB proxy limit can truncate the JSON.

### 1Password service-account bootstrap for project commands

When a source repo's `.iris.local.toml` configures `[secrets.op]`, iris resolves `bootstrap_source` and exports it under `bootstrap_target` into every command it runs for that repo: the `[build]` command, the `exec` restart command, `run_checks`, `run_build`, and the `[pre_flight]`, `[verify]`, `[deploy]` and `[post_merge]` hooks. An `op` call anywhere beneath those commands (a project script, a dev server, a tool it spawns) then authenticates as the service account instead of popping the 1Password "Allow … to get CLI access" dialog. That dialog times out when nobody is at the machine.

```toml
[secrets.op]
bootstrap_source = "keychain://op-service-account"
bootstrap_target = "OP_SERVICE_ACCOUNT_TOKEN"
```

The token goes only into those child processes. It is never set on iris itself and never logged. An explicit value wins: if `[secrets.env]` maps the same variable, or `[build].env` sets it for the build, iris leaves that value alone. If the bootstrap fails to resolve, the variable stays unset, iris logs a warning naming the variable and source, and the command still runs.

### Unattended GitHub push and fetch

To opt a source repo into HTTPS token authentication, set this top-level line in its gitignored `.iris.local.toml` (before any table headers):

```toml
git_auth_token_source = "op://claude/shell-env/GH_PUSH_TOKEN"
```

This uses the existing `[secrets.op]` service-account bootstrap. That bootstrap must already be configured for the repo and available to the iris daemon; the token itself stays in 1Password. For example, a daemon with an exported service-account credential can use descriptor-only bootstrap settings:

```toml
[secrets.op]
bootstrap_source = "env://OP_SERVICE_ACCOUNT_TOKEN"
bootstrap_target = "OP_SERVICE_ACCOUNT_TOKEN"
```

Iris resolves the token at runtime and supplies it only to the Git subprocess environment and credential helper. Push and fetch use HTTPS for the same GitHub repository as the selected named remote (`origin` by default), without changing the stored remote. Inherited credential helpers, terminal prompts and askpass prompts are disabled for these commands. Missing or rejected tokens return `[auth_failure]`. Captured output redacts credentials. Malformed or unreadable auth config also fails closed. Empty or unset `git_auth_token_source` disables the opt-in. It applies to `iris_push`, `iris_push_ref`, `iris_fetch`, and their CLI counterparts.

A classic PAT with `repo` and `workflow` scopes can span the different owners `anutron` and `drn`; a fine-grained token is limited to one resource owner. The tradeoff is broader repository access for a classic token ([GitHub token documentation](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens)). Keep it in the service-account-accessible 1Password item, choose an expiry, and rotate it there. Iris does not alter global git, SSH or 1Password configuration.

The existing resolver caches successful resolutions for the daemon's lifetime. Restart iris after rotating the token so it resolves the new value.

## Signed builds and the Keychain prompt

`make build` (what `.iris.toml` runs) signs `bin/iris` via `scripts/build-signed.sh` with the existing self-signed `Argus Code Signing` identity and the stable identifier `com.anutron.iris`. Keychain "Always Allow" grants are bound to the code signature, and a plain `go build` is ad-hoc signed with a new hash every time, so without this every self-reload would re-prompt for the `keychain://` bootstrap secret.

- **First signed build:** the first time the signed binary reads the Keychain item it prompts once. Click **Always Allow**. Later rebuilds keep the same designated requirement, so it should never prompt again.
- **Failure is safe:** the build signs a temp file and renames it over `bin/iris` only on success. A locked keychain, a codesign failure or a timeout exits non-zero with a clear message and leaves the existing binary untouched.
- **Escape hatches:** `IRIS_SKIP_SIGN=1 make build` builds unsigned. If `codesign` is not installed (Linux CI) signing is skipped automatically; if the identity is missing you get a warning and an ad-hoc build.
- **Tuning:** `IRIS_SIGN_IDENTITY`, `IRIS_SIGN_IDENTIFIER`, `IRIS_SIGN_TIMEOUT` and `IRIS_CODESIGN_TIMEOUT` override the defaults.

## Self-management

Iris can live-upgrade any daemon it is asked to manage (including itself) via four verbs that share a declarative convention.

### The `.iris.toml` convention

Place a `.iris.toml` at the source repo root. The minimum useful file is six lines:

```toml
schema_version = 1
default_branch = "main"

[build]
command = ["make", "build"]

[restart]
mechanism = "exit_code"
```

Required:

- `schema_version = 1` — iris refuses files with a missing or unknown version.
- `[build] command = [...]` — argv list (no shell), run in the source repo root by default.
- `[restart] mechanism = "..."` — one of `exit_code`, `launchagent`, `launchdaemon`, `signal`, `exec`, `none`.

Optional:

- `default_branch = "main"` — overrides `git symbolic-ref refs/remotes/origin/HEAD`.
- `dogfood_branch = "dev"` — opts the developer into `iris:set_dogfood` / `iris:ship_feature`. Unset = both verbs refuse. Must be a valid git branch name and must differ from `default_branch` (the origin-first model keeps the default branch read-only, so the dogfood branch needs a distinct ref to reset). **Lives in `.iris.local.toml`, not `.iris.toml`** — see "Local vs shared config" below.
- `[dogfood.compose.regenerate]` — optional generated file paths and shell command for [recovering dogfood compose conflicts](#irisdogfood_deploy).
- `ship_ci_timeout_seconds = 600` — how long `iris:ship_feature`'s `pr-auto` mode waits for the PR's CI checks before giving up. Defaults to 600; must be non-negative. **Lives in `.iris.local.toml`.**
- `git_transfer_timeout_seconds = 300` — how long `iris:push`/`iris:fetch` let a single `git push`/`git fetch` run under iris's own deadline before giving up, independent of the caller's request timeout. Defaults to 300; must be non-negative.
- `[build] timeout_seconds`, `working_directory`, `env` — knobs for the build step.
- `[pre_flight] command = [...]` — runs after iris's built-in pre-flight refusals, before pull. Non-zero exit aborts.
- `[verify] command = [...]` — runs after restart (cross-reload only). Non-zero exit reports failure but does NOT roll back.
- `[deploy]` — optional before/after hooks with automatic rollback around the build+restart of `iris:reload`, `iris:publish` and `iris:set_dogfood`/`iris:dogfood_deploy`. See "Deploy hooks and rollback" below.
- `[post_merge] command = [...]` — runs after a successful `iris:merge_to_master` (or the merge step of `iris:complete_task`). Same `HookBlock` shape as `[pre_flight]` / `[verify]`: optional `working_directory` (relative to the source repo) and `timeout_seconds` (default 60). Iris exports `IRIS_TASK_ID`, `IRIS_TASK_BRANCH`, `IRIS_SOURCE_REPO`, `IRIS_DEFAULT_BRANCH`, `IRIS_MERGE_SHA` to the command's environment. Non-zero exit and timeouts are captured into the result but do NOT roll back the merge (the hook is informational).

### Deploy hooks and rollback

```toml
[deploy]
pre = ["scripts/deploy-takk-board.sh", "backup", "--yes"]        # before [build]; non-zero aborts, nothing changed
post = ["scripts/deploy-takk-board.sh", "verify"]                # after [restart]; non-zero = failed deploy
rollback = ["scripts/deploy-takk-board.sh", "rollback", "--yes"] # only when post fails (or build/restart fails after pre succeeded)
timeout_seconds = 300                                            # per hook, optional (default 300)
```

All keys are optional; with no `[deploy]` hook declared, deploys behave exactly as before. Commands are argv arrays (no shell) run with the checkout being deployed as the working directory (the repo root at the SHA being built).

Every hook gets `IRIS_DEPLOY_DIR` (absolute, writable, created per deploy under `~/.iris/deploys/<id>/` and never deleted by iris), `IRIS_DEPLOY_ID` and `IRIS_DEPLOY_SHA`, so `pre` can write a backup into the directory and `rollback` can restore it.

- `pre` failure aborts before the build; nothing is rolled back because nothing changed.
- `post` runs right after the restart (before the separate `[verify]` hook). If it fails, `rollback` runs once in the same checkout and the deploy **still reports failure** (the error says it was rolled back).
- Build or restart failure after `pre` also runs `rollback`.
- A failing `rollback` is not retried; the error says `ROLLBACK ALSO FAILED` and names the deploy directory.
- `rollback` is responsible for restoring the service (e.g. restoring data and restarting the launchagent); iris only runs it.
- Self-reload (iris's own `exit_code` restart) cannot run `post` because the restart happens after the response is flushed; it is skipped with a warning.

The tool result carries a `deploy` object: `id`, `dir`, `sha`, `status` (`ok`, `pre_failed`, `failed`, `rolled_back`, `rollback_failed`) and, per hook (`pre`, `post`, `rollback`), `status` (`ok`/`failed`/`skipped`), `exit_code`, `duration_ms` and the last 20 lines of `output`. Every hook run is also logged and stored in the audit entry. `iris_validate_config` checks the table.

### Restart mechanisms

- **`exit_code`** — self-only. Iris exits with `code` (default 75 = `EX_TEMPFAIL`) so the LaunchAgent's `KeepAlive: SuccessfulExit=false` respawns from the new binary.
- **`launchagent`** — requires `label`. Runs `launchctl kickstart -k gui/<uid>/<label>`.
- **`launchdaemon`** — requires `label`. Runs `launchctl kickstart -k system/<label>`. Warns if iris is not root.
- **`signal`** — requires `pid_file` and `signal` (e.g. `SIGTERM`, `SIGHUP`). Reads the PID, sends the signal.
- **`exec`** — requires `command = [...]`. Argv list, no shell. The long-tail escape hatch.
- **`none`** — does nothing for restart. For build-is-deployment workflows.

### The five verbs

- **`iris:reload`** — Pre-flight refusals (clean tree, on default or configured dogfood branch, parsed `.iris.toml`, allowlist for cross-reload), per-source-repo lock, optional `[pre_flight]`, `git fetch && git merge --ff-only`, build, restart, optional `[verify]`. Returns a structured result and appends one line to the audit log.
- **`iris:publish`** — From an argus worktree, update the source repo's currently-checked-out branch to the worktree's HEAD, then rebuild and restart via the same `.iris.toml`. Default is ff-only; pass `--reset` for a hard reset (atomic ref + working tree). `--push` also pushes the target branch to origin (refuses the default branch, same as `iris:push`). v1.2 constraint: the target branch must equal the source repo's current branch.
- **`iris:validate_config`** — Parse and cross-validate without any side effects (no pull, build, restart, audit). Used by CI and by Claude when authoring a config.
- **`iris:ls`** — Reads the audit log and projects managed systems iris has touched recently (reloads and publishes both appear).
- **`iris:status`** — For one managed system: the resolved `.iris.toml`, current HEAD, default branch, origin SHA, working-tree-clean state, and the most recent reload/publish outcome.

Publish and reload continue independently of caller cancellation once the locked host mutation sequence starts. Builds, restart commands, hooks, and git steps retain Iris-owned timeouts. Deploy, set_dogfood and reload return a `{run_id, status}` handle after `wait_seconds` (default 20, clamped to 0–25); poll `iris_run_result` until it returns the final result. Identical active requests join the same run. Self-reloading iris destroys these in-memory handles: its result reports `restart_pending` and readiness must be checked externally. For operations without run handles, use `iris_status` for the target and inspect `last_reload`: match its `caller`, `timestamp`, and `post_pull_sha` to your operation. `restart_attempted` means restart dispatch was entered; `restart_succeeded` means it returned successfully. These flags describe dispatch, including a configured no-op, rather than service health; reload verification failures retain a successful restart flag, and self-reload still uses `restart_pending` for its scheduled exit. Historical audit records lack these flags and decode as false. While an operation is running, status can still show the previous terminal result; an old result does not confirm completion. The append-only history is at `~/.iris/reload-history.jsonl` (best-effort; write errors are logged). This survives a caller disconnect, but not termination of the Iris process itself.

### Audit log

Every reload (success and failure) appends one JSON line to `~/.iris/reload-history.jsonl`. The file is append-only and operator-rotated; iris does not rotate it.

### Self-vs-cross detection

Iris compares the resolved target source repo against `os.Executable()`'s canonical git root. If they match, the reload is self-managed (only `exit_code` is legal as restart mechanism). Otherwise it is a cross-reload (any mechanism except `exit_code` is legal).

### Why self-reload only works via MCP

The `exit_code` mechanism respawns the process that exited. When `iris reload` runs from a terminal targeting iris itself, the CLI is the process that exits – so the LaunchAgent respawns the short-lived CLI, not the daemon, and the daemon keeps running the old binary. When the same verb runs through MCP, `verbs.Reload` executes inside the daemon process, so the daemon's exit is what triggers the LaunchAgent's respawn from the new binary. Iris refuses CLI self-reload up front rather than silently no-op'ing the daemon. Use one of:

- invoke `iris_reload` via MCP from a Claude session (primary path)
- `iris reload <other-iris-managed-project>` for cross-target reloads
- From the Iris checkout, run `./scripts/host-rollout.sh "$PWD"` to fast-forward main, install the signed build, and restart the Iris LaunchAgent. The script checks for a new running Iris PID and prints PASS or FAIL with the UTC-timestamped log path under `~/.sketch/logs/`.

### Iris's own `.iris.toml`

Iris ships its own `.iris.toml` at the repo root. Self-reloads run `make install-dev` after pulling main. That builds and signs the LaunchAgent binary at `bin/iris` and refreshes the CLI at `~/bin/iris` before the daemon restarts.

### Local vs shared config

iris reads two TOML files at the source repo root:

- `.iris.toml` — **checked in, project-wide**. Identical for every developer. The build command, restart mechanism, hook blocks, and default branch live here.
- `.iris.local.toml` — **gitignored, per-developer**. Optional overlay where personal-workflow fields live. Local values override shared values for the same field.

Field taxonomy:

| Field | File | Why |
|---|---|---|
| `schema_version` | `.iris.toml` | Schema invariant; every developer must agree on it. |
| `default_branch` | `.iris.toml` | A property of the repo, not the developer. |
| `[build]` | `.iris.toml` | The repo defines how it builds. |
| `[restart]` | `.iris.toml` | The repo defines how the daemon restarts. |
| `[pre_flight]` | `.iris.toml` | Project-wide pre-pull guard. |
| `[verify]` | `.iris.toml` | Project-wide post-restart check. |
| `[post_merge]` | `.iris.toml` | Project-wide post-merge hook. |
| `[deploy]` | `.iris.toml` | Project-wide backup/verify/rollback hooks around build+restart. |
| `[dogfood.compose.regenerate]` | `.iris.toml` | The project defines its generated outputs and how to rebuild them. |
| `git_transfer_timeout_seconds` | `.iris.toml` | A property of the repo/remote (size, network characteristics), not the developer — same for every developer and agent pushing/fetching. |
| `dogfood_branch` | `.iris.local.toml` | Each developer composes onto their own branch (or opts out entirely). |
| `ship_ci_timeout_seconds` | `.iris.local.toml` | Personal patience threshold for `ship_feature --via pr-auto`. |
| `git_auth_token_source` | `.iris.local.toml` | Opt-in secret descriptor for unattended GitHub HTTPS push/fetch. |

Migration: if your existing `.iris.toml` has `dogfood_branch` or `ship_ci_timeout_seconds`, move those lines to `.iris.local.toml` at the repo root. iris still reads them from the shared file with a warning, so nothing breaks mid-flight, but the warning goes away once they live in the local file. `setup.sh` adds `.iris.local.toml` to your `.gitignore` and offers to scaffold a starter file.

See [`openspec/changes/add-iris-local-toml-overlay/design.md`](./openspec/changes/add-iris-local-toml-overlay/design.md) for the rationale (merge order, why warnings instead of errors, why the taxonomy is enforced).

## `iris:merge_to_master`

Merges an argus task's branch into the source repo's default branch under the per-source-repo lock. Refuses any branch not prefixed `argus/` and any merge of the default branch into itself.

Iris does NOT clean up after the merge: the task branch and the worktree remain. Call `iris:branch_delete_remote` to remove the remote branch and let argus archive the worktree, or use `iris:complete_task` for the full ship-it sequence (merge + push default + delete remote branch + mark complete + archive).

The structured result includes:

- `sha`, `default_branch`, `task_branch`, `source_repo`, `log` — the merge outcome.
- `task_branch_still_exists` — always `true` on success. Factual; iris does not delete the branch.
- `worktree_still_present` — always `true` on success. Factual; iris does not delete the worktree.
- `post_merge` — populated when `.iris.toml` declares a `[post_merge]` block and the merge was not a dry run. Shape: `{exit_code, stdout, stderr, duration_ms, error}`. `error` is non-empty when iris could not execute the hook (timeout, binary missing). A non-zero `exit_code` is captured but does NOT roll back the merge.
- `dry_run`, `would_succeed`, `files_changed`, `conflicts` — populated only when `dry_run: true`.

`--dry-run` previews the merge: iris runs `git merge --no-commit --no-ff <branch>` under the same lock, captures `files_changed` and `conflicts`, then `merge --abort` unconditionally. No commit, no `[post_merge]` hook. `sha` is empty; `would_succeed` reports whether the real merge would land cleanly.

## `iris:merge_to_branch`

Merges an arbitrary `source_ref` (branch, tag, or SHA) into an arbitrary long-lived, **non-default** `target_branch` and pushes it — for integration/staging branches that repeatedly absorb whole feature branches over their lifetime. Unlike `iris:merge_to_master`, the merge runs in a **scratch `git worktree add`** in a temp directory (removed on exit), so the source repo's currently checked-out branch and working tree are never touched. Neither `target_branch` nor `source_ref` is scoped to the `argus/` prefix `iris:merge_to_master` requires of its source — but merging into the default/protected branch itself is refused (that's what `iris:merge_to_master` is for).

```
iris merge-to-branch <task-id> integration/big-feature feature-x --no-ff
iris merge-to-branch <task-id> integration/big-feature v1.2.0-rc --dry-run
```

- If the target branch's local ref doesn't track `origin` (or is stale relative to it), iris resets the scratch worktree to `origin/<target_branch>` before merging, so the branch never tracking origin doesn't produce a rejected push. If `origin/<target_branch>` doesn't exist yet, iris merges from local state and the push creates it.
- A `.iris.toml` `[post_merge]` hook is read from **`target_branch`'s own tree** (post-merge, pre-cleanup) — not the source repo's untouched checkout — with env vars `IRIS_TASK_ID`, `IRIS_SOURCE_REPO`, `IRIS_TARGET_BRANCH`, `IRIS_SOURCE_REF`, `IRIS_MERGE_SHA`.
- `--dry-run` mirrors `iris:merge_to_master`'s preview: `git merge --no-commit --no-ff` in the scratch worktree, capture `files_changed`/`conflicts`, abort. No push, no hook.

## Dogfood and ship

The opt-in dogfood and ship verbs cover the recurring "run a composed dev build locally" and "land a finished feature" motions. Both refuse any repo whose `.iris.toml` does not declare `dogfood_branch`.

### Origin-first invariant

**The dogfood branch is never pushed.** It is a host-local composite, so every iris verb that pushes (`iris_push`, `iris_push_ref`, `iris_publish --push`, `iris_ship_feature`, `iris_merge_to_branch`, `iris_tag`, `iris_complete_task`) refuses it, and verbs that take a free-form commit also refuse commits only that branch holds. A different branch or tag made from a dogfood tip is not detected. Deleting a remote ref is still allowed.

The dogfood workflow keeps its mutable branch distinct from the default branch (`dogfood_branch != default_branch`). Use `iris_fetch` to refresh tracking refs. Use `iris_push_ref` when a release calls for an explicit update to a remote branch, including the default branch.

Use `iris_dogfood_deploy` for everyday deployments. Iris can merge with `--no-ff` onto the existing dogfood tip and recover conflicts in configured generated files.

### `iris:dogfood_deploy`

Claim the dogfood lease, then call `iris_dogfood_deploy(task_id, ref, compose=true)` to merge a reachable ref or commit onto the current dogfood tip and deploy it. For example, fetch first and deploy `ref="origin/main", compose=true` to add upstream changes while preserving unmerged work. Omit `compose` for an already composed descendant ref; `force=true` explicitly permits dropping commits. `lease_override=true` overrides only lease ownership and warns/notifies the holder.

The source lock spans composition, branch movement, build, restart and readiness. Unresolved conflicts abort before moving dogfood. The host remains on dogfood throughout build, restart and verification, and stays there afterward. Never perform a manual checkout-main → reload → checkout-dogfood sequence: a restart on main can build or serve the wrong assets. `iris_set_dogfood` also now leaves dogfood selected, and `iris_reload` accepts a dogfood checkout, checks its lease, and skips the default-branch pull with a warning. Projects without dogfood retain their default-branch reload behavior.

CLI: `iris dogfood-deploy --task <id> --ref origin/main --compose`. CLI operations remain synchronous and self-reload through the CLI is refused.

To recover conflicts in generated outputs, add this table to the shared `.iris.toml`. The exact paths and command below are for Sketch.

```toml
[dogfood.compose.regenerate]
paths = ["cli/guide_content_gen.go", "guides/skills.generated.json"]
command = "cd cli && go generate guide_content.go"
```

With `compose=true`, Iris reads the opt-in from the host checkout before merging. If every conflict is in a listed path, Iris seeds those files from the merge sides and runs the command with `/bin/sh` at the root of a disposable worktree, with a five-minute deadline. List exact repository-relative file paths. The command must write only those outputs and leave the Git index alone. Iris checks the outputs for conflict markers, stages them, and commits the merge. Other conflicts, command failures, or unexpected changes abort before the dogfood branch or manifest is updated.

After a command attempt, deploy results include `regeneration.command` and `regeneration.exit_code` when the process returns an exit code. A zero exit code describes the command. Iris can still reject the generated files during verification.

Declare service readiness in the shared `.iris.toml`:

```toml
[dogfood_ready]
ports = [3333, 3334, 3335]
health_urls = ["http://localhost:3333/health"]
timeout_seconds = 120
interval_seconds = 1
```

Ports must be in 1–65535 and URLs must use HTTP(S) with a host and no credentials. Timing values default to 120 seconds and 1 second; interval_seconds also accepts fractions. All configured checks must pass in the same polling pass: TCP connects to localhost and health requests return 2xx (redirects are not followed). A timeout fails with expected versus found checks and the latest evidence, without rolling back the deployed tree. `iris_validate_config` validates this shared section; per-developer overlays cannot override it.

Results include a `dogfood_lease` snapshot (including `holder.expires_at` when available), `new_sha` and `reload.built_commit`, `reload.served_commit`, `reload.readiness` and warnings. A served commit means that commit was built/restarted and the configured probes passed; TCP/HTTP probes do not independently attest process identity. With no readiness configuration, readiness is `unconfigured`, served_commit is absent, and a warning says runtime readiness is unverified. Self-reload reports `restart_pending` and pending readiness because exiting Iris cannot verify its own replacement. Pollable runs live only in memory and disappear on Iris restart.

### `iris:set_dogfood`

Lower-level verb: prefer [`iris:dogfood_deploy`](#irisdogfood_deploy) (one-step claim-gated deploy, `compose=true` to merge onto the current dogfood tip) unless you already composed a finished SHA and manifest. Atomically points the configured `dogfood_branch` at a worker-supplied SHA, persists a structured manifest, then runs the same build/restart machinery as `iris:reload` (with `--no-pull`, since the SHA is already composed).

Inputs:

- `task_id` (optional) — standard resolution; omit for iris-on-iris.
- `sha` (required) — a full commit SHA reachable in the source repo.
- `force` (optional, default `false`) — override the commit-dropping ancestry refusal described below: deploy a `sha` that is not a descendant of the current dogfood SHA anyway, with a warning.
- `manifest` (required) — what composes the SHA:

```json
{
  "base":    { "ref": "main", "sha": "abc123..." },
  "layered": [ { "name": "F2", "sha": "...", "applied": "cherry-pick" } ],
  "note":    "optional free-text from the agent"
}
```

`applied` is descriptive only — iris does not validate it. Iris stamps a `recorded_at` ISO-8601 timestamp at write time.

Behavior and safety:

- The manifest is written **before** the branch reset (durable-first). If the write fails, no git mutation occurs; if the reset then fails, the manifest is "ahead" of the branch and `iris:status` reports the drift.
- **Ancestry safety:** when the dogfood branch already exists, iris refuses a `sha` that is not a descendant of the current dogfood SHA (`previous_sha`) — deploying it would silently drop every commit reachable from `previous_sha` but not `sha`. The error names the dropped-commit count and `previous_sha`. Pass `force=true` to deploy anyway; the result then carries a prominent warning naming the same count and SHA.
- The branch is created if it does not yet exist (`previous_sha: ""`). Otherwise it is force-moved — via `git branch -f` when the dogfood branch is not checked out in any worktree, or via `git reset --hard` in the source host checkout when it **is** checked out; a dogfood branch checked out in another worktree is refused (git refuses to `branch -f` a branch that's currently checked out; this worktree-guard keeps the ref, HEAD, index, and tree in agreement on a live dogfood host instead of erroring).
- iris does NOT validate that `manifest.layered[i].sha` is reachable from `sha` — the manifest is for communication, not verification.

The structured result includes `set`, `dogfood_branch`, `previous_sha`, `new_sha`, the embedded `reload` result, `warnings`, and a `message` with release guidance. The manifest persists as `dogfood-manifest.json` in the same per-source-repo state directory as the audit log, overwritten on each call.

Claim with `iris_dogfood_claim` before deploying and call `iris_dogfood_release` when done. Don't hold dogfood for a user who is away. Don't hold it while fixing a problem you found: release it, fix the problem, then get back in line with a new claim. If the user is away and Iris asks for dogfood back or says someone is waiting, release it right away.

### `iris:ship_feature`

Lands a feature branch on `origin`'s default branch through a GitHub PR. One motion, two modes selected by `via`:

- **`pr`** — push the branch + open a PR targeting the default branch, then stop. It never merges, fetches, or touches the dogfood branch; the worker returns to it after review.
- **`pr-auto`** — push + open PR + wait for the head commit's required CI checks + approve + merge (using `merge_method`) + fetch + re-compose the dogfood branch. If checks **fail** or **time out** (`ship_ci_timeout_seconds`, default 600), iris leaves the PR open, does NOT merge, and returns `shipped: false` with a `ci_failed` / `ci_timeout` warning. A head commit with zero checks proceeds immediately.

Inputs: `task_id` (optional), `branch` (required, must exist locally and not be the default branch), `via` (required, `pr` or `pr-auto`), `pr_title` (defaults to the branch's last commit subject), `pr_body` (optional), `merge_method` (`squash` default / `merge` / `rebase`; `pr-auto` only).

The structured result includes `shipped`, `branch`, `pr_number`, `pr_url`, `merged`, `merge_sha`, `fetched`, `recompose`, and `warnings`.

**Post-ship re-compose** (`pr-auto` only): after the merge lands, iris drops the shipped feature from the dogfood manifest and replays the remaining `layered` entries against the freshly-fetched base, in a throwaway worktree so the source checkout is undisturbed. On success it atomically updates the dogfood branch + manifest. On conflict it leaves both untouched and returns `recompose: { attempted: true, succeeded: false, conflict: { branch, message } }` so the agent can drive resolution. If no manifest exists, or the shipped branch was not in it, re-compose is skipped. The merge has already landed, so a re-compose conflict never fails the ship.

There is no `direct-merge` mode: the only "advantages" of skipping the PR are anti-features for serious work, and `pr-auto` gives the same outcome with an audit trail and a CI gate.

### `iris:status` manifest

When a `dogfood-manifest.json` exists for the source repo, `iris:status` includes it as a `dogfood` field (the full manifest, including `recorded_at`). When absent, `dogfood` is `null`. A malformed manifest does not fail the call — `dogfood` is `null` and a structured warning names the path and parse error. Reporting is side-effect-free.
