package verbs

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestPushRef_ExactReleaseRefs(t *testing.T) {
	t.Parallel()
	src, wt, bare := setupRepoWithBareAndWorktree(t, "push-ref-release")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	release := headSHA(t, wt)
	main := remoteRef(t, bare, "refs/heads/main")
	g(bare, "update-ref", "refs/heads/production", main)
	g(src, "tag", "-am", "release", "v1.63.0", release)
	tag := remoteRef(t, src, "refs/tags/v1.63.0")
	// Host defaults must not publish accompanying tags or skip the named ref.
	g(src, "config", "push.followTags", "true")
	g(src, "config", "push.recurseSubmodules", "only")

	for _, tc := range []struct{ source, destination, before, after string }{
		{release, "refs/heads/release", "", release},
		{"v1.63.0^{commit}", "refs/heads/production", main, release},
		{"refs/tags/v1.63.0^{commit}", "refs/heads/main", main, release},
		{"refs/tags/v1.63.0", "refs/tags/published", "", tag},
	} {
		t.Run(tc.destination, func(t *testing.T) {
			result, err := PushRef(context.Background(), client, "task", PushRefOptions{
				Source: tc.source, Destination: tc.destination,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !result.Pushed || result.BeforeSHA != tc.before || result.AfterSHA != tc.after || result.Remote != "origin" {
				t.Fatalf("unexpected result %+v", result)
			}
			if got := remoteRef(t, bare, tc.destination); got != tc.after {
				t.Fatalf("remote SHA = %q, want %q", got, tc.after)
			}
		})
	}
	if remoteRef(t, bare, "refs/tags/v1.63.0") != "" {
		t.Fatal("push published an unrelated tag through push.followTags")
	}
}

func TestPushRef_RewriteRequiresMatchingLease(t *testing.T) {
	t.Parallel()
	src, wt, bare := setupRepoWithBareAndWorktree(t, "push-ref-lease")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	root := remoteRef(t, bare, "refs/heads/main")
	old := headSHA(t, wt)
	destination := "refs/heads/production"
	g(wt, "push", "origin", "HEAD:"+destination)
	g(wt, "commit", "--allow-empty", "--amend", "-m", "rewritten")
	rewritten := headSHA(t, wt)

	opts := PushRefOptions{Source: rewritten, Destination: destination}
	for _, tc := range []struct {
		force        bool
		expect, want string
	}{
		{false, "", "non-fast-forward"},
		{true, root, "stale info"},
	} {
		opts.ForceWithLease, opts.ExpectedSHA = tc.force, tc.expect
		if _, err := PushRef(context.Background(), client, "task", opts); err == nil ||
			!strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "[other_failure]") {
			t.Fatalf("want classified %s error, got %v", tc.want, err)
		}
		if got := remoteRef(t, bare, destination); got != old {
			t.Fatalf("rejected push changed remote to %s", got)
		}
	}
	opts.ForceWithLease, opts.ExpectedSHA = true, old
	result, err := PushRef(context.Background(), client, "task", opts)
	if err != nil || result.BeforeSHA != old || result.AfterSHA != rewritten {
		t.Fatalf("explicit lease: result %+v, error %v", result, err)
	}
	opts.Source, opts.ExpectedSHA = old, ""
	result, err = PushRef(context.Background(), client, "task", opts)
	if err != nil || result.BeforeSHA != rewritten || result.AfterSHA != old {
		t.Fatalf("observed lease: result %+v, error %v", result, err)
	}
}

func TestPushRef_UsesNamedRemotePushURL(t *testing.T) {
	t.Parallel()
	src, wt, fetchRepo := setupRepoWithBareAndWorktree(t, "push-ref-pushurl")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	pushRepo := filepath.Join(t.TempDir(), "push.git")
	g("", "init", "--bare", pushRepo)
	g(src, "remote", "add", "upstream", fetchRepo)
	g(src, "remote", "set-url", "--push", "upstream", pushRepo)
	g(src, "config", "remote.upstream.mirror", "true")
	opts := PushRefOptions{
		Source: headSHA(t, wt), Destination: "refs/heads/main", Remote: "upstream",
	}
	result, err := PushRef(context.Background(), client, "task", opts)
	if err != nil || result.BeforeSHA != "" || result.AfterSHA != opts.Source || result.Remote != "upstream" {
		t.Fatalf("want SHAs from push URL: result %+v, error %v", result, err)
	}
	if remoteRef(t, pushRepo, opts.Destination) != opts.Source || remoteRef(t, fetchRepo, opts.Destination) == opts.Source {
		t.Fatal("push did not update only the configured push URL")
	}
	if remoteRef(t, pushRepo, "refs/heads/argus/push-ref-pushurl") != "" {
		t.Fatal("explicit push honored the remote's mirror configuration")
	}

	g(src, "remote", "set-url", "--add", "--push", "upstream", fetchRepo)
	result, err = PushRef(context.Background(), client, "task", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Endpoints) != 2 || result.Endpoints[0] != result.PushRefObservation ||
		result.Endpoints[0].BeforeSHA != opts.Source || result.Endpoints[1].BeforeSHA == opts.Source ||
		result.Endpoints[0].AfterSHA != opts.Source || result.Endpoints[1].AfterSHA != opts.Source {
		t.Fatalf("unexpected endpoint observations: %+v", result)
	}
}

func TestPushRef_RejectsInvalidInputs(t *testing.T) {
	t.Parallel()
	src, wt, bare := setupRepoWithBareAndWorktree(t, "push-ref-invalid")
	client := stubArgus(t, src, wt)
	goodSource, goodDest := headSHA(t, wt), "refs/heads/release"
	for _, tc := range []struct {
		source, dest, remote, want string
	}{
		{goodSource, goodDest, "https://example.invalid/owner/repo", "remote"},
		{goodSource, goodDest, "missing", "remote"},
		{goodSource, goodDest, "--repo=other", "remote"},
		{"--all", goodDest, "", "source"},
		{"HEAD:refs/heads/main", goodDest, "", "source"},
		{"+" + goodSource, goodDest, "", "source"},
		{goodSource, "-release", "", "destination"},
		{goodSource, "refs/heads/release*", "", "destination"},
	} {
		_, err := PushRef(context.Background(), client, "task", PushRefOptions{
			Source: tc.source, Destination: tc.dest, Remote: tc.remote,
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: want %s error, got %v", tc, tc.want, err)
		}
	}
	if remoteRef(t, bare, goodDest) != "" {
		t.Fatal("invalid input created the destination")
	}
}
