## ADDED Requirements

### Requirement: Validate the deploy table

`iris:validate_config` SHALL accept an optional `[deploy]` table with `pre`, `post`, `rollback` (each a non-empty argv array whose first element is non-empty) and `timeout_seconds` (non-negative), and SHALL report a validation error naming `deploy.<key>` for an empty array, a blank executable or a negative timeout, and reject unknown keys and non-array values.

#### Scenario: Valid table accepted

- **WHEN** `[deploy]` declares valid `pre`, `post`, `rollback` and `timeout_seconds = 300`
- **THEN** `valid` is true and the resolved document includes the table

#### Scenario: Invalid hook rejected

- **WHEN** `[deploy] pre = []` and `timeout_seconds = -5`
- **THEN** `valid` is false with errors for `deploy.pre` and `deploy.timeout_seconds`
