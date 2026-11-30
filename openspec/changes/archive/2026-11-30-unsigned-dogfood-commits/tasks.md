## 1. Tests

- [x] 1.1 Compose and recompose succeed with a failing signer stub that is never invoked
- [x] 1.2 Non-dogfood commit verbs still fail under the same stub
- [x] 1.3 Dogfood branch push is refused on every push path; other branches still push
- [x] 1.4 Regression tests for every bypass found in adversarial review

## 2. Implementation

- [x] 2.1 Disable signing on the compose merge and recompose cherry-pick
- [x] 2.2 Add the dogfood push guard to push, publish, ship_feature and merge_to_branch
- [x] 2.3 Close the review bypasses: detached worktree, refspec branch names, spelled and replaced source commits, non-branch merge target
- [x] 2.4 Update tool descriptions and README
