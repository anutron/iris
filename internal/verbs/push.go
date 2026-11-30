package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/argus"
	"github.com/anutron/iris/internal/config"
)

// PushOptions captures the per-call knobs for Push.
type PushOptions struct {
	// ForceWithLease appends --force-with-lease to git push when true.
	ForceWithLease bool
	// Branch, when non-empty, overrides the task's resolved branch. The
	// effective branch is this value; the default-branch refusal applies.
	Branch string
	// Remote, when non-empty, overrides the default "origin" target. The
	// effective remote MUST be a remote already configured in the source
	// repo — Push validates it exists and never accepts a URL.
	Remote string
}

// PushResult is the structured success payload.
type PushResult struct {
	Pushed    bool   `json:"pushed"`
	Branch    string `json:"branch"`
	Remote    string `json:"remote"`
	RemoteSHA string `json:"remote_sha"`
}

// Push pushes the task's branch to origin from the source repo. The
// per-source-repo mutex protects against concurrent git mutations.
//
// Safety: refuses to push the default branch (master/main). The verb is
// narrow on purpose — tag pushes and other-branch pushes are out of scope.
func Push(ctx context.Context, client *argus.Client, taskID string, opts PushOptions) (*PushResult, error) {
	resolved, err := Resolve(ctx, client, taskID)
	if err != nil {
		return nil, err
	}

	defaultBranch, err := DefaultBranch(ctx, resolved.SourceRepo)
	if err != nil {
		return nil, fmt.Errorf("determine default branch: %w", err)
	}

	// Read the full ref: resolved.Branch is abbreviated, which is "HEAD" for a
	// detached worktree and "heads/x" when a tag shares x's name. "HEAD" would
	// name the host's checkout (the dogfood tip after a deploy) in the source
	// repo, where the push runs.
	headRef, err := runGit(ctx, resolved.WorktreePath, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("refusing to push: the task worktree has a detached HEAD (finish any rebase and check out the task branch)")
	}
	taskBranch := strings.TrimPrefix(strings.TrimSpace(headRef), "refs/heads/")

	// Compute the effective branch: use the override when provided, otherwise
	// fall back to the task's resolved branch.
	effective := taskBranch
	if opts.Branch != "" {
		effective = opts.Branch
	}

	if effective == "" {
		return nil, fmt.Errorf("task has no current branch")
	}
	// Reject a leading '-' so a caller-supplied branch override cannot smuggle
	// flags into git (e.g. `--upload-pack=evil`). Real branch names never begin
	// with `-`.
	if strings.HasPrefix(effective, "-") {
		return nil, fmt.Errorf("invalid branch name %q (must not begin with '-')", effective)
	}
	// Reject anything but a plain branch name: "x:y" would be read as part of
	// a source:destination refspec.
	if !config.ValidGitBranchName(effective) {
		return nil, fmt.Errorf("invalid branch name %q", effective)
	}
	if effective == defaultBranch {
		return nil, fmt.Errorf("refusing to push default branch %q", effective)
	}

	// Check both ends: the pushed source (the task's branch) and the name it
	// takes on the remote.
	if err := refuseDogfoodPush(ctx, resolved.SourceRepo, taskBranch, effective); err != nil {
		return nil, err
	}

	// Compute the effective remote: use the override when provided, otherwise
	// fall back to origin.
	remote := "origin"
	if opts.Remote != "" {
		remote = opts.Remote
	}
	// Reject a leading '-' so a caller-supplied remote override cannot smuggle
	// flags into git. Real remote names never begin with `-`.
	if strings.HasPrefix(remote, "-") {
		return nil, fmt.Errorf("invalid remote name %q (must not begin with '-')", remote)
	}

	mu := lockSourceRepo(resolved.SourceRepo)
	defer mu.Unlock()
	MarkRunStarted(ctx)

	// The remote must already be configured in the source repo. iris pushes to
	// named remotes only — never to ad-hoc URLs — so resolve it up front and
	// fail cleanly when it is unknown.
	if _, err := runGit(ctx, resolved.SourceRepo, "remote", "get-url", remote); err != nil {
		return nil, fmt.Errorf("unknown git remote %q in source repo %s", remote, resolved.SourceRepo)
	}

	// Push taskBranch (the task's actual, always-current work) as the
	// source, naming it effective (the possibly-overridden name) on the
	// remote. A bare `push <remote> <effective>` would instead read
	// whatever local ref is literally named <effective> in the shared
	// source repo — which, under a branch= override, can be a stale,
	// unrelated ref left over from other tasks, silently publishing the
	// wrong commit while still reporting success.
	// The destination is qualified too, so a same-named tag on the remote
	// cannot make it ambiguous.
	refspec := "refs/heads/" + taskBranch + ":refs/heads/" + effective
	pushArgs := []string{"push", remote, refspec}
	if opts.ForceWithLease {
		pushArgs = append(pushArgs, "--force-with-lease")
	}
	// The push itself runs under iris's own timeout, decoupled from ctx's
	// cancellation — see runGitTransfer. DefaultBranch and the remote
	// get-url check above are fast local operations that run before any
	// mutation is attempted, so they correctly stay on ctx: if ctx is
	// already dead, aborting before pushing is exactly right.
	timeout := gitTransferTimeout(resolved.SourceRepo)
	if out, err := runGitTransfer(ctx, resolved.SourceRepo, timeout, pushArgs...); err != nil {
		return nil, fmt.Errorf("push %s to %s: %w; log:\n%s", effective, remote, err, out)
	}

	// The push already landed at this point. Reading back its resulting SHA
	// is detached from ctx the same way: a caller's context dying in the
	// same instant the push completes must not turn a genuine success into
	// a reported failure. This read is local and fast regardless of network
	// conditions, so it gets a small fixed grace period rather than the
	// configurable git_transfer_timeout_seconds.
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(ctx), postTransferReadTimeout)
	defer readCancel()
	sha, err := runGit(readCtx, resolved.SourceRepo, "rev-parse", "refs/remotes/"+remote+"/"+effective)
	if err != nil {
		return nil, fmt.Errorf("rev-parse %s/%s: %w", remote, effective, err)
	}

	return &PushResult{
		Pushed:    true,
		Branch:    effective,
		Remote:    remote,
		RemoteSHA: strings.TrimSpace(sha),
	}, nil
}
