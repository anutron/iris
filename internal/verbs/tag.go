package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/argus"
)

// DefaultTagMessage is the annotation iris uses when the caller does
// not supply one.
const DefaultTagMessage = "Released by iris"

// TagInput captures the typed arguments for Tag.
type TagInput struct {
	Client  *argus.Client
	TaskID  string
	Tag     string
	Message string
	Target  string
}

// TagResult is the structured success payload.
type TagResult struct {
	Tagged  bool   `json:"tagged"`
	Tag     string `json:"tag"`
	SHA     string `json:"sha"`
	Message string `json:"message"`
}

// Tag creates an annotated tag at the specified commit (defaulting to
// origin/<default-branch>) and pushes it to origin under the source-repo lock.
func Tag(ctx context.Context, in TagInput) (*TagResult, error) {
	if in.Tag == "" {
		return nil, fmt.Errorf("tag is required")
	}
	// argv flag-smuggling guard: refuse tag names that start with `-` so
	// they can't be interpreted as a git option (e.g. `--exec=evil`).
	// Real tag names never begin with `-`.
	if strings.HasPrefix(in.Tag, "-") {
		return nil, fmt.Errorf("invalid tag name %q (must not begin with '-')", in.Tag)
	}
	if strings.HasPrefix(in.Target, "-") {
		return nil, fmt.Errorf("invalid target %q (must not begin with '-')", in.Target)
	}
	message := in.Message
	if message == "" {
		message = DefaultTagMessage
	}

	resolved, err := Resolve(ctx, in.Client, in.TaskID)
	if err != nil {
		return nil, err
	}

	mu := lockSourceRepo(resolved.SourceRepo)
	defer mu.Unlock()

	ref := "refs/tags/" + in.Tag
	if _, err := runGit(ctx, resolved.SourceRepo, "check-ref-format", ref); err != nil {
		return nil, fmt.Errorf("invalid tag name %q: %w", in.Tag, err)
	}
	if existingSHA, err := runGit(ctx, resolved.SourceRepo, "rev-parse", "--verify", ref); err == nil && strings.TrimSpace(existingSHA) != "" {
		return nil, fmt.Errorf("tag %q already exists locally at %s", in.Tag, strings.TrimSpace(existingSHA))
	}
	target := in.Target
	if target == "" {
		defaultBranch, err := DefaultBranch(ctx, resolved.SourceRepo)
		if err != nil {
			return nil, fmt.Errorf("determine default branch: %w", err)
		}
		target = "refs/remotes/origin/" + defaultBranch
	}
	sha, err := resolveObjectRef(ctx, resolved.SourceRepo, strings.TrimSuffix(target, "^{commit}")+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("invalid tag target %q: %w", target, err)
	}
	if err := refuseDogfoodPush(ctx, resolved.SourceRepo, target); err != nil {
		return nil, err
	}
	if err := refuseDogfoodOnlySource(ctx, resolved.SourceRepo, sha); err != nil {
		return nil, err
	}
	if remoteSHA, err := remoteTagSHA(ctx, resolved.SourceRepo, in.Tag); err != nil {
		return nil, err
	} else if remoteSHA != "" {
		return nil, fmt.Errorf("tag %q already exists on origin at %s", in.Tag, remoteSHA)
	}

	tagSigning, err := runGit(ctx, resolved.SourceRepo, "config", "--type=bool", "--default=false", "--get", "tag.gpgSign")
	if err != nil {
		return nil, fmt.Errorf("read Git tag signing policy: %w", err)
	}
	var signingEnv []string
	signFlag := "--no-sign"
	if strings.TrimSpace(tagSigning) == "true" {
		signingEnv, err = argusSigningEnv(ctx, in.TaskID)
		if err != nil {
			return nil, fmt.Errorf("sign tag %s: %w: %w", in.Tag, errAgentSigning, err)
		}
		signFlag = "--sign"
	}
	if out, err := runGitWithEnv(ctx, signingEnv, resolved.SourceRepo, "tag", "-a", signFlag, in.Tag, "-m", message, sha); err != nil {
		return nil, fmt.Errorf("tag -a %s: %w; log:\n%s", in.Tag, err, out)
	}

	// Use the fully-namespaced refspec so git cannot ambiguously match a
	// same-named branch on origin.
	pushRefspec := ref + ":" + ref
	if out, err := runGit(ctx, resolved.SourceRepo, "push", "origin", "--no-follow-tags", pushRefspec); err != nil {
		return nil, fmt.Errorf("push origin %s: %w; log:\n%s", pushRefspec, err, out)
	}

	return &TagResult{
		Tagged:  true,
		Tag:     in.Tag,
		SHA:     sha,
		Message: message,
	}, nil
}

// remoteTagSHA returns origin's SHA for the named tag via
// `git ls-remote --refs origin refs/tags/<tag>`, or "" when origin does not
// have it.
func remoteTagSHA(ctx context.Context, sourceRepo, tag string) (string, error) {
	ref := "refs/tags/" + tag
	out, err := runGit(ctx, sourceRepo, "ls-remote", "--refs", "origin", ref)
	if err != nil {
		return "", fmt.Errorf("ls-remote --refs origin %s: %w", ref, err)
	}
	return exactRemoteRefSHA(out, ref), nil
}
