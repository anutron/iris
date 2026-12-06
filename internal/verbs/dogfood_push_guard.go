package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/config"
)

// composeScratchPrefix names composeDogfood's temporary branches. The push
// guard does not count them as sharing a commit.
const composeScratchPrefix = "iris-deploy-"

// refuseDogfoodPush is the gate every pushing verb calls before any side effect.
// The dogfood branch is a host-local composite and must never reach a remote.
//
// branches are every branch name the push involves, source and destination.
// Names compare ignoring case, because a case-insensitive filesystem resolves
// "DEV" to the local ref "dev".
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

// refuseDogfoodOnlySource guards a push of a free-form commit-ish ("dev^0",
// "HEAD", a raw SHA), which no name comparison can cover. It refuses when any
// commit the push would carry is dogfood-only: in the history of a current or
// past dogfood tip, and on no other branch, remote-tracking ref or tag. That
// covers a composite itself, one since replaced, and a new commit stacked on
// one. A commit another ref also holds (a feature branch deployed directly) is
// not dogfood-only.
//
// The caller holds the source lock, so no compose scratch branch can
// momentarily make a composite commit look shared.
func refuseDogfoodOnlySource(ctx context.Context, sourceRepo, source string) error {
	dogfood, err := pushGuardBranch(ctx, sourceRepo)
	if err != nil || dogfood == "" {
		return err
	}
	// Resolve, then peel: appending ^{commit} to a ":/message" search would
	// change what it searches for. A source that names no local commit cannot
	// carry dogfood work, and the verb reports it.
	object, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", source)
	if err != nil {
		return nil
	}
	commit, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", strings.TrimSpace(object)+"^{commit}")
	if err != nil {
		return nil
	}
	tips, err := dogfoodTips(ctx, sourceRepo, dogfood)
	if err != nil {
		return fmt.Errorf("refusing to push: cannot read the %s history: %w", dogfood, err)
	}
	if len(tips) == 0 {
		return nil
	}
	// Commits the source carries that no shared ref has. --exclude patterns
	// are relative to the namespace of the option that follows them.
	unshared := []string{"rev-list", "--count", strings.TrimSpace(commit), "--not",
		"--exclude=" + dogfood, "--exclude=" + composeScratchPrefix + "*", "--branches",
		"--exclude=*/" + dogfood, "--remotes",
		"--tags"}
	all, err := runGit(ctx, sourceRepo, unshared...)
	if err != nil {
		return fmt.Errorf("refusing to push: cannot check the source commit: %w", err)
	}
	// The same, less everything dogfood has held. A difference is dogfood-only.
	rest, err := runGit(ctx, sourceRepo, append(unshared, tips...)...)
	if err != nil {
		return fmt.Errorf("refusing to push: cannot check the source commit: %w", err)
	}
	if strings.TrimSpace(all) != strings.TrimSpace(rest) {
		return dogfoodPushError(dogfood)
	}
	return nil
}

// dogfoodTips returns the current and reflogged tips of the dogfood branch, or
// none for a repo with no dogfood branch yet.
func dogfoodTips(ctx context.Context, sourceRepo, dogfood string) ([]string, error) {
	ref := "refs/heads/" + dogfood
	tip, err := runGit(ctx, sourceRepo, "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		return nil, nil
	}
	out, err := runGit(ctx, sourceRepo, "log", "--walk-reflogs", "--format=%H", ref, "--")
	if err != nil {
		return nil, err
	}
	var tips []string
	seen := map[string]bool{}
	for _, sha := range append(strings.Fields(tip), strings.Fields(out)...) {
		if !seen[sha] {
			seen[sha] = true
			tips = append(tips, sha)
		}
	}
	return tips, nil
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
	return fmt.Errorf("refusing to push dogfood branch %q: it is a host-local composite with dogfood-only commits, which must never reach a remote", dogfood)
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
