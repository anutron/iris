## MODIFIED Requirements

### Requirement: Warmer check-ins and contact

Iris SHALL treat these holder actions as contact:

- an `iris_dogfood_renew` call
- an `iris_dogfood_claim` call
- the start and the end of an `iris_set_dogfood` call

Granting the lease SHALL also count as contact. When `warmer_seconds` have passed since the holder's last contact and no check-in is outstanding, iris SHALL apply the liveness rules and, unless the holder is released as dead, send the holder a check-in. The check-in SHALL ask whether the holder is still using dogfood and name `iris_dogfood_renew` (yes) and `iris_dogfood_release` (done). When someone is queued, the check-in SHALL say how many are waiting. A new task joining the queue SHALL trigger an immediate check-in on the holder, unless one is already outstanding. A check-in is "due" when it is sent at or after the last contact plus `warmer_seconds`. A check-in sent earlier is only a notice that someone is waiting: it SHALL NOT start a reply window. At the due time iris SHALL cancel it if still pending and send the due check-in.

#### Scenario: Check-in sent after the warmer interval

- **GIVEN** `A` was granted the lease with the default `warmer_seconds = 600` and has made no contact since
- **WHEN** 600 seconds pass
- **THEN** iris sends `A` a check-in naming `iris_dogfood_renew` and `iris_dogfood_release`

#### Scenario: set_dogfood by the holder counts as contact

- **GIVEN** `A` holds the lease and its warmer check-in is due in 30 seconds
- **WHEN** `A` calls `iris_set_dogfood`
- **THEN** the warmer clock restarts from that call and no check-in is sent at the original deadline

#### Scenario: A queue join does not move the check-in deadline

- **GIVEN** `A` was granted the lease at 08:42:49 with `warmer_seconds = 600`
- **WHEN** `B` and then `C` join the queue before 08:52:49 and `A` stays silent
- **THEN** `A` keeps the lease until the check-in due at 08:52:49 has been sent and its reply window and final warning have both elapsed

### Requirement: Release on silence only when someone is waiting

When the queue is non-empty and the holder has made no contact for `grace_seconds` after a delivered due check-in, iris SHALL apply the liveness rules:

- If the holder is dead, iris SHALL release it immediately.
- If the holder is busy, iris SHALL defer.
- If the holder is silent, iris SHALL send a final warning saying the lease will be released in `grace_seconds` unless it calls `iris_dogfood_renew`, and schedule the release `grace_seconds` later.

When the scheduled release arrives, iris SHALL apply the liveness rules again. If the holder is still silent, iris SHALL release it, message it that it was released for silence, and grant the lease to the next live queued task with a grant message.

When the queue is empty, a missed check-in SHALL NOT release the lease, and no final warning SHALL be sent. The next check-in SHALL be sent `warmer_seconds` after the missed one.

#### Scenario: Aaron's script — silence with a waiter hands the lease over

- **GIVEN** `A` holds the lease, `B` is queued, and both have live bridges
- **WHEN** iris sends `A` its due check-in, `A` stays silent (`busy=false`, `needs_input=false`) for 30 seconds, iris sends "releasing in 30s", and `A` stays silent another 30 seconds
- **THEN** iris releases `A`, messages `A` that the lease was released, makes `B` the holder, and messages `B` that dogfood is theirs with a 10-minute timer

#### Scenario: Silence with nobody waiting does not release

- **GIVEN** `A` holds the lease and the queue is empty
- **WHEN** `A` ignores a check-in for longer than `grace_seconds`
- **THEN** `A` keeps the lease, no "releasing" warning is sent, and the next check-in is sent `warmer_seconds` after the missed one

#### Scenario: Waiter joins while a check-in is already overdue

- **GIVEN** `A` holds the lease, the queue is empty, and `A` ignored a check-in sent 5 minutes ago
- **WHEN** `B` claims the lease
- **THEN** iris applies the liveness rules to `A` and, if `A` is silent, sends the final warning right away instead of sending a new check-in

### Requirement: Lease state persists across iris restarts

Iris SHALL persist each lease as `dogfood-lease.json` in the same per-source-repo state directory as `dogfood-manifest.json`. The file holds:

- the holder: task ID, task name, granted time, last contact, outstanding check-in, final warning and scheduled release times, and pending delivery IDs
- the ordered queue, including each entry's optional full resolved requested `sha`; a missing field SHALL preserve legacy task-only behavior
- the last 20 lease transitions as history

Iris SHALL write the file atomically (write a temp file, then rename) on every state change. On startup iris SHALL load every persisted lease and resume its timers. An iris restart SHALL NOT count as holder silence: any outstanding due check-in's reply window and any scheduled release SHALL be restarted from the startup time. The holder's last-contact time SHALL be kept unchanged, so the idle-release cap still holds across restarts.

#### Scenario: Lease survives an iris restart

- **GIVEN** `A` holds the lease and `B` is queued
- **WHEN** iris restarts
- **THEN** `iris_status` reports `A` as holder and `B` at position 1, and the warmer check-in falls due at the same time it would have without the restart

#### Scenario: Restart does not trigger an immediate release

- **GIVEN** `A` holds the lease, `B` is queued, and iris scheduled `A`'s release for 10 seconds from now
- **WHEN** iris is down for 2 minutes and then starts
- **THEN** iris does not release `A` at startup; the release is rescheduled `grace_seconds` after startup, and is cancelled if `A` makes contact first

#### Scenario: Requested commit survives restart

- **GIVEN** `B` is queued requiring full commit `S`
- **WHEN** iris restarts and a deployment contains `S`
- **THEN** iris can satisfy `B` using the persisted SHA without resolving the original ref again

#### Scenario: Restart does not make an early check-in due

- **GIVEN** `A` has only the notice sent when `B` joined, before its check-in was due
- **WHEN** iris restarts after the due time
- **THEN** iris sends the due check-in and starts the reply window from it
