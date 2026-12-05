## ADDED Requirements

### Requirement: Deploy hooks with automatic rollback

`iris:publish` SHALL run the worktree's `[deploy]` hooks (`pre`, `post`, `rollback`) around its build and restart with the same semantics, environment (`IRIS_DEPLOY_DIR`, `IRIS_DEPLOY_ID`, `IRIS_DEPLOY_SHA` = the published SHA), timeout, logging and result reporting as `iris:reload`, with the source repo as working directory. Without a `[deploy]` hook the result and behavior are unchanged.

#### Scenario: Post failure rolls back and publish fails

- **GIVEN** `[deploy]` declares `pre`, `post` and `rollback`, and `post` exits non-zero
- **WHEN** `iris:publish` runs
- **THEN** `pre`, build, restart, `post`, `rollback` run in that order, publish returns an error, and the result carries a `deploy` report with status `rolled_back`

#### Scenario: No deploy table

- **WHEN** `.iris.toml` has no `[deploy]` hooks
- **THEN** the publish result has no `deploy` field
