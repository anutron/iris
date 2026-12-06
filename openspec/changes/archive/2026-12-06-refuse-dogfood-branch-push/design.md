## Decisions

- **Branch name comes from config.** The guard uses the same resolution as the dogfood verbs (`.iris.local.toml`, falling back to `.iris.toml`). Nothing is hard-coded. Names compare ignoring case, since a case-insensitive filesystem resolves `DEV` to `dev`.
- **Content check for free-form sources.** A name comparison cannot cover `dev^0`, `HEAD` or a raw SHA. A push is refused when any commit it would carry is in the history of a current or reflogged dogfood tip and on no other branch, remote-tracking ref or tag.
- **Fail closed** when `.iris.local.toml` does not parse and no dogfood branch is otherwise known.
- **No guard on deletes** (`iris_branch_delete_remote`, task-branch cleanup).

## Limits

- A different branch or tag created from a dogfood tip counts as sharing those commits and is not detected.
- The replaced-composite check lasts only as long as git keeps the dogfood reflog.
- A broken `.iris.toml` that is the only place naming the dogfood branch is not detected.
- `iris_push_ref` given the raw SHA of a file tree or blob (not a commit) is not checked.
- Pushes made outside iris are not covered.
