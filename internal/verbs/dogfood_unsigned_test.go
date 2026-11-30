package verbs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requireFailingSigner makes src (and its linked worktrees) require SSH commit
// signing through a stub that records each call and fails like a locked
// 1Password. It returns invoked, which reports whether the stub ever ran.
//
// GIT_CONFIG_COUNT is zeroed so an ambient GIT_CONFIG_KEY_n override (argus
// sandboxes force commit.gpgsign=false that way) cannot make these tests pass
// vacuously. Because of t.Setenv, callers must not use t.Parallel.
func requireFailingSigner(t *testing.T, src string) (invoked func() bool) {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_CONFIG_PARAMETERS", "")
	dir := t.TempDir()
	marker := filepath.Join(dir, "invoked")
	stub := filepath.Join(dir, "signer")
	script := "#!/bin/sh\necho x >> '" + marker + "'\necho '1Password: failed to fill whole buffer' >&2\nexit 1\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	g := gitRunner(t)
	for _, kv := range [][2]string{
		{"commit.gpgsign", "true"},
		{"gpg.format", "ssh"},
		{"gpg.ssh.program", stub},
		{"user.signingkey", "key::ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAItest"},
	} {
		g(src, "config", kv[0], kv[1])
	}
	return func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}
}

func readGitConfig(t *testing.T, src string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(src, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertSigningFailure(t *testing.T, err error, invoked func() bool) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "failed to fill whole buffer") {
		t.Fatalf("want signing failure, got %v", err)
	}
	if !invoked() {
		t.Fatal("signer was not invoked")
	}
}

func TestDogfoodDeploy_ComposeIgnoresRequiredSigning(t *testing.T) {
	src, _, _, sha, client := setupDogfoodRepo(t, "unsigned-compose", tomlDogfoodNone)
	g := gitRunner(t)
	g(src, "branch", "dev", sha)
	invoked := requireFailingSigner(t, src)
	before := readGitConfig(t, src)

	result, err := DogfoodDeploy(context.Background(), client, "task-sd", DogfoodDeployOpts{Ref: "main", Compose: true})
	if err != nil {
		t.Fatalf("compose with unavailable signer: %v", err)
	}
	if parents := strings.Fields(g(src, "rev-list", "--parents", "-n", "1", result.NewSHA)); len(parents) != 3 {
		t.Fatalf("not a merge commit: %v", parents)
	}
	if strings.Contains(g(src, "cat-file", "commit", result.NewSHA), "gpgsig") {
		t.Fatal("composite commit is signed")
	}
	if invoked() {
		t.Fatal("compose invoked the signer")
	}
	if after := readGitConfig(t, src); after != before {
		t.Fatalf("git config changed:\n%s", after)
	}
}

func TestReplayLayered_IgnoresRequiredSigning(t *testing.T) {
	src, wt, _ := setupRepoWithBareAndWorktree(t, "unsigned-recompose")
	g := gitRunner(t)
	writeRecomposeFile(t, wt, "layer", "layer\n")
	g(wt, "add", "layer")
	g(wt, "commit", "-m", "layer")
	layer := headSHA(t, wt)
	// Advance the base so the replay must write a new commit.
	g(src, "commit", "--allow-empty", "-m", "new base")
	base := headSHA(t, src)
	invoked := requireFailingSigner(t, src)

	tip, conflict, err := replayLayered(context.Background(), src, base, []LayeredEntry{{Name: "layer", SHA: layer}})
	if err != nil || conflict != nil {
		t.Fatalf("replay: conflict=%+v err=%v", conflict, err)
	}
	if tip == base || strings.Contains(g(src, "cat-file", "commit", tip), "gpgsig") {
		t.Fatalf("expected a new unsigned commit, got %s", tip)
	}
	if invoked() {
		t.Fatal("recompose invoked the signer")
	}
}

func TestCherryPick_StillSigns(t *testing.T) {
	for _, target := range []string{"integration", "dev"} {
		t.Run(target, func(t *testing.T) {
			// iris_cherry_pick is a general verb: it signs even onto dogfood.
			src, wt, _, _, client := setupDogfoodRepo(t, "signed-pick", tomlDogfoodNone)
			g := gitRunner(t)
			g(src, "branch", target, "main")
			writeRecomposeFile(t, wt, "pick", "pick\n")
			g(wt, "add", "pick")
			g(wt, "commit", "-m", "pick me")
			sha := headSHA(t, wt)
			invoked := requireFailingSigner(t, src)
			_, err := CherryPick(context.Background(), CherryPickInput{Client: client, TaskID: "task-sd", Commit: sha, TargetBranch: target})
			assertSigningFailure(t, err, invoked)
		})
	}
}

func TestMergeToMaster_StillSigns(t *testing.T) {
	src, wt := setupRepoWithWorktree(t, "signed-master")
	client := stubArgus(t, src, wt)
	invoked := requireFailingSigner(t, src)
	_, err := MergeToMaster(context.Background(), client, "task-sign", MergeOptions{NoFF: true})
	assertSigningFailure(t, err, invoked)
}

func TestMergeToBranch_StillSigns(t *testing.T) {
	src, wt, bare := setupRepoWithBareAndWorktree(t, "signed-branch")
	g := gitRunner(t)
	g(src, "branch", "integration", "main")
	g(src, "push", "origin", "integration")
	client := stubArgus(t, src, wt)
	before := remoteRef(t, bare, "integration")
	invoked := requireFailingSigner(t, src)
	_, err := MergeToBranch(context.Background(), client, "task-sign", "integration", "argus/signed-branch", MergeOptions{NoFF: true})
	assertSigningFailure(t, err, invoked)
	if remoteRef(t, bare, "integration") != before {
		t.Fatal("remote moved after signing failure")
	}
}
