## Why

Iris creates commits on the host outside an Argus agent session, where Git can fall through to the operator's interactive signing setup. Use the configured Argus agent key for those commits so a host operation can finish unattended or report a signing error.

## What Changes

- Apply Argus SSH signing to Iris's local host commit steps when `git.agent_commit_signing` is `agent-key`.
- Apply the same signing policy to dogfood compose merges and to annotated tags when Git requests tag signing.
- Report signing failures at the Git step that creates the commit or tag.

## Capabilities

### Modified Capabilities

- `iris-host-bridge` gains host commit signing with the configured Argus agent key.
- `iris-ship-feature` reports a signing failure in post-merge replay as an error with the merged PR identified.

## Impact

Applies to direct CLI and MCP use of `merge_to_master`, `complete_task`, `merge_to_branch`, `cherry_pick`, `ship_feature` in `pr-auto` mode, `dogfood_deploy` with composition enabled, and `tag` when tag signing is enabled in Git. Argus's signing service and `-Y` helper remain the signing interface.
