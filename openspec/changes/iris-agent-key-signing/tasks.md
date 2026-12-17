## 1. Cover the signing contract

- [x] 1.1 Exercise host takeover of Git signing, the non-agent policy, and failure without fallback.

## 2. Apply and verify signing

- [x] 2.1 Wire Argus signing into direct host merges, cherry-picks, and post-ship replay.
- [x] 2.2 Run the signing and replay regressions, validate OpenSpec, and verify the signed build.

## 3. Cover compose merges and signed tags

- [x] 3.1 Test that compose overrides the personal signer and preserves the deployment state when signing fails.
- [x] 3.2 Test that annotated tags use Argus when Git enables signing and require no signer when Git disables it.
- [x] 3.3 Apply the signing environment to the compose merge and to signed annotated tags.
- [x] 3.4 Run the repository test suite and strict OpenSpec validation.
