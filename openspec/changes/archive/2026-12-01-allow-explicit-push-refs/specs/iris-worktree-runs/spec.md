## ADDED Requirements

### Requirement: Explicit-ref push run handles

`iris_push_ref` SHALL run through the shared detached run registry and accept optional `wait_seconds`, defaulting to 20 and clamped to 0–25. The verb SHALL return a `run_id` and queued or running status if the operation outlasts the wait. The source-repo lock SHALL cover the remote reads and push, and the run SHALL report running after it acquires that lock. Identical active requests SHALL share a run. Requests with different push arguments SHALL have distinct runs. Polling `iris_run_result` SHALL return the structured result or classified transfer error. Network operations SHALL use the configured Git transfer timeout.

#### Scenario: Slow push returns a pollable handle

- **WHEN** an explicit-ref push outlasts its wait window
- **THEN** the caller receives a run handle and can poll for the result without restarting the push

#### Scenario: Push waits for the source-repo lock

- **WHEN** another operation holds the same source-repo lock
- **THEN** the explicit-ref push remains queued until it can observe and update remote refs under the lock

#### Scenario: Failed remote observation after a push

- **WHEN** the push succeeds but reading the destination afterward fails
- **THEN** the run returns a classified error identifying the failed verification and that the remote may have changed
