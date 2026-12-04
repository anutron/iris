## ADDED Requirements

### Requirement: Argus agent signing for host commits

Iris SHALL apply the Argus agent SSH signing policy when the host Argus configuration sets `git.agent_commit_signing = "agent-key"`. The policy covers commit-capable invocations in `merge_to_master` (including `complete_task`), `merge_to_branch`, `cherry_pick`, and `ship_feature` post-merge replay. Build and deployment steps that only fast-forward or preview a merge and the dogfood deployment compose merge are outside this policy.

#### Scenario: Host Git signs with the agent key

- **WHEN** a covered Git step creates a host commit under the `agent-key` policy
- **THEN** Iris configures the Git child to sign with the configured Argus public key and the Argus SSH signing helper
- **AND** the helper requests the signature over Argus's local signing interface

#### Scenario: Agent signing is unavailable

- **WHEN** Iris cannot load the Argus signing configuration, resolve the configured agent public key, locate the helper, or sign a covered commit
- **THEN** the operation reports an error that names the failed commit step
- **AND** Iris never retries the step unsigned or with the personal key

#### Scenario: Another signing policy is selected

- **WHEN** Argus has no configured signing policy or its policy is `inherit` or `unsigned`
- **THEN** Iris leaves the host Git signing configuration as it found it
