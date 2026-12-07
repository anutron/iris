## 1. Spec

- [x] 1.1 Delta for `secrets-resolution`: op bootstrap exported to every project subprocess; precedence; fail-soft.

## 2. Resolver

- [x] 2.1 Tests: `BootstrapEnv` exports when configured, skips when unconfigured, skips on failed resolve (with warning), skips an explicit target, never logs the value; `ResolveEnv` includes the bootstrap and skips it when `[secrets.env]` maps the target.
- [x] 2.2 Implement `secrets.BootstrapEnv` and wire it into `ResolveEnv`; update package and config comments.

## 3. Wiring

- [x] 3.1 Tests prove the bootstrap reaches build, exec restart, run_checks, run_build, pre_flight, verify, deploy pre/post/rollback and post_merge (merge_to_master, merge_to_branch), and is absent when unconfigured or unresolvable; `[build].env` wins.
- [x] 3.2 Wire `BootstrapEnv` into `runHook`, `deployRun`, both post_merge runners; pass `[build].env` as explicit in `runBuildBlock`.

## 4. Docs and delivery

- [x] 4.1 README / iris skill config docs describe the export.
- [x] 4.2 go vet, race tests, `openspec validate --all --strict`, archive in this PR, PR opened with CI green.
