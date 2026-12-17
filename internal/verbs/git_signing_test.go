package verbs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fake Argus helper follows Git's SSH signer interface. The marker in
// its output lets the tests identify the signer without using private keys.
func setupHostSigner(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "iris-test-account")
	argusDir := filepath.Join(home, ".argus")
	if err := os.Mkdir(argusDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileT(t, argusDir, "config.toml", `[git]
agent_commit_signing = "agent-key"
agent_signing_key = "op://test/agent"
`)
	writeSignerExecutable(t, bin, "op", `#!/bin/sh
test "$OP_SERVICE_ACCOUNT_TOKEN" = iris-test-account &&
test "$1" = read && test "$2" = 'op://test/agent/public key' || exit 1
printf '%s\n' 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'
`)
	writeSignerExecutable(t, bin, "argus", `#!/bin/sh
test "$1" = -Y && test "$2" = sign && test -n "$ARGUS_TASK_ID" || exit 1
for arg do data="$arg"; done
printf '%s\n' '-----BEGIN SSH SIGNATURE-----' 'iris-test-agent-signature' '-----END SSH SIGNATURE-----' > "$data.sig"
`)
	return bin
}

func writeSignerExecutable(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func configurePersonalSigner(t *testing.T, repo, bin string) {
	t.Helper()
	writeSignerExecutable(t, bin, "personal-signer", "#!/bin/sh\necho 'personal signer invoked' >&2\nexit 1\n")
	g := gitRunner(t)
	g(repo, "config", "gpg.format", "ssh")
	g(repo, "config", "gpg.ssh.program", filepath.Join(bin, "personal-signer"))
	g(repo, "config", "user.signingkey", "personal-key")
	g(repo, "config", "commit.gpgsign", "true")
}

func TestDogfoodComposeAgentSigning(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure string
	}{
		{name: "uses agent signer"},
		{name: "signer failure", failure: "signing service unavailable"},
		{name: "key lookup failure", failure: "could not resolve the SSH public key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			src, _, _, feature, client := setupDogfoodRepo(t, "signed-compose", tomlDogfoodNone)
			g := gitRunner(t)
			entry := headSHA(t, src)
			g(src, "branch", "dev", feature)
			stateDir, err := SourceRepoStateDir(canonicalize(src))
			if err != nil {
				t.Fatal(err)
			}
			manifest := sampleManifest()
			if err := WriteManifest(stateDir, manifest); err != nil {
				t.Fatal(err)
			}
			prior, err := ReadManifest(stateDir)
			if err != nil {
				t.Fatal(err)
			}

			bin := setupHostSigner(t)
			configurePersonalSigner(t, src, bin)
			switch tc.name {
			case "signer failure":
				writeSignerExecutable(t, bin, "argus", "#!/bin/sh\necho 'signing service unavailable' >&2\nexit 1\n")
			case "key lookup failure":
				writeSignerExecutable(t, bin, "op", "#!/bin/sh\nexit 1\n")
			}
			result, err := DogfoodDeploy(ctx, client, "task-sd", DogfoodDeployOpts{Ref: "main", Compose: true})
			if tc.failure == "" {
				if err != nil {
					t.Fatal(err)
				}
				if object := g(src, "cat-file", "commit", result.NewSHA); !strings.Contains(object, "iris-test-agent-signature") {
					t.Fatal("compose merge is missing the agent signature")
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "compose") || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("expected compose error containing %q, got %v", tc.failure, err)
				}
				if got := revParse(t, src, "refs/heads/dev"); got != feature || headSHA(t, src) != entry || currentBranchOrFail(t, src) != "main" {
					t.Fatal("signing failure changed the dogfood tip or host checkout")
				}
				after, err := ReadManifest(stateDir)
				if err != nil || !reflect.DeepEqual(after, prior) {
					t.Fatalf("signing failure changed the dogfood manifest: %v", err)
				}
			}
			if got := g(src, "status", "--porcelain"); got != "" {
				t.Fatalf("compose left a dirty tree: %s", got)
			}
			if got := g(src, "branch", "--list", composeScratchPrefix+"*"); got != "" {
				t.Fatalf("compose left a scratch branch: %s", got)
			}
		})
	}
}

