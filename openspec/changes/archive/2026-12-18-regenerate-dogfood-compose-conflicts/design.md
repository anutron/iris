## Context

Compose merges under the source lock before moving the dogfood branch or writing its manifest. Sketch can rebuild the conflicting outputs from the merged inputs.

## Goals

Recover generated-file-only conflicts and make the generator outcome visible to callers.

## Decisions

- Read the shared opt-in from the host configuration before merging and run the command from the root of the composed tree with the host tool path.
- Use a disposable Git worktree when regeneration is configured. This keeps partial outputs away from the live tree and gives Git a clean baseline for detecting extra files, including ignored outputs.
- Seed conflicts from the current dogfood side where available and use the incoming side for paths absent there. Preserve the automatic merge of source inputs. Verify the staged merge and generated paths before committing with the existing signing environment.
- Attach command and exit status to the deploy result whenever a command runs, including error results. Keep the existing abort path for other merge failures.

## Risks and tradeoffs

Iris runs the shell command as a trusted project hook. Its worktree checks cover files and merge state in that worktree. Projects should write only the declared generated outputs.

## Sketch rollout

After the updated Iris is running, add this table to Sketch's shared `.iris.toml` in a separate PR.

```toml
[dogfood.compose.regenerate]
paths = ["cli/guide_content_gen.go", "guides/skills.generated.json"]
command = "cd cli && go generate guide_content.go"
```

The directive in `guide_content.go` produces both outputs. Running this directive on a copy of Sketch's `origin/main` restored both files byte for byte.
