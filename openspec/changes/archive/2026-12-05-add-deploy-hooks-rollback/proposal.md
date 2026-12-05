## Why

Argus deploys of a managed system (build, then restart the launchagent) need a backup beforehand, a health check afterwards and an automatic rollback when the new build does not come up. Today that requires a separate shell script wrapped around iris. Aaron approved moving it into iris's own deploy path so every deploy verb (reload, publish, and set_dogfood/dogfood_deploy through reload) gets it uniformly.

## What Changes

- New optional `[deploy]` table in `.iris.toml` with `pre`, `post`, `rollback` argv arrays and `timeout_seconds` (default 300 per hook).
- `pre` runs before `[build]`; non-zero aborts with nothing changed. `post` runs after `[restart]`; non-zero fails the deploy. `rollback` runs only when `post` fails, or when build/restart fails after `pre` succeeded; it runs at most once.
- Hooks run with cwd = the checkout being deployed and receive `IRIS_DEPLOY_DIR` (absolute, writable, kept), `IRIS_DEPLOY_ID`, `IRIS_DEPLOY_SHA`.
- Reload and publish results carry a `deploy` report (per-hook status, exit code, last 20 output lines, duration, deploy dir). A deploy whose `post` failed is a failed deploy even when rollback succeeded. Every hook run is logged and recorded in the audit entry.
- `iris_validate_config` accepts and checks the table.
- With no `[deploy]` table (or no hook declared) behavior and result shape are unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `iris-reload`: deploy hooks and rollback around build/restart.
- `iris-publish`: same hooks around build/restart.
- `iris-validate-config`: validates `[deploy]`.

## Impact

- `internal/config` (schema, validation), `internal/verbs` (reload, publish, audit, new deploy hook runner), docs/README, iris agent skill. Iris itself must be rebuilt and reloaded after merge to pick up the new schema.