func TestAnnotatedTagAgentSigning(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setting string
		broken  bool
	}{
		{name: "tag.gpgSign", setting: "tag.gpgSign"},
		{name: "unsigned tag with broken signer", broken: true},
		{name: "signed tag with broken signer", setting: "tag.gpgSign", broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, wt, bare := setupRepoWithBareAndWorktree(t, "agent-sign-tag")
			bin := setupHostSigner(t)
			configurePersonalSigner(t, src, bin)
			g := gitRunner(t)
			if tc.setting != "" {
				g(src, "config", tc.setting, "true")
			}
			if tc.broken {
				writeSignerExecutable(t, bin, "argus", "#!/bin/sh\necho 'signing service unavailable' >&2\nexit 1\n")
				if tc.setting == "" {
					writeSignerExecutable(t, bin, "op", "#!/bin/sh\nexit 1\n")
				}
			}
			const tag = "v1.0.0"
			ref := "refs/tags/" + tag
			_, err := Tag(context.Background(), TagInput{Client: stubArgus(t, src, wt), TaskID: "task-tag", Tag: tag})
			if tc.broken && tc.setting != "" {
				if err == nil || !strings.Contains(err.Error(), "signing service unavailable") {
					t.Fatalf("expected Argus signing failure, got %v", err)
				}
				if remoteRef(t, src, ref) != "" || remoteRef(t, bare, ref) != "" {
					t.Fatal("failed signing left a tag ref")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			object := g(bare, "cat-file", "tag", ref)
			if signed := strings.Contains(object, "iris-test-agent-signature"); signed != (tc.setting != "") {
				t.Fatalf("unexpected tag signing result: signed=%v", signed)
			}
		})
	}
}

