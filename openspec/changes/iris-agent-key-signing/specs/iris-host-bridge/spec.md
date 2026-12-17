## ADDED Requirements

### Requirement: Argus agent signing for host commits

Iris SHALL apply the Argus agent SSH signing policy when the host Argus configuration sets `git.agent_commit_signing = "agent-key"`. The policy covers commit-capable invocations in `merge_to_master` (including `complete_task`), `merge_to_branch`, `cherry_pick`, `ship_feature` post-merge replay, and `dogfood_deploy` composition. Fast-forwards, merge previews, and direct dogfood deployment require no signing setup.

#### Scenario: Host Git signs with the agent key

- **WHEN** a covered Git step creates a host commit under the `agent-key` policy
- **THEN** Iris configures the Git child to sign with the configured Argus public key and the Argus SSH signing helper
- **AND** the helper requests the signature over Argus's local signing interface

#### Scenario: Agent signing is unavailable

- **WHEN** Iris cannot load the Argus signing configuration, resolve the configured agent public key, locate the helper, or sign a covered commit
- **THEN** the operation reports an error that names the failed commit step
- **AND** Iris never retries the step unsigned or with the personal key

#### Scenario: Dogfood compose signing fails

- **WHEN** agent signing setup or signing the dogfood compose merge fails
- **THEN** Iris reports the compose signing failure and preserves the existing dogfood tip, manifest, and host checkout

#### Scenario: Git requests a signed annotated tag

- **WHEN** Iris creates an annotated tag under the `agent-key` policy and Git enables signing through `tag.gpgSign`
- **THEN** Iris signs the tag using the Argus agent signer
- **AND** a signing failure leaves the tag absent locally and on the remote

#### Scenario: Git requests an unsigned annotated tag

- **WHEN** `tag.gpgSign` is disabled or unset
- **THEN** Iris creates an unsigned annotated tag without requiring the Argus signer

#### Scenario: Another signing policy is selected

- **WHEN** Argus has no configured signing policy or its policy is `inherit` or `unsigned`
- **THEN** Iris leaves the host Git signing configuration as it found it
