## Context

The task-oriented push sends the task branch to a branch of the same name or an override. Release pushes need independent source and destination refs. Tags currently resolve the default branch even when a release needs an older commit.

## Goals / Non-Goals

**Goals**

- Create a release tag at an explicit commit.
- Push one local object to a fully qualified remote branch or tag using a configured remote.
- Return the destination's observed remote object IDs and keep the existing detached transfer behavior.

## Decisions

- Add `iris_push_ref` and `iris push-ref`. Callers provide `source` and `destination`, with `remote` defaulting to `origin`.
- Resolve the source once to an object ID. Preserve the tag object for an annotated tag source and allow callers to request `^{commit}` when they want the underlying commit.
- Validate destination and source ref syntax with Git. Accept object IDs and a terminal `^{commit}` as source forms. Use a single explicit refspec so Git cannot infer a deletion, wildcard, force marker, or unintended ref. Disable automatic followed tags for the push.
- Inspect the exact destination on the configured push endpoint before and after the transfer. Read the push URL from Git so a different fetch URL cannot give misleading SHAs. For remotes with multiple push endpoints, return endpoint results in configured order and use the first endpoint for the top-level SHAs. Report endpoint indices without returning URLs.
- With `force_with_lease`, use the supplied full `expected_sha` as the lease, or pin the lease to the observed remote value. An absent destination uses Git's empty-value lease. A named remote with multiple push endpoints must have the same observed value at each endpoint for the push to use a common lease.
- Keep the full operation under the source-repo lock and detached run registry. Use the existing transfer error classification. A failure reading the destination after the push identifies the failed verification so callers know the remote may already have changed.
- Resolve `iris_tag` targets to commits and use an exact remote tag lookup. The explicit target can be resolved independently of the default branch.

## Risks / Trade-offs

- Remote observations add round trips. Use the existing transfer timeout and classify failures so callers can distinguish timeouts, authentication, and network errors.
- Another Git client can update a ref outside the Iris lock. Git enforces fast-forward and lease semantics at push time. The returned SHAs are observations made during the run.
- With multiple push endpoints, an earlier endpoint may accept an update before a later one rejects it. The error identifies the endpoint and callers can inspect the configured remotes before retrying.
