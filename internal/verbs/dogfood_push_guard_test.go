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
		!strings.Contains(err.Error(), "unsigned") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("want one-line dogfood push refusal, got %v", err)
	}
}

// remoteHeads lists every branch on the bare remote with its SHA.
func remoteHeads(t *testing.T, bare string) string {
	t.Helper()
	return gitRunner(t)(bare, "for-each-ref", "refs/heads")
}

func TestPush_RefusesDogfoodBranch(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-push", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "dev", sha)
	upstream := filepath.Join(t.TempDir(), "upstream.git")
	g("", "init", "--bare", "-b", "main", upstream)
	g(src, "remote", "add", "upstream", upstream)
	before := remoteHeads(t, bare)

	for _, name := range []string{"dev", "refs/heads/dev", "heads/dev"} {
		for _, remote := range []string{"", "upstream"} {
			_, err := Push(context.Background(), client, "task-sd", PushOptions{Branch: name, Remote: remote, ForceWithLease: true})
			assertDogfoodPushRefused(t, err)
		}
	}
	if remoteHeads(t, bare) != before || remoteHeads(t, upstream) != "" {
		t.Fatal("a refused push changed a remote")
	}
	// Other branches still push.
	if _, err := Push(context.Background(), client, "task-sd", PushOptions{}); err != nil {
		t.Fatalf("push other branch: %v", err)
	}
	if remoteRef(t, bare, "argus/guard-push") != sha {
		t.Fatal("other branch did not reach origin")
	}
}

