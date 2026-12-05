## ADDED Requirements

### Requirement: Deploy hooks with automatic rollback

When the post-pull `.iris.toml` declares a `[deploy]` table with at least one of `pre`, `post`, `rollback` (argv arrays, no shell), `iris:reload` SHALL run them around the build and restart. Each hook SHALL run with its working directory set to the target source repo and the environment variables `IRIS_DEPLOY_DIR` (absolute, writable, created per deploy and kept afterwards), `IRIS_DEPLOY_ID` and `IRIS_DEPLOY_SHA`. Each hook SHALL be bounded by `[deploy] timeout_seconds` (default 300). Every hook run SHALL be logged and recorded in the audit entry.

#### Scenario: No deploy table leaves behavior unchanged

- **GIVEN** `.iris.toml` has no `[deploy]` table, or a `[deploy]` table declaring no hook
- **WHEN** `iris:reload` runs
- **THEN** no deploy directory is created and the result contains no `deploy` field

#### Scenario: Hooks run in order

- **GIVEN** `[deploy]` declares `pre`, `post` and `rollback`
- **WHEN** reload succeeds
- **THEN** `pre` runs before the build, `post` runs after the restart, `rollback` does not run, and the result's `deploy` report lists each hook with status, exit code, duration and the last 20 output lines plus the deploy directory path

#### Scenario: Pre failure aborts before any change

- **WHEN** `pre` exits non-zero or times out
- **THEN** the build and restart do not run, rollback does not run, the reload fails, and the report status is `pre_failed`

#### Scenario: Post failure rolls back but the deploy still fails

- **WHEN** `post` exits non-zero after the restart and `rollback` is declared
- **THEN** `rollback` runs once in the same checkout with the same `IRIS_DEPLOY_DIR`, and the reload returns an error stating it was rolled back, with report status `rolled_back`

#### Scenario: Build or restart failure after pre rolls back

- **WHEN** the build or restart fails after `pre` did not fail and `rollback` is declared
- **THEN** `rollback` runs once and the reload fails with report status `rolled_back`

#### Scenario: Rollback failure is reported loudly

- **WHEN** `rollback` itself exits non-zero or times out
- **THEN** it is not retried, the error states that the rollback also failed and names the deploy directory, and the report status is `rollback_failed`

#### Scenario: Self-reload skips post

- **GIVEN** a self-reload (`exit_code` restart)
- **WHEN** `post` is declared
- **THEN** `post` is skipped with a warning because the restart happens after the response is flushed