func TestHostCommitSigning(t *testing.T) {
	ctx := context.Background()
	g := gitRunner(t)

	t.Run("cherry-pick overrides inherited signing", func(t *testing.T) {
		src, wt, _, commit, hotfix := setupCherryPickRepo(t, "agent-sign-pick")
		setupHostSigner(t)
		t.Setenv("GIT_CONFIG_COUNT", "2")
		t.Setenv("GIT_CONFIG_KEY_0", "user.signingkey")
		t.Setenv("GIT_CONFIG_VALUE_0", "personal-key")
		t.Setenv("GIT_CONFIG_KEY_1", "user.email")
		t.Setenv("GIT_CONFIG_VALUE_1", "commit-author@example.com")
		t.Setenv("GIT_CONFIG_PARAMETERS", "'commit.gpgsign'='false' 'gpg.ssh.program'='personal-signer'")
		result, err := CherryPick(ctx, CherryPickInput{Client: stubArgus(t, src, wt), TaskID: "t", Commit: commit, TargetBranch: hotfix})
		if err != nil {
			t.Fatal(err)
		}
		object := g(src, "cat-file", "commit", result.NewSHA)
		if !strings.Contains(object, "iris-test-agent-signature") || !strings.Contains(object, "commit-author@example.com") {
			t.Fatalf("expected a signed commit with inherited author config, got:\n%s", object)
		}
	})

	t.Run("default branch merge", func(t *testing.T) {
		src, wt := setupRepoWithWorktree(t, "agent-sign-main")
		setupHostSigner(t)
		result, err := MergeToMaster(ctx, stubArgus(t, src, wt), "t", MergeOptions{NoFF: true})
		if err != nil {
			t.Fatal(err)
		}
		if object := g(src, "cat-file", "commit", result.SHA); !strings.Contains(object, "iris-test-agent-signature") {
			t.Fatalf("expected a signed merge, got:\n%s", object)
		}
	})

	t.Run("integration branch merge", func(t *testing.T) {
		src, bare, target, source := setupIntegrationBranchRepo(t, "agent-sign-integration")
		setupHostSigner(t)
		result, err := MergeToBranch(ctx, stubArgus(t, src, src), "t", target, source, MergeOptions{NoFF: true})
		if err != nil {
			t.Fatal(err)
		}
		if object := g(bare, "cat-file", "commit", result.SHA); !strings.Contains(object, "iris-test-agent-signature") {
			t.Fatalf("expected a signed pushed merge, got:\n%s", object)
		}
	})

	t.Run("cherry-pick signer failure aborts", func(t *testing.T) {
		src, wt, _, commit, hotfix := setupCherryPickRepo(t, "agent-sign-failure")
		bin := setupHostSigner(t)
		writeSignerExecutable(t, bin, "argus", "#!/bin/sh\necho 'signing service unavailable' >&2\nexit 1\n")
		before := revParse(t, src, "refs/heads/"+hotfix)
		_, err := CherryPick(ctx, CherryPickInput{Client: stubArgus(t, src, wt), TaskID: "t", Commit: commit, TargetBranch: hotfix})
		if err == nil || !strings.Contains(err.Error(), "cherry-pick") || !strings.Contains(err.Error(), "signing service unavailable") {
			t.Fatalf("expected step and signer error, got %v", err)
		}
		if got := revParse(t, src, "refs/heads/"+hotfix); got != before {
			t.Fatalf("target moved from %s to %s after signing failed", before, got)
		}
		if got := g(src, "status", "--porcelain"); got != "" {
			t.Fatalf("cherry-pick left a dirty tree: %s", got)
		}
	})

	t.Run("default branch merge signer failure aborts", func(t *testing.T) {
		src, wt := setupRepoWithWorktree(t, "agent-sign-merge-failure")
		bin := setupHostSigner(t)
		writeSignerExecutable(t, bin, "argus", "#!/bin/sh\necho 'signing service unavailable' >&2\nexit 1\n")
		before := headSHA(t, src)
		_, err := MergeToMaster(ctx, stubArgus(t, src, wt), "t", MergeOptions{NoFF: true})
		if err == nil || !strings.Contains(err.Error(), "merge") || !strings.Contains(err.Error(), "signing service unavailable") {
			t.Fatalf("expected step and signer error, got %v", err)
		}
		if got := headSHA(t, src); got != before {
			t.Fatalf("default branch moved from %s to %s after signing failed", before, got)
		}
		if got := g(src, "status", "--porcelain"); got != "" {
			t.Fatalf("merge left a dirty tree: %s", got)
		}
	})

	t.Run("broken agent key blocks a commit but not a fast-forward or preview", func(t *testing.T) {
		src, wt := setupRepoWithWorktree(t, "agent-sign-missing")
		bin := setupHostSigner(t)
		writeSignerExecutable(t, bin, "op", "#!/bin/sh\nexit 1\n")
		client := stubArgus(t, src, wt)
		if _, err := MergeToMaster(ctx, client, "t", MergeOptions{DryRun: true, NoFF: true}); err != nil {
			t.Fatalf("preview should not require signing: %v", err)
		}
		if _, err := MergeToMaster(ctx, client, "t", MergeOptions{NoFF: true}); err == nil || !strings.Contains(err.Error(), "merge") || !strings.Contains(err.Error(), "public key") {
			t.Fatalf("expected actionable merge signing error, got %v", err)
		}
		if _, err := MergeToMaster(ctx, client, "t", MergeOptions{}); err != nil {
			t.Fatalf("fast-forward should not require signing: %v", err)
		}
	})

	t.Run("non-agent policy preserves git configuration", func(t *testing.T) {
		src, wt, _, commit, hotfix := setupCherryPickRepo(t, "agent-sign-inherit")
		setupHostSigner(t)
		writeFileT(t, filepath.Join(os.Getenv("HOME"), ".argus"), "config.toml", "[git]\nagent_commit_signing = 'unsigned'\n")
		result, err := CherryPick(ctx, CherryPickInput{Client: stubArgus(t, src, wt), TaskID: "t", Commit: commit, TargetBranch: hotfix})
		if err != nil {
			t.Fatal(err)
		}
		if object := g(src, "cat-file", "commit", result.NewSHA); strings.Contains(object, "gpgsig") {
			t.Fatalf("unexpected signature:\n%s", object)
		}
	})

	t.Run("replay signing failure is distinct from a patch conflict", func(t *testing.T) {
		src, _, _, commit, _ := setupCherryPickRepo(t, "agent-sign-replay")
		bin := setupHostSigner(t)
		base := headSHA(t, src)
		layered := []LayeredEntry{{Name: "feature/replay", SHA: commit}}
		tip, conflict, err := replayLayered(ctx, src, "t", base, layered)
		if err != nil || conflict != nil {
			t.Fatalf("replay failed: conflict=%+v, err=%v", conflict, err)
		}
		if object := g(src, "cat-file", "commit", tip); !strings.Contains(object, "iris-test-agent-signature") {
			t.Fatalf("expected a signed replay commit, got:\n%s", object)
		}
		writeSignerExecutable(t, bin, "argus", "#!/bin/sh\necho 'signing service unavailable' >&2\nexit 1\n")
		_, conflict, err = replayLayered(ctx, src, "t", base, layered)
		if conflict != nil || !errors.Is(err, errAgentSigning) || !strings.Contains(err.Error(), "feature/replay") {
			t.Fatalf("expected a named signing failure, got conflict=%+v, err=%v", conflict, err)
		}
	})
}
