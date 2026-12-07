## Why

The 1Password desktop dialog "Allow irisd to get CLI access" keeps appearing. It fires whenever an `op` CLI call runs under iris without `OP_SERVICE_ACCOUNT_TOKEN`. When Aaron is away the dialog times out after 60s, the secret read fails, and work stalls. iris already resolves the service-account token from `[secrets.op].bootstrap_source`, but it hands the token only to its own `op read` subprocess. The build, restart, check and hook commands it runs never see the token. So any `op` call anywhere under them (project scripts, the dev stack, tools they spawn) falls back to desktop-app auth and prompts. Aaron's absence must never block work.

## What Changes

- When a project's `[secrets.op]` bootstrap is configured (both `bootstrap_source` and `bootstrap_target` set), iris resolves it and exports it under `bootstrap_target` into the environment of every subprocess it runs on that project's behalf:
  - the `[build]` command (reload, publish);
  - the `exec` restart command (reload, publish);
  - `script/iris-check` (run_checks);
  - `script/iris-build` / `make build` (run_build);
  - the `[pre_flight]` and `[verify]` hooks (reload);
  - the `[deploy]` `pre`, `post` and `rollback` hooks (reload, publish);
  - the `[post_merge]` hook (merge_to_master, merge_to_branch).
- The export goes into the child's environment only. It is never set on iris's own process and never logged.
- An explicit value wins. If `[secrets.env]` maps the same target variable, or `[build].env` sets it, iris does not overwrite it. A value merely inherited from iris's own process environment is overridden by the configured bootstrap.
- Failure stays soft. If the bootstrap fails to resolve, the variable is left unset, a warning naming only the target and source descriptor is logged, and the subprocess still runs.
- With no `[secrets.op]` bootstrap configured, nothing changes.
- `[secrets.env]` mappings keep their current scope (build, exec restart, run_checks, run_build). Only the op bootstrap is widened.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `secrets-resolution`: the op bootstrap credential is no longer scoped to iris's own `op read` subprocess. It is exported into every project subprocess iris runs.

## Impact

- `internal/secrets` (new bootstrap-export helper; `ResolveEnv` includes it), `internal/verbs` (reload, publish, deploy hooks, run_checks, run_build, merge_to_master, merge_to_branch), comments in `internal/config/iris_toml.go`, README/skill config docs.
- Behavior change for anyone with `[secrets.op]` configured: their hook scripts now see the service-account token. That is the intent. Scripts that call `op` stop prompting.
- iris must be rebuilt and irisd restarted to pick up the change.
