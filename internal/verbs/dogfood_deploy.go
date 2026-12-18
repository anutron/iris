package verbs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/anutron/iris/internal/argus"
	"github.com/anutron/iris/internal/config"
)

// DogfoodDeployOpts requests either a finished ref or a merge onto dogfood.
type DogfoodDeployOpts struct {
	Ref           string
	Compose       bool
	Force         bool
	LeaseOverride bool
	Caller        string
}

// DogfoodDeploy builds and verifies the selected tree without a checkout race.
// SetDogfood owns the shared lease gate and the full source-lock lifecycle.
func DogfoodDeploy(ctx context.Context, client *argus.Client, taskID string, opts DogfoodDeployOpts) (*SetDogfoodResult, error) {
	if strings.TrimSpace(opts.Ref) == "" {
		return nil, fmt.Errorf("ref is required")
	}
	return SetDogfood(ctx, client, taskID, SetDogfoodOpts{
		Sha: opts.Ref, compose: opts.Compose, Force: opts.Force, LeaseOverride: opts.LeaseOverride, Caller: opts.Caller,
		Manifest: &DogfoodManifest{Base: ManifestBase{Ref: opts.Ref}, Note: "iris_dogfood_deploy"},
	})
}

// composeDogfood uses a temporary checkout so failed composition cannot move the
// dogfood tip. The caller holds the source lock until cleanup completes.
func composeDogfood(ctx context.Context, repo, taskID, base, ref string, cfg *config.DogfoodRegenerateBlock) (string, func(), *DogfoodRegeneration, error) {
	entry, err := currentBranch(ctx, repo)
	if err != nil {
		return "", nil, nil, err
	}
	if entry == "" {
		return "", nil, nil, fmt.Errorf("compose requires an attached host branch")
	}
	signingEnv, err := hostCommitEnv(ctx, taskID, "compose merge", true)
	if err != nil {
		return "", nil, nil, err
	}
	dir := repo
	var cleanup func()
	var mergeArgs []string
	if cfg != nil {
		dir, cleanup, err = composeWorktree(ctx, repo, base)
		// Resolve every conflict from the merge itself. A local rerere cache
		// can otherwise stage a previous resolution before Iris checks paths.
		mergeArgs = []string{"-c", "rerere.enabled=false"}
	} else {
		cleanup, err = checkoutComposeBranch(ctx, repo, entry, base)
	}
	if err != nil {
		return "", nil, nil, err
	}
	var regeneration *DogfoodRegeneration
	mergeArgs = append(mergeArgs, "merge", "--no-ff", "--no-edit", ref)
	if out, err := runDeploymentGitWithEnv(ctx, signingEnv, dir, mergeArgs...); err != nil {
		if cfg != nil {
			var regenErr error
			regeneration, regenErr = regenerateCompose(ctx, dir, base, ref, signingEnv, cfg)
			if regenErr != nil {
				err = fmt.Errorf("%w; regeneration: %v", err, regenErr)
			}
			if regeneration != nil && regenErr == nil {
				err = nil
			}
		}
		if err != nil {
			abortOut, abortErr := runDeploymentGit(ctx, dir, "merge", "--abort")
			cleanup()
			if abortErr != nil {
				return "", nil, regeneration, fmt.Errorf("compose failed: %w; %s; merge abort: %v; %s", err, out, abortErr, abortOut)
			}
			return "", nil, regeneration, fmt.Errorf("compose failed (merge aborted; dogfood unchanged): %w; %s", err, out)
		}
	}
	sha, err := runDeploymentGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		cleanup()
		return "", nil, regeneration, err
	}
	return strings.TrimSpace(sha), cleanup, regeneration, nil
}

func checkoutComposeBranch(ctx context.Context, repo, entry, base string) (func(), error) {
	scratch := fmt.Sprintf("%s%d", composeScratchPrefix, time.Now().UnixNano())
	if out, err := runDeploymentGit(ctx, repo, "checkout", "-b", scratch, base); err != nil {
		return nil, fmt.Errorf("compose checkout: %w; %s", err, out)
	}
	return func() {
		// On success SetDogfood already selected dogfood. On failure restore entry.
		branch, _ := currentBranch(ctx, repo)
		if branch == scratch {
			_, _ = runDeploymentGit(ctx, repo, "checkout", entry)
		}
		_, _ = runDeploymentGit(ctx, repo, "branch", "-D", scratch)
	}, nil
}

func composeWorktree(ctx context.Context, repo, base string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "iris-compose-*")
	if err != nil {
		return "", nil, fmt.Errorf("create compose worktree directory: %w", err)
	}
	if _, err := runDeploymentGit(ctx, repo, "worktree", "add", "--detach", dir, base); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("create compose worktree: %w", err)
	}
	return dir, func() {
		if _, err := runDeploymentGit(ctx, repo, "worktree", "remove", "--force", dir); err != nil {
			slog.Warn("remove compose worktree", "path", dir, "error", err)
			_ = os.RemoveAll(dir)
		}
	}, nil
}
