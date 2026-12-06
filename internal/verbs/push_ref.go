package verbs

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/anutron/iris/internal/argus"
)

// PushRefOptions identifies a single ref update on a configured Git remote.
type PushRefOptions struct {
	Source         string `json:"source"`
	Destination    string `json:"destination"`
	Remote         string `json:"remote,omitempty"`
	ForceWithLease bool   `json:"force_with_lease,omitempty"`
	ExpectedSHA    string `json:"expected_sha,omitempty"`
}

type PushRefObservation struct {
	BeforeSHA string `json:"before_sha"`
	AfterSHA  string `json:"after_sha"`
}

type PushRefResult struct {
	Pushed      bool   `json:"pushed"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Remote      string `json:"remote"`
	PushRefObservation
	Endpoints []PushRefObservation `json:"endpoints,omitempty"`
}

// PushRef pushes a single resolved object to an exact remote branch or tag.
func PushRef(ctx context.Context, client *argus.Client, taskID string, opts PushRefOptions) (*PushRefResult, error) {
	if opts.Remote == "" {
		opts.Remote = "origin"
	}
	if strings.HasPrefix(opts.Remote, "-") || strings.Contains(opts.Remote, ":") {
		return nil, fmt.Errorf("invalid remote name %q: use a configured remote name without a leading dash", opts.Remote)
	}
	if opts.Source == "" || strings.HasPrefix(opts.Source, "-") {
		return nil, fmt.Errorf("invalid source %q: a ref or SHA without a leading dash is required", opts.Source)
	}
	if !strings.HasPrefix(opts.Destination, "refs/heads/") && !strings.HasPrefix(opts.Destination, "refs/tags/") {
		return nil, fmt.Errorf("invalid destination %q: expected refs/heads/<name> or refs/tags/<name>", opts.Destination)
	}
	if opts.ExpectedSHA != "" && !opts.ForceWithLease {
		return nil, fmt.Errorf("expected_sha requires force_with_lease")
	}

	resolved, err := Resolve(ctx, client, taskID)
	if err != nil {
		return nil, err
	}
	repo := resolved.SourceRepo
	mu := lockSourceRepo(repo)
	defer mu.Unlock()
	MarkRunStarted(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if _, err := runGit(ctx, repo, "check-ref-format", opts.Destination); err != nil {
		return nil, fmt.Errorf("invalid destination ref %q: %w", opts.Destination, err)
	}
	sourceSHA, err := resolveObjectRef(ctx, repo, opts.Source)
	if err != nil {
		return nil, fmt.Errorf("invalid source %q: %w", opts.Source, err)
	}
	// Both names, then the commit itself: the source may spell the dogfood
	// composite as "HEAD", "dev^{commit}" or a SHA.
	if err := refuseDogfoodPush(ctx, repo, opts.Source, opts.Destination); err != nil {
		return nil, err
	}
	if err := refuseDogfoodOnlySource(ctx, repo, sourceSHA); err != nil {
		return nil, err
	}
	if opts.ExpectedSHA != "" {
		if _, err := hex.DecodeString(opts.ExpectedSHA); err != nil || len(opts.ExpectedSHA) != len(sourceSHA) {
			return nil, fmt.Errorf("expected_sha must be a full Git object ID")
		}
		opts.ExpectedSHA = strings.ToLower(opts.ExpectedSHA)
	}
	urls, err := runGit(ctx, repo, "remote", "get-url", "--push", "--all", "--", opts.Remote)
	if err != nil {
		return nil, fmt.Errorf("unknown git remote %q in source repo %s", opts.Remote, repo)
	}
	endpoints := strings.Split(strings.TrimSuffix(urls, "\n"), "\n")
	timeout := gitTransferTimeout(repo)
	observations := make([]PushRefObservation, len(endpoints))
	for i, endpoint := range endpoints {
		if endpoint == "" {
			return nil, fmt.Errorf("git remote %q has an empty push URL at endpoint %d", opts.Remote, i+1)
		}
		observations[i].BeforeSHA, err = observePushRef(ctx, repo, timeout, opts.Remote, endpoint, opts.Destination)
		if err != nil {
			return nil, fmt.Errorf("read %s on %s (push endpoint %d) before push: %w", opts.Destination, opts.Remote, i+1, err)
		}
	}

	pushArgs := []string{"push", opts.Remote, "--no-follow-tags", "--recurse-submodules=no"}
	if opts.ForceWithLease {
		expected := opts.ExpectedSHA
		if expected == "" {
			expected = observations[0].BeforeSHA
		}
		for i, observation := range observations {
			if observation.BeforeSHA != expected {
				return nil, &GitTransferError{
					Op: "push", Reason: GitTransferOtherFailure,
					Err: fmt.Errorf("stale info: %s on %s (push endpoint %d) is at %q, expected %q",
						opts.Destination, opts.Remote, i+1, observation.BeforeSHA, expected),
				}
			}
		}
		pushArgs = append(pushArgs, "--force-with-lease="+opts.Destination+":"+expected)
	}
	pushArgs = append(pushArgs, sourceSHA+":"+opts.Destination)
	if _, err := runGitSingleRefPush(ctx, repo, timeout, pushArgs...); err != nil {
		return nil, fmt.Errorf("push %s to %s on %s: %w", opts.Source, opts.Destination, opts.Remote, err)
	}

	for i, endpoint := range endpoints {
		observations[i].AfterSHA, err = observePushRef(ctx, repo, timeout, opts.Remote, endpoint, opts.Destination)
		if err != nil {
			return nil, fmt.Errorf("push to %s succeeded, but reading %s afterward (push endpoint %d) failed: %w",
				opts.Remote, opts.Destination, i+1, err)
		}
	}
	result := &PushRefResult{
		Pushed: true, Source: opts.Source, Destination: opts.Destination, Remote: opts.Remote,
		PushRefObservation: observations[0],
	}
	if len(observations) > 1 {
		result.Endpoints = observations
	}
	return result, nil
}

// resolveObjectRef accepts ref names, object IDs, and an optional commit peel.
// The resulting object ID can be used in a refspec without changing its syntax.
func resolveObjectRef(ctx context.Context, repo, ref string) (string, error) {
	name := strings.TrimSuffix(ref, "^{commit}")
	if name == "" || strings.HasPrefix(name, "-") {
		return "", fmt.Errorf("expected a ref or SHA without a leading dash")
	}
	if _, err := runGit(ctx, repo, "check-ref-format", "--allow-onelevel", name); err != nil {
		return "", fmt.Errorf("invalid ref name: %w", err)
	}
	if ref == name {
		ref += "^{object}"
	}
	sha, err := runGit(ctx, repo, "rev-parse", "--verify", "--end-of-options", ref)
	if err != nil {
		return "", err
	}
	sha = strings.TrimSpace(sha)
	if _, err := hex.DecodeString(sha); err != nil || (len(sha) != 40 && len(sha) != 64) {
		return "", fmt.Errorf("Git did not resolve a single object ID: %s", sha)
	}
	return sha, nil
}

func observePushRef(ctx context.Context, repo string, timeout time.Duration, remote, endpoint, ref string) (string, error) {
	out, err := runGitPushEndpointRead(ctx, repo, timeout, remote, endpoint, ref)
	if err != nil {
		return "", err
	}
	return exactRemoteRefSHA(out, ref), nil
}

func exactRemoteRefSHA(output, ref string) string {
	for _, line := range strings.Split(output, "\n") {
		sha, name, ok := strings.Cut(line, "\t")
		if ok && name == ref {
			return sha
		}
	}
	return ""
}
