package verbs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertDogfoodPushRefused(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), `refusing to push dogfood branch "dev"`) ||
		!strings.Contains(err.Error(), "must never reach a remote") {
		t.Fatalf("want dogfood push refusal, got %v", err)
	}
}

// setupGuardRepo configures dogfood_branch = "dev", checked out on the host (as
// after a deploy) with one commit no other ref holds.
func setupGuardRepo(t *testing.T, slug string) (src, wt, bare, composite string) {
	t.Helper()
	setAuditDir(t)
	src, wt, bare = setupRepoWithBareAndWorktree(t, slug)
	writeLocalConfig(t, src, "dogfood_branch = \"dev\"\n")
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", "main")
	g(src, "commit", "--allow-empty", "-m", "composite")
	return src, wt, bare, headSHA(t, src)
}

func writeLocalConfig(t *testing.T, src, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(src, ".iris.local.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// allRefs lists every ref in a repository with its object ID.
func allRefs(t *testing.T, repo string) string {
	t.Helper()
	return gitRunner(t)(repo, "for-each-ref")
}

// stubFailingGH keeps a regressed guard from ever reaching the real gh.
func stubFailingGH(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPush_RefusesDogfoodBranch(t *testing.T) {
	src, wt, bare, _ := setupGuardRepo(t, "guard-push")
	client := stubArgus(t, src, wt)
	before := allRefs(t, bare)
	for _, remote := range []string{"", "origin"} {
		_, err := Push(context.Background(), client, "task-push", PushOptions{Branch: "dev", Remote: remote, ForceWithLease: true})
		assertDogfoodPushRefused(t, err)
	}
	if allRefs(t, bare) != before {
		t.Fatal("a refused push changed origin")
	}
	if _, err := Push(context.Background(), client, "task-push", PushOptions{}); err != nil {
		t.Fatalf("other branches must still push: %v", err)
	}
}

func TestPushRef_RefusesDogfoodHoweverSpelled(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-ref")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	before := allRefs(t, bare)
	for _, opts := range []PushRefOptions{
		{Source: "dev", Destination: "refs/heads/innocent"},
		{Source: "refs/heads/dev", Destination: "refs/tags/v1"},
		{Source: "main", Destination: "refs/heads/dev"},
		{Source: "main", Destination: "refs/heads/DEV"},
		{Source: "HEAD", Destination: "refs/heads/innocent"},
		{Source: "dev^{commit}", Destination: "refs/heads/innocent"},
		{Source: composite, Destination: "refs/heads/innocent"},
	} {
		_, err := PushRef(context.Background(), client, "task-push", opts)
		assertDogfoodPushRefused(t, err)
	}
	// A composite replaced on dogfood is on no ref but is still dogfood-only.
	g(src, "reset", "--hard", "HEAD^")
	_, err := PushRef(context.Background(), client, "task-push", PushRefOptions{Source: composite, Destination: "refs/heads/innocent"})
	assertDogfoodPushRefused(t, err)
	if allRefs(t, bare) != before {
		t.Fatal("a refused push changed origin")
	}
}

func TestPushRef_RefusesCommitStackedOnComposite(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-stacked")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	g(wt, "checkout", "--detach", composite)
	g(wt, "commit", "--allow-empty", "-m", "on top")
	before := allRefs(t, bare)
	_, err := PushRef(context.Background(), client, "task-push", PushRefOptions{Source: headSHA(t, wt), Destination: "refs/heads/innocent"})
	assertDogfoodPushRefused(t, err)
	if allRefs(t, bare) != before {
		t.Fatal("the composite reached origin")
	}
}

func TestPublish_RefusesPushingCompositeUnderAnotherName(t *testing.T) {
	src, wt, bare, sha, client := setupDogfoodRepo(t, "guard-publish-other", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "feature", sha)
	g(src, "checkout", "-b", "dev", sha)
	g(src, "commit", "--allow-empty", "-m", "composite")
	composite := headSHA(t, src)
	g(src, "checkout", "feature")
	g(wt, "checkout", "--detach", composite)
	before := allRefs(t, bare)
	for _, reset := range []bool{false, true} {
		_, err := Publish(context.Background(), client, PublishInput{TaskID: "task-sd", Push: true, Reset: reset})
		assertDogfoodPushRefused(t, err)
	}
	if allRefs(t, bare) != before || headSHA(t, src) != sha {
		t.Fatal("refused publish mutated state")
	}
}

func TestPushRef_AllowsCommitAlsoOnAnotherBranch(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-shared")
	client := stubArgus(t, src, wt)
	gitRunner(t)(src, "branch", "feature", composite)
	if _, err := PushRef(context.Background(), client, "task-push", PushRefOptions{Source: composite, Destination: "refs/heads/feature"}); err != nil {
		t.Fatalf("shared commit must push: %v", err)
	}
	if remoteRef(t, bare, "refs/heads/feature") != composite {
		t.Fatal("feature did not reach origin")
	}
}

// A dogfood branch that already leaked must not make its commits look shared.
func TestRefuseDogfoodOnlySource_IgnoresRemoteDogfoodAndScratchRefs(t *testing.T) {
	src, _, _, composite := setupGuardRepo(t, "guard-leaked")
	g := gitRunner(t)
	g(src, "update-ref", "refs/remotes/origin/dev", composite)
	g(src, "branch", composeScratchPrefix+"123", composite)
	assertDogfoodPushRefused(t, refuseDogfoodOnlySource(context.Background(), src, composite))
}

func TestTag_RefusesDogfoodCommit(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-tagverb")
	client := stubArgus(t, src, wt)
	before, beforeLocal := allRefs(t, bare), allRefs(t, src)
	for _, target := range []string{"dev", composite} {
		_, err := Tag(context.Background(), TagInput{Client: client, TaskID: "task-push", Tag: "v1", Target: target})
		assertDogfoodPushRefused(t, err)
	}
	if allRefs(t, bare) != before || allRefs(t, src) != beforeLocal {
		t.Fatal("refused tag mutated refs")
	}
}

func TestPublish_RefusesPushingDogfoodBeforeAnyUpdate(t *testing.T) {
	src, wt, bare, sha, client := setupDogfoodRepo(t, "guard-publish", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", sha)
	// Keep the worktree a fast-forward of dev so only the guard can refuse.
	g(wt, "commit", "--allow-empty", "-m", "ahead of dev")
	beforeHead, beforeRemote := headSHA(t, src), allRefs(t, bare)
	_, err := Publish(context.Background(), client, PublishInput{TaskID: "task-sd", Push: true})
	assertDogfoodPushRefused(t, err)
	if headSHA(t, src) != beforeHead || allRefs(t, bare) != beforeRemote {
		t.Fatal("refused publish mutated state")
	}
}

func TestShipFeature_RefusesDogfoodBranch(t *testing.T) {
	src, wt, bare, _ := setupGuardRepo(t, "guard-ship")
	client := stubArgus(t, src, wt)
	stubFailingGH(t)
	before := allRefs(t, bare)
	for _, via := range []string{"pr", "pr-auto"} {
		_, err := ShipFeature(context.Background(), client, "task-push", ShipFeatureOpts{Branch: "dev", Via: via, PRTitle: "t"})
		assertDogfoodPushRefused(t, err)
	}
	// "dev:path" passes rev-parse and is a source:destination refspec to push.
	writeLocalConfig(t, src, "dogfood_branch = \"dev\"\n")
	g := gitRunner(t)
	if err := os.WriteFile(filepath.Join(src, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g(src, "add", "f")
	g(src, "commit", "-m", "file")
	_, err := ShipFeature(context.Background(), client, "task-push", ShipFeatureOpts{Branch: "dev:f", Via: "pr", PRTitle: "t"})
	if err == nil || !strings.Contains(err.Error(), "invalid branch") {
		t.Fatalf("want invalid branch, got %v", err)
	}
	if allRefs(t, bare) != before {
		t.Fatal("dogfood reached origin")
	}
}

func TestMergeToBranch_RefusesDogfood(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-merge")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	before := allRefs(t, bare)
	for _, tc := range [][2]string{
		{"integration", "dev"},
		{"integration", "dev^0"},
		{"integration", composite},
		{"dev", "argus/guard-merge"},
	} {
		_, err := MergeToBranch(context.Background(), client, "task-push", tc[0], tc[1], MergeOptions{NoFF: true})
		assertDogfoodPushRefused(t, err)
	}
	// "main-worktree/HEAD" names the host checkout, which git push would
	// follow to refs/heads/dev.
	_, err := MergeToBranch(context.Background(), client, "task-push", "main-worktree/HEAD", "argus/guard-merge", MergeOptions{NoFF: true})
	if err == nil || !strings.Contains(err.Error(), "not a branch") {
		t.Fatalf("want not-a-branch refusal, got %v", err)
	}
	if allRefs(t, bare) != before || headSHA(t, src) != composite {
		t.Fatal("refused merge mutated refs")
	}
}

// ORIG_HEAD is per worktree: unset on the host, but in the scratch worktree it
// names the local target tip that the reset to origin just left.
func TestMergeToBranch_ChecksWhatTheMergeResolves(t *testing.T) {
	src, wt, bare, composite := setupGuardRepo(t, "guard-resolve")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	g(src, "branch", "-f", "integration", composite)
	before := allRefs(t, bare)
	_, err := MergeToBranch(context.Background(), client, "task-push", "integration", "ORIG_HEAD", MergeOptions{NoFF: true})
	assertDogfoodPushRefused(t, err)
	if allRefs(t, bare) != before {
		t.Fatal("the composite reached origin")
	}
}

func TestCompleteTask_RefusesDogfoodTaskBranch(t *testing.T) {
	src, wt, bare := setupRepoWithBareAndWorktree(t, "guard-complete")
	client := stubArgus(t, src, wt)
	writeLocalConfig(t, src, "dogfood_branch = \"argus/guard-complete\"\n")
	before, beforeMain := allRefs(t, bare), headSHA(t, src)
	_, err := CompleteTask(context.Background(), client, "task-push", CompleteTaskOptions{})
	if err == nil || !strings.Contains(err.Error(), `refusing to push dogfood branch "argus/guard-complete"`) {
		t.Fatalf("want refusal, got %v", err)
	}
	if allRefs(t, bare) != before || headSHA(t, src) != beforeMain {
		t.Fatal("refused complete_task mutated refs")
	}
}

// Tag, not Push: Push's auth lookup already rejects a broken local config.
func TestTag_FailsClosedOnUnparseableLocalConfig(t *testing.T) {
	src, wt, bare := setupRepoWithBareAndWorktree(t, "guard-broken")
	client := stubArgus(t, src, wt)
	writeLocalConfig(t, src, "dogfood_branch = \n")
	before := allRefs(t, bare)
	_, err := Tag(context.Background(), TagInput{Client: client, TaskID: "task-push", Tag: "v1"})
	if err == nil || !strings.Contains(err.Error(), "cannot determine the dogfood branch") {
		t.Fatalf("unreadable local config must refuse, got %v", err)
	}
	if allRefs(t, bare) != before {
		t.Fatal("a refused tag changed origin")
	}
}
