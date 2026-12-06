## Context

The lease promises the holder `next_checkin_at`. The join-triggered check-in is useful (a holder that is done can release at once) but must not shorten that promise.

## Decisions

- **Derive "early" from timestamps** (`checkin_sent_at` before `last_contact_at + warmer_seconds`) instead of adding persisted state.
- **Send a second check-in at the due time**, so the holder has a message at the moment its reply window opens. Rejected: counting the grace period from the due time against the early message.
- **Push a pinned commit ID** to `refs/heads/<branch>`. `show-ref --verify` accepts only an existing branch.

## Risks / Trade-offs

- Waiters wait longer behind a silent holder → dead tasks are still released at once, and the early notice asks the holder to release.
- A final warning already scheduled by the old code still fires after reload → reload when no waiter is queued.
