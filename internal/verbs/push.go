package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/argus"
)

// PushOptions captures the per-call knobs for Push.
type PushOptions struct {
	// ForceWithLease appends --force-with-lease to git push when true.
	ForceWithLease bool
	// Branch, when non-empty, names the local branch to push instead of the
	// task's current one; the default-branch refusal applies.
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

// Push pushes the tip of the effective local branch (opts.Branch, else the
// task's current branch), as seen by the calling worktree, to the same name on
// the remote. The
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

	// Compute the effective branch: use the override when provided, otherwise
	// fall back to the task's resolved branch.
	effective := resolved.Branch
	if opts.Branch != "" {
		effective = opts.Branch
	}

	if effective == "" {
		return nil, fmt.Errorf("task has no current branch")
	}
	if opts.Branch == "" && effective == "HEAD" {
		return nil, fmt.Errorf("task worktree %s is in detached HEAD; pass branch to name the local branch to push", resolved.WorktreePath)
	}
	// Reject a leading '-' so a caller-supplied branch override cannot smuggle
	// flags into git (e.g. `--upload-pack=evil`). Real branch names never begin
	// with `-`.
	if strings.HasPrefix(effective, "-") {
		return nil, fmt.Errorf("invalid branch name %q (must not begin with '-')", effective)
	}
	if effective == defaultBranch {
		return nil, fmt.Errorf("refusing to push default branch %q", effective)
	}

	if err := refuseDogfoodPush(ctx, resolved.SourceRepo, effective); err != nil {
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

	// Pin the exact commit from the worktree, then push that object ID. The
	// push runs in the source repo, where a symbolic source such as HEAD would
	// mean the host checkout. show-ref matches only an existing branch, never a
	// tag or revision expression.
	out, err := runGit(ctx, resolved.WorktreePath, "show-ref", "--verify", "--hash", "refs/heads/"+effective)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve local branch %q in %s; nothing was pushed", effective, resolved.WorktreePath)
	}
	sha := strings.TrimSpace(out)
	pushArgs := []string{"push", remote, sha + ":refs/heads/" + effective}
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

	return &PushResult{
		Pushed:    true,
		Branch:    effective,
		Remote:    remote,
		RemoteSHA: sha,
	}, nil
}
