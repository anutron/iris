package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/config"
)

// refuseDogfoodPush is the gate every branch-pushing verb calls before any side
// effect. The dogfood branch carries composite commits iris writes unsigned
// (see composeDogfood and replayLayered), so it must never reach a remote.
//
// branches are every branch name the push involves: source and destination.
// Names compare ignoring case, because a case-insensitive filesystem resolves
// "DEV" to the local ref "dev".
//
// The gate fails closed: when no dogfood branch is known because
// .iris.local.toml cannot be parsed, iris cannot prove the push is safe.
func refuseDogfoodPush(ctx context.Context, sourceRepo string, branches ...string) error {
	dogfood, err := pushGuardBranch(ctx, sourceRepo)
	if err != nil || dogfood == "" {
		return err
	}
	for _, name := range branches {
		if strings.EqualFold(shortBranchName(name), dogfood) {
			return dogfoodPushError(dogfood)
		}
	}
	return nil
}

// refuseDogfoodOnlySource guards a push whose source is a free-form commit-ish
// ("dev^0", "dev@{0}", a raw SHA), which no name comparison can cover. It
// refuses a commit that, among branches, remote-tracking refs and tags, only
// the dogfood branch contains, and a commit no ref contains that a past dogfood
// tip did (a replaced composite). A commit another ref also holds (a feature
// branch deployed directly) is not dogfood-only and passes.
//
// The caller holds the source lock, so no compose scratch branch can
// momentarily make a composite commit look shared.
func refuseDogfoodOnlySource(ctx context.Context, sourceRepo, source string) error {
	dogfood, err := pushGuardBranch(ctx, sourceRepo)
	if err != nil || dogfood == "" {
		return err
	}
	// Resolve, then peel: appending ^{commit} to a ":/message" search would
	// change what it searches for. A source that does not resolve here cannot
	// name a local dogfood commit, and the merge reports it.
	object, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", source)
	if err != nil {
		return nil
	}
	commit, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", strings.TrimSpace(object)+"^{commit}")
	if err != nil {
		return nil
	}
	commit = strings.TrimSpace(commit)
	out, err := runGit(ctx, sourceRepo, "for-each-ref", "--contains", commit,
		"--format=%(refname)", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return fmt.Errorf("refusing to push: cannot check which refs contain the source commit: %w", err)
	}
	onDogfood := false
	for _, holder := range strings.Fields(out) {
		switch {
		case strings.EqualFold(holder, "refs/heads/"+dogfood):
			onDogfood = true
		case strings.HasPrefix(holder, "refs/heads/"+composeScratchPrefix):
			onDogfood = true
		default:
			return nil
		}
	}
	if !onDogfood {
		was, err := wasOnDogfood(ctx, sourceRepo, dogfood, commit)
		if err != nil {
			return fmt.Errorf("refusing to push: cannot check the %s reflog for the source commit: %w", dogfood, err)
		}
		onDogfood = was
	}
	if onDogfood {
		return dogfoodPushError(dogfood)
	}
	return nil
}

// wasOnDogfood reports whether a past tip in the dogfood branch's reflog
// contains commit. A repo with no dogfood branch yet has none.
func wasOnDogfood(ctx context.Context, sourceRepo, dogfood, commit string) (bool, error) {
	ref := "refs/heads/" + dogfood
	if _, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", ref); err != nil {
		return false, nil
	}
	out, err := runGit(ctx, sourceRepo, "log", "--walk-reflogs", "--format=%H", ref, "--")
	if err != nil {
		return false, err
	}
	tips := strings.Fields(out)
	if len(tips) == 0 {
		return false, nil
	}
	// Empty output means some past tip already reaches commit.
	args := append([]string{"rev-list", "--max-count=1", commit, "--not"}, tips...)
	left, err := runGit(ctx, sourceRepo, args...)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(left) == "", nil
}

// pushGuardBranch returns the configured dogfood branch, "" when the repo has
// none, or a refusal when that cannot be determined.
func pushGuardBranch(ctx context.Context, sourceRepo string) (string, error) {
	dogfood, _, _, err := resolveDogfoodConfig(ctx, sourceRepo)
	if err != nil {
		return "", fmt.Errorf("refusing to push: cannot determine the dogfood branch: %w", err)
	}
	if dogfood == "" {
		if err := config.CheckLocalConfigParses(sourceRepo); err != nil {
			return "", fmt.Errorf("refusing to push: cannot determine the dogfood branch because %s does not parse in %s", config.IrisLocalTomlFilename, sourceRepo)
		}
	}
	return dogfood, nil
}

func dogfoodPushError(dogfood string) error {
	return fmt.Errorf("refusing to push dogfood branch %q: it carries unsigned dogfood-only commits that must never reach a remote", dogfood)
}

// shortBranchName strips the spellings git accepts for a local branch, so a
// qualified ref cannot slip past a name comparison.
func shortBranchName(ref string) string {
	lower := strings.ToLower(ref)
	for _, prefix := range []string{"refs/heads/", "heads/"} {
		if strings.HasPrefix(lower, prefix) {
			return ref[len(prefix):]
		}
	}
	return ref
}
