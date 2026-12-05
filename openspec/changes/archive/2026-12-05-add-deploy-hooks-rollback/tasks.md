## 1. Config

- [x] 1.1 Add `DeployBlock` to the `.iris.toml` schema (shared) with validation and timeout default.

## 2. Deploy path

- [x] 2.1 Add the nil-safe deploy hook runner (env, cwd, timeout, log, output tail, report).
- [x] 2.2 Wire pre/post/rollback into reload (covers set_dogfood/dogfood_deploy) and publish; record the report in audit entries.

## 3. Tests and docs

- [x] 3.1 Tests: no table unchanged, pre abort, post rollback, rollback failure, env vars/cwd, timeout, order, publish, validate_config.
- [x] 3.2 README and iris skill config-authoring docs.

## 4. Delivery

- [x] 4.1 go vet, race tests (internal/mcp large_check_result tests fail only on sandbox commit signing, unrelated), openspec validate --all --strict, archived in this PR, PR opened.
