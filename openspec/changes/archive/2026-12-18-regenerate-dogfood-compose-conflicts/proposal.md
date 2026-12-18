## Why

Sketch dogfood compositions repeatedly abort when both sides change the generated CLI guide and skill index. The generator can reconstruct those files from the merged source inputs.

## What changes

- Add a shared, optional `[dogfood.compose.regenerate]` table with exact repository-relative paths and a shell command.
- Recover compositions whose conflicts are entirely in configured outputs and report each attempted command's exit status.

## Capabilities

### Modified capabilities

- `iris-dogfood-deploy` gains opt-in generated conflict resolution and result evidence.

## Impact

Iris configuration validation, the compose path, MCP and CLI results, and configuration documentation.
