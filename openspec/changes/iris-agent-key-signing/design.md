## Context

Iris runs host Git commands under launchd or from its CLI. Argus injects its agent signing configuration into agent subprocesses. Iris needs the same configuration at its commit steps.

## Goals

- Use the Argus agent public key and SSH signing helper for host commits when agent-key signing is active.
- Preserve existing Git behavior for fast-forwards, merge previews, and other Argus signing policies.

## Decisions

- Read the host Argus TOML at the commit step. Resolve the SSH key item's public field using the existing service-account resolver. Use an existing service-account token when one is exported. Resolve the field fresh so Iris can pick up key rotation without a restart.
- Add signing entries to the Git child's environment. Preserve inherited config entries while giving the Argus entries precedence. Invoke the installed Argus helper by absolute path and let it discover and authenticate to the local signing service.
- Resolve the signing environment before creating the compose scratch branch and pass it to the bounded deployment merge. Post-ship replay uses cherry-pick and applies the same signing policy as the direct cherry-pick verb.
- Check Git's effective `tag.gpgSign` setting before resolving the signer for the explicit `git tag -a` invocation.

## Risks and trade-offs

- Broken signing configuration or a failed signature stops the affected commit step. Existing abort paths clean up the failed merge or cherry-pick.
- A post-ship replay can fail after GitHub has merged the PR. Report the PR and replay failure together. Dogfood ref and manifest updates occur after replay succeeds.
