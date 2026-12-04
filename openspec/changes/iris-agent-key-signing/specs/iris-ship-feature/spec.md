## ADDED Requirements

### Requirement: Report post-merge signing failures

Post-merge dogfood replay SHALL report an Argus agent signing configuration or signature failure as an operation error with the landed PR identified.

#### Scenario: Replay cannot sign a cherry-pick

- **GIVEN** GitHub has merged the PR
- **WHEN** the Iris replay cherry-pick fails to sign with the configured Argus agent key
- **THEN** Iris reports the failed replay step and the merged PR
- **AND** Iris preserves the dogfood ref and manifest
