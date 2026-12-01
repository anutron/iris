# iris-tag Specification

## Purpose

Lets a sandboxed agent create an annotated release tag at a chosen commit and push it to origin. The target defaults to origin's default branch.
## Requirements
### Requirement: `iris:tag` verb

The plugin SHALL expose `iris:tag` as an MCP tool and CLI subcommand that creates an annotated Git tag and pushes it to origin. The verb SHALL accept `task_id` (required string), `tag` (required non-empty string), `message` (optional string defaulting to `"Released by iris"`), and `target` (optional ref or SHA defaulting to `origin/<default-branch>`). The target SHALL resolve to a commit. The verb SHALL refuse malformed tag names and names or targets beginning with a dash. It SHALL refuse if the exact tag already exists locally or on origin. On success it SHALL return `{tagged: true, tag, sha, message}` where `sha` is the tagged commit.

#### Scenario: Successful tag creates and pushes

- **WHEN** the verb is invoked with a new tag and no target
- **THEN** Iris creates an annotated tag at `origin/<default-branch>`, pushes the exact tag ref to origin, and returns the result

#### Scenario: Explicit target identifies the commit

- **WHEN** a valid target ref or SHA names an older commit
- **THEN** Iris creates and pushes the annotated tag at that commit

#### Scenario: Default message used when message omitted

- **WHEN** the message is empty or omitted
- **THEN** Iris uses `"Released by iris"` as the annotation

#### Scenario: Refuses existing local tag

- **WHEN** the exact tag exists locally
- **THEN** Iris returns a structured error naming the tag and SHA

#### Scenario: Refuses existing remote tag

- **WHEN** the exact tag exists on origin
- **THEN** Iris returns a structured error naming the tag and SHA

#### Scenario: Refuses empty tag

- **WHEN** the tag is empty
- **THEN** Iris returns a structured error before invoking Git

#### Scenario: Refuses malformed tag and target inputs

- **WHEN** the tag is malformed, or the tag or target begins with a dash
- **THEN** Iris returns a structured error before creating a tag

#### Scenario: Non-zero git exit returns structured error

- **WHEN** tag creation or push fails
- **THEN** Iris returns a structured error carrying Git's diagnostic
- **AND** the tag may exist locally if the push failed

#### Scenario: Refuses unknown task ID

- **WHEN** the task ID is unknown
- **THEN** Iris returns a structured error before invoking Git

#### Scenario: Refuses non-allowlisted source repo

- **WHEN** the source repo is outside the project allowlist
- **THEN** Iris returns a structured error naming the rejected path

#### Scenario: Per-source-repo lock held for create + push

- **WHEN** two tag calls target the same source repo concurrently
- **THEN** the second blocks until the first releases the lock

#### Scenario: Direct CLI invocation mirrors MCP

- **WHEN** the user runs `iris tag <task-id> --tag <name> [--message <message>] [--target <ref-or-sha>]`
- **THEN** the same Go function executes and prints the structured result