func TestPush_RefusesDogfoodAsSourceUnderAnotherName(t *testing.T) {
	src, wt, bare := setupRepoWithBareAndWorktree(t, "guard-source")
	client := stubArgus(t, src, wt)
	if err := os.WriteFile(filepath.Join(src, ".iris.toml"), []byte("schema_version = 1\ndogfood_branch = \"argus/guard-source\"\n[build]\ncommand = [\"true\"]\n[restart]\nmechanism = \"none\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := remoteHeads(t, bare)
	_, err := Push(context.Background(), client, "task-push", PushOptions{Branch: "innocent-name"})
	if err == nil || !strings.Contains(err.Error(), `refusing to push dogfood branch "argus/guard-source"`) {
		t.Fatalf("want refusal, got %v", err)
	}
	if remoteHeads(t, bare) != before {
		t.Fatal("dogfood commits reached origin")
	}
}

// dogfood_branch normally lives in .iris.local.toml, and .iris.toml may be
// absent from the host checkout.
func TestPush_RefusesDogfoodBranchFromLocalConfigOnly(t *testing.T) {
	src, wt, bare := setupRepoWithBareAndWorktree(t, "guard-local")
	client := stubArgus(t, src, wt)
	g := gitRunner(t)
	g(src, "branch", "dev", "main")
	local := filepath.Join(src, ".iris.local.toml")
	if err := os.WriteFile(local, []byte("dogfood_branch = \"dev\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := remoteHeads(t, bare)
	_, err := Push(context.Background(), client, "task-push", PushOptions{Branch: "dev"})
	assertDogfoodPushRefused(t, err)

	if err := os.WriteFile(local, []byte("dogfood_branch = \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Push(context.Background(), client, "task-push", PushOptions{})
	if err == nil || !strings.Contains(err.Error(), ".iris.local.toml") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("unreadable local config must refuse in one line, got %v", err)
	}
	if remoteHeads(t, bare) != before {
		t.Fatal("a refused push changed origin")
	}
}

func TestPublish_RefusesPushingDogfoodBeforeAnyUpdate(t *testing.T) {
	src, wt, bare, sha, client := setupDogfoodRepo(t, "guard-publish", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", sha)
	// Keep the worktree a fast-forward of dev so only the guard can refuse.
	g(wt, "commit", "--allow-empty", "-m", "ahead of dev")
	beforeHead, beforeRemote := headSHA(t, src), remoteHeads(t, bare)
	_, err := Publish(context.Background(), client, PublishInput{TaskID: "task-sd", Push: true})
	assertDogfoodPushRefused(t, err)
	if headSHA(t, src) != beforeHead || remoteHeads(t, bare) != beforeRemote {
		t.Fatal("refused publish mutated state")
	}
	// Without push, publishing onto dogfood still works.
	if _, err := Publish(context.Background(), client, PublishInput{TaskID: "task-sd"}); err != nil {
		t.Fatalf("publish without push: %v", err)
	}
}

func TestShipFeature_RefusesDogfoodBranch(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-ship", tomlDogfoodNone)
	gitRunner(t)(src, "branch", "dev", sha)
	// Never reach the real gh, even if the guard regresses.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	before := remoteHeads(t, bare)
	for _, via := range []string{"pr", "pr-auto"} {
		_, err := ShipFeature(context.Background(), client, "task-sd", ShipFeatureOpts{Branch: "dev", Via: via})
		assertDogfoodPushRefused(t, err)
	}
	if remoteHeads(t, bare) != before {
		t.Fatal("dogfood reached origin")
	}
}

func TestMergeToBranch_RefusesDogfoodEitherSide(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-merge", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "dev", sha)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	before := remoteHeads(t, bare)
	beforeLocal := g(src, "for-each-ref", "refs/heads")
	for _, tc := range [][2]string{
		{"dev", "argus/guard-merge"},
		{"refs/heads/dev", "argus/guard-merge"},
		{"integration", "dev"},
		{"integration", "refs/heads/dev"},
	} {
		_, err := MergeToBranch(context.Background(), client, "task-sd", tc[0], tc[1], MergeOptions{NoFF: true})
		assertDogfoodPushRefused(t, err)
	}
	if remoteHeads(t, bare) != before || g(src, "for-each-ref", "refs/heads") != beforeLocal {
		t.Fatal("refused merge mutated refs")
	}
	// A dry run pushes nothing.
	if _, err := MergeToBranch(context.Background(), client, "task-sd", "integration", "dev", MergeOptions{DryRun: true}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	// Other branches still merge and push.
	result, err := MergeToBranch(context.Background(), client, "task-sd", "integration", "argus/guard-merge", MergeOptions{NoFF: true})
	if err != nil || !result.Pushed || remoteRef(t, bare, "integration") != result.SHA {
		t.Fatalf("other branch: result=%+v err=%v", result, err)
	}
}

// A detached task worktree reports its branch as "HEAD", which in the host repo
// names whatever the host has checked out: dogfood, after a deploy.
func TestPush_RefusesDetachedWorktree(t *testing.T) {
	src, wt, bare, sha, client := setupDogfoodRepo(t, "guard-detached", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", sha)
	g(src, "commit", "--allow-empty", "-m", "dogfood only")
	g(wt, "checkout", "--detach")
	before := remoteHeads(t, bare)
	for _, name := range []string{"", "innocent"} {
		_, err := Push(context.Background(), client, "task-sd", PushOptions{Branch: name, ForceWithLease: true})
		if err == nil || !strings.Contains(err.Error(), "detached") {
			t.Fatalf("branch %q: want detached refusal, got %v", name, err)
		}
	}
	if remoteHeads(t, bare) != before {
		t.Fatalf("detached push reached origin:\n%s", remoteHeads(t, bare))
	}
}

// "dev:file" passes `rev-parse --verify refs/heads/dev:file` and is a
// source:destination refspec to `git push`.
func TestShipAndPush_RejectRefspecAsBranchName(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-refspec", tomlDogfoodNone)
	gitRunner(t)(src, "branch", "dev", sha)
	before := remoteHeads(t, bare)
	_, err := ShipFeature(context.Background(), client, "task-sd", ShipFeatureOpts{Branch: "dev:.iris.toml", Via: "pr", PRTitle: "t"})
	if err == nil || !strings.Contains(err.Error(), "invalid branch") {
		t.Fatalf("ship: want invalid branch, got %v", err)
	}
	_, err = Push(context.Background(), client, "task-sd", PushOptions{Branch: "x:dev"})
	if err == nil || !strings.Contains(err.Error(), "invalid branch") {
		t.Fatalf("push: want invalid branch, got %v", err)
	}
	if remoteHeads(t, bare) != before {
		t.Fatalf("refspec reached origin:\n%s", remoteHeads(t, bare))
	}
}

func TestMergeToBranch_RefusesDogfoodOnlyCommitsHoweverSpelled(t *testing.T) {
	src, _, bare, _, client := setupDogfoodRepo(t, "guard-spelled", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	g(src, "checkout", "-b", "dev", "main")
	g(src, "commit", "--allow-empty", "-m", "composite one")
	older := headSHA(t, src)
	g(src, "commit", "--allow-empty", "-m", "composite two")
	tip := headSHA(t, src)
	before := remoteHeads(t, bare)
	for _, source := range []string{
		"dev^0", "dev~0", "dev~1", "dev^{commit}", "dev@{0}", "main-worktree/HEAD",
		":/composite two", tip, tip[:12], older, "DEV", "refs/heads/DEV",
	} {
		result, err := MergeToBranch(context.Background(), client, "task-sd", "integration", source, MergeOptions{NoFF: true})
		// Some spellings do not resolve everywhere (DEV needs a
		// case-insensitive filesystem); none may succeed.
		if err == nil {
			t.Fatalf("source %q was merged and pushed: %+v", source, result)
		}
		if remoteHeads(t, bare) != before {
			t.Fatalf("source %q reached origin", source)
		}
	}
	_, err := MergeToBranch(context.Background(), client, "task-sd", "integration", tip, MergeOptions{NoFF: true})
	assertDogfoodPushRefused(t, err)
	_, err = MergeToBranch(context.Background(), client, "task-sd", "refs/heads/DEV", "main", MergeOptions{NoFF: true})
	assertDogfoodPushRefused(t, err)
}

// Deploying a finished feature commit directly puts it on dogfood without
// making it dogfood-only: it must stay mergeable.
func TestMergeToBranch_AllowsCommitAlsoOnAnotherBranch(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-shared", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "dev", sha)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	result, err := MergeToBranch(context.Background(), client, "task-sd", "integration", sha, MergeOptions{NoFF: true})
	if err != nil || !result.Pushed || remoteRef(t, bare, "integration") != result.SHA {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestRefuseDogfoodPush_FailsClosedOnUnreadableConfig(t *testing.T) {
	src := t.TempDir()
	gitRunner(t)(src, "init")
	if err := os.Mkdir(filepath.Join(src, ".iris.toml"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := refuseDogfoodPush(context.Background(), src, "feature")
	if err == nil || !strings.Contains(err.Error(), "cannot determine the dogfood branch") {
		t.Fatalf("want fail-closed refusal, got %v", err)
	}
}

// "main-worktree/HEAD" names the host's checkout: the scratch worktree detaches
// there and `git push` follows the name to refs/heads/dev.
func TestMergeToBranch_TargetMustBeARealBranch(t *testing.T) {
	src, _, bare, _, client := setupDogfoodRepo(t, "guard-target", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", "main")
	g(src, "commit", "--allow-empty", "-m", "dogfood only")
	before, beforeTip := remoteHeads(t, bare), headSHA(t, src)
	for _, dryRun := range []bool{false, true} {
		_, err := MergeToBranch(context.Background(), client, "task-sd", "main-worktree/HEAD", "argus/guard-target", MergeOptions{NoFF: true, DryRun: dryRun})
		if err == nil || !strings.Contains(err.Error(), "not a branch") {
			t.Fatalf("dry=%v: want not-a-branch refusal, got %v", dryRun, err)
		}
	}
	if remoteHeads(t, bare) != before || headSHA(t, src) != beforeTip {
		t.Fatal("refused target changed refs")
	}
}

// A composite replaced by a forced deploy is on no ref, but is still unsigned.
func TestMergeToBranch_RefusesReplacedComposite(t *testing.T) {
	src, _, bare, sha, client := setupDogfoodRepo(t, "guard-replaced", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "dev", sha)
	composed, err := DogfoodDeploy(context.Background(), client, "task-sd", DogfoodDeployOpts{Ref: "main", Compose: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetDogfood(context.Background(), client, "task-sd", SetDogfoodOpts{Sha: sha, Manifest: sampleManifest(), Force: true}); err != nil {
		t.Fatal(err)
	}
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	before := remoteHeads(t, bare)
	for _, source := range []string{composed.NewSHA, "dev@{1}"} {
		_, err := MergeToBranch(context.Background(), client, "task-sd", "integration", source, MergeOptions{NoFF: true})
		assertDogfoodPushRefused(t, err)
	}
	if remoteHeads(t, bare) != before {
		t.Fatal("replaced composite reached origin")
	}
	// A loose commit that was never on dogfood still merges.
	loose := strings.TrimSpace(g(src, "commit-tree", "-p", "main", "-m", "loose", "main^{tree}"))
	if _, err := MergeToBranch(context.Background(), client, "task-sd", "integration", loose, MergeOptions{NoFF: true}); err != nil {
		t.Fatalf("loose commit: %v", err)
	}
}

// A compose scratch branch left behind by a killed daemon must not make a
// composite look shared.
func TestRefuseDogfoodOnlySource_IgnoresComposeScratchBranch(t *testing.T) {
	src, _, _, _, _ := setupDogfoodRepo(t, "guard-scratch", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "checkout", "-b", "dev", "main")
	g(src, "commit", "--allow-empty", "-m", "composite")
	tip := headSHA(t, src)
	g(src, "branch", "iris-deploy-123", tip)
	assertDogfoodPushRefused(t, refuseDogfoodOnlySource(context.Background(), src, tip))
	// Still refused when the scratch branch is the only ref left holding it.
	g(src, "reset", "--hard", "HEAD^")
	assertDogfoodPushRefused(t, refuseDogfoodOnlySource(context.Background(), src, tip))
}

// A tag sharing the branch's name makes a short refspec ambiguous.
func TestPushAndShip_SameNamedTagStillPushesTheBranch(t *testing.T) {
	src, wt, bare, sha, client := setupDogfoodRepo(t, "guard-tag", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "tag", "argus/guard-tag", "main")
	if _, err := Push(context.Background(), client, "task-sd", PushOptions{}); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := remoteHeads(t, bare); !strings.Contains(got, "refs/heads/argus/guard-tag") || strings.Contains(got, "refs/heads/heads/") || remoteRef(t, bare, "refs/heads/argus/guard-tag") != sha {
		t.Fatalf("unexpected remote branches:\n%s", got)
	}
	if headSHA(t, wt) != sha {
		t.Fatal("worktree moved")
	}

	g(src, "branch", "feature", sha)
	g(src, "tag", "feature", "main")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The stub gh fails after the push, which is all this test needs.
	_, err := ShipFeature(context.Background(), client, "task-sd", ShipFeatureOpts{Branch: "feature", Via: "pr", PRTitle: "t"})
	if err == nil || !strings.Contains(err.Error(), "gh pr create") {
		t.Fatalf("ship: %v", err)
	}
	if remoteRef(t, bare, "refs/heads/feature") != sha {
		t.Fatalf("ship did not push the branch:\n%s", remoteHeads(t, bare))
	}
}
