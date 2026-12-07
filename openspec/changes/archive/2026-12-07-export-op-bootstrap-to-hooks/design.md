## Context

`internal/secrets` resolves `[secrets.op].bootstrap_source` (typically a Keychain item holding a 1Password service-account token) and memoizes a successful resolve for the life of the process. Until now the token was set only in the environment of iris's own `op read` subprocess. irisd runs under launchd with only `HOME` and `PATH`. So every command iris runs for a project lacks `OP_SERVICE_ACCOUNT_TOKEN`, and any `op` call beneath it triggers the 1Password desktop-app authorization dialog. We could not pin down which descendant calls `op`. The fix therefore covers every subprocess iris starts on a project's behalf. This mirrors Argus's shipped `fix-agent-secret-bootstrap`, which force-exports the same bootstrap into every agent session it spawns.

## Goals / Non-Goals

**Goals:**

- Every project subprocess iris runs sees the resolved bootstrap under `bootstrap_target` whenever it is configured and resolvable.
- Fail soft. Never block a subprocess and never log the value.

**Non-Goals:**

- Widening `[secrets.env]` to the hooks that don't receive it today. Only the op bootstrap is widened. Other secrets keep their current, deliberate scope.
- Changing how iris runs non-project host commands (git, gh, launchctl). Those run for iris itself, not the project.

## Decisions

- **One helper, two entry points.** `secrets.BootstrapEnv(ctx, sc, explicit)` returns the `TARGET=value` entry, or nothing. `secrets.ResolveEnv` now appends it after the `[secrets.env]` entries. The four existing secrets call sites (build, exec restart, run_checks, run_build) therefore get it with no extra wiring. Hooks that never received `[secrets.env]` (pre_flight, verify, deploy, post_merge) call `BootstrapEnv` directly.
- **Configured means both fields set.** Without a `bootstrap_target` there is no variable name to export under, so export is skipped. `op://` resolution keeps its existing rule of requiring `bootstrap_source`.
- **Precedence: explicit config wins; ambient env does not.** If `[secrets.env]` maps the target, that mapping is the explicit value. `ResolveEnv` already emits it, and `BootstrapEnv` exports that mapping's source in place of `bootstrap_source`, so hooks and builds agree on one value. If `[build].env` sets the target, `runBuildBlock` passes it as `explicit` and the export is skipped. A value inherited from iris's own process environment is not "configured for the hook", so the bootstrap overrides it. This matches Argus's force-export and the reason for the change: the configured bootstrap is the source of truth.
- **Self-referential bootstrap.** Validation rejects an `op://` `bootstrap_source`, but `PeekLocalSecrets` hands over unvalidated blocks. Because the bootstrap is now resolved on every project run, `opSchemeResolve` refuses an `op://` bootstrap outright. Without that guard it would recurse until the stack overflowed and irisd died.
- **Local-only secrets.** `run_checks`/`run_build` load config through `LoadOverlay`, which yields no document when `.iris.toml` is absent. In that case they now peek `.iris.local.toml` directly, matching reload/publish. Otherwise a git-only repo with a bootstrap would still prompt.
- **Failure behavior.** A failed resolve is not memoized (existing resolver rule). It logs one `slog.Warn` per affected subprocess naming `target` and `source`, and leaves the variable unset. A successful resolve is not logged.
- **Child env only.** Every call appends to the child's `cmd.Env`. Nothing calls `os.Setenv`.
- **Where hooks read `[secrets]`.** reload/publish already peek the source repo's `.iris.local.toml` (`config.PeekLocalSecrets`). The peek moves before `[pre_flight]` so that one value feeds the pre_flight, deploy, build, restart and verify steps. post_merge hooks peek `resolved.SourceRepo`'s local file. That holds for merge_to_branch too, whose hook config comes from the scratch worktree: secrets are per-developer and live only in the source repo.

## Risks / Trade-offs

- Hook scripts now carry a service-account token in their environment. That is the purpose of the change, it is scoped to repos where the developer configured `[secrets.op]`, and it is the same exposure `[secrets.env]` already gives the build.
- A misconfigured bootstrap that fails every time adds a Keychain lookup and a warning per subprocess. That is bounded by the 5s Keychain timeout and matches today's per-call retry rule for failed resolves.
