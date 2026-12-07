package verbs

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anutron/iris/internal/config"
	"github.com/anutron/iris/internal/secrets"
)

// Covers export-op-bootstrap-to-hooks's secrets-resolution delta, "Op
// bootstrap export to project subprocesses": a configured [secrets.op]
// bootstrap reaches every subprocess iris runs on a project's behalf, and is
// absent when unconfigured or unresolvable. The bootstrap resolves through
// env:// so no test touches the Keychain or 1Password.
//
// Not t.Parallel(): t.Setenv forbids it.

const (
	opTarget   = "IRIS_TEST_OP_SA_TOKEN"
	opSourceEV = "IRIS_TEST_OP_BOOTSTRAP_SRC"
	opToken    = "sa-token-7c1f"
	opLocal    = "[secrets.op]\nbootstrap_source = \"env://" + opSourceEV + "\"\nbootstrap_target = \"" + opTarget + "\"\n"
)

// opSetup resets resolver state, clears any ambient target value and, when
// token != "", makes the bootstrap source resolvable.
func opSetup(t *testing.T, token string) {
	t.Helper()
	secrets.ResetMemoCache()
	t.Cleanup(secrets.ResetMemoCache)
	t.Setenv(opTarget, "")
	os.Unsetenv(opTarget)
	if token != "" {
		t.Setenv(opSourceEV, token)
	} else {
		t.Setenv(opSourceEV, "")
		os.Unsetenv(opSourceEV)
	}
}

// opProbe is a hook body that appends "<name> tok=[<target value>]" to log.
func opProbe(log, name string) string {
	return "echo " + name + " tok=[$" + opTarget + "] >> " + log
}

// opReloadToml declares every reload-path subprocess (pre_flight, deploy
// pre/post/rollback, build, exec restart, verify), each recording what it
// saw. postExit makes the deploy post hook fail so rollback runs.
func opReloadToml(log string, postExit int, buildEnv string) string {
	argv := func(name string) string {
		return `["sh", "-c", "` + opProbe(log, name) + `"]`
	}
	post := `["sh", "-c", "` + opProbe(log, "post") + `; exit ` + strconv.Itoa(postExit) + `"]`
	return "schema_version = 1\n" +
		"[pre_flight]\ncommand = " + argv("pre_flight") + "\n" +
		"[verify]\ncommand = " + argv("verify") + "\n" +
		"[build]\ncommand = " + argv("build") + "\n" + buildEnv +
		"[restart]\nmechanism = \"exec\"\ncommand = " + argv("restart") + "\n" +
		"[deploy]\npre = " + argv("deploy_pre") + "\npost = " + post + "\nrollback = " + argv("rollback") + "\n"
}

func opReload(t *testing.T, toml string, local string) error {
	t.Helper()
	src, client := reloadFixture(t, toml, false)
	if local != "" {
		writeFileT(t, src, config.IrisLocalTomlFilename, local)
	}
	_, err := Reload(context.Background(), client, ReloadInput{NoPull: true, Path: src, Caller: "cli"})
	return err
}

func assertOpLog(t *testing.T, log string, want map[string]string) {
	t.Helper()
	got := readLog(t, log)
	for name, val := range want {
		line := name + " tok=[" + val + "]"
		if !strings.Contains(got+"\n", line+"\n") {
			t.Fatalf("expected %q in hook log; got:\n%s", line, got)
		}
	}
}

func everyReloadHook(val string) map[string]string {
	return map[string]string{
		"pre_flight": val, "deploy_pre": val, "build": val,
		"restart": val, "post": val, "verify": val,
	}
}

func TestOpBootstrap_ReachesEveryReloadSubprocess(t *testing.T) {
	opSetup(t, opToken)
	log := filepath.Join(t.TempDir(), "log")
	if err := opReload(t, opReloadToml(log, 0, ""), opLocal); err != nil {
		t.Fatalf("reload: %v", err)
	}
	assertOpLog(t, log, everyReloadHook(opToken))
}

func TestOpBootstrap_ReachesRollbackHook(t *testing.T) {
	opSetup(t, opToken)
	log := filepath.Join(t.TempDir(), "log")
	if err := opReload(t, opReloadToml(log, 3, ""), opLocal); err == nil {
		t.Fatal("expected the failed post hook to fail the reload")
	}
	assertOpLog(t, log, map[string]string{"post": opToken, "rollback": opToken})
}

func TestOpBootstrap_UnconfiguredExportsNothing(t *testing.T) {
	opSetup(t, opToken) // resolvable, but no [secrets.op] declared
	log := filepath.Join(t.TempDir(), "log")
	if err := opReload(t, opReloadToml(log, 0, ""), ""); err != nil {
		t.Fatalf("reload: %v", err)
	}
	assertOpLog(t, log, everyReloadHook(""))
}

func TestOpBootstrap_FailedResolveLeavesUnsetAndStillRuns(t *testing.T) {
	opSetup(t, "") // configured, but the source is unset
	buf := captureLogs(t)
	log := filepath.Join(t.TempDir(), "log")
	if err := opReload(t, opReloadToml(log, 0, ""), opLocal); err != nil {
		t.Fatalf("a failed bootstrap must not block the reload: %v", err)
	}
	assertOpLog(t, log, everyReloadHook(""))
	if !strings.Contains(buf.String(), "op bootstrap failed to resolve") || !strings.Contains(buf.String(), opTarget) {
		t.Fatalf("expected a warning naming the target, got log: %s", buf.String())
	}
}

func TestOpBootstrap_BuildEnvExplicitValueWins(t *testing.T) {
	opSetup(t, opToken)
	log := filepath.Join(t.TempDir(), "log")
	buildEnv := "[build.env]\n" + opTarget + " = \"explicit-build-value\"\n"
	if err := opReload(t, opReloadToml(log, 0, buildEnv), opLocal); err != nil {
		t.Fatalf("reload: %v", err)
	}
	assertOpLog(t, log, map[string]string{"build": "explicit-build-value", "restart": opToken})
}

func TestOpBootstrap_SecretsEnvExplicitValueWins(t *testing.T) {
	opSetup(t, opToken)
	t.Setenv("IRIS_TEST_OP_EXPLICIT_SRC", "explicit-secret-value")
	log := filepath.Join(t.TempDir(), "log")
	local := opLocal + "[secrets.env]\n" + opTarget + " = \"env://IRIS_TEST_OP_EXPLICIT_SRC\"\n"
	if err := opReload(t, opReloadToml(log, 0, ""), local); err != nil {
		t.Fatalf("reload: %v", err)
	}
	assertOpLog(t, log, everyReloadHook("explicit-secret-value"))
}

func TestOpBootstrap_OverridesAmbientValue(t *testing.T) {
	opSetup(t, opToken)
	t.Setenv(opTarget, "ambient-value")
	log := filepath.Join(t.TempDir(), "log")
	if err := opReload(t, opReloadToml(log, 0, ""), opLocal); err != nil {
		t.Fatalf("reload: %v", err)
	}
	assertOpLog(t, log, everyReloadHook(opToken))
	if os.Getenv(opTarget) != "ambient-value" {
		t.Fatal("iris's own environment must be untouched")
	}
}

func TestOpBootstrap_ReachesPublishSubprocesses(t *testing.T) {
	opSetup(t, opToken)
	log := filepath.Join(t.TempDir(), "log")
	toml := deployToml(log, opProbe(log, "build"), opProbe(log, "restart"),
		opProbe(log, "deploy_pre"), opProbe(log, "post"), "", "")
	src, _, client := publishFixture(t, "op-bootstrap", toml)
	writeFileT(t, src, config.IrisLocalTomlFilename, opLocal)
	if _, err := Publish(context.Background(), client, PublishInput{TaskID: "task-op-bootstrap", Caller: "test"}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	assertOpLog(t, log, map[string]string{"deploy_pre": opToken, "build": opToken, "restart": opToken, "post": opToken})
}

func opWorktreeScript(t *testing.T, name string, local string, shared bool) (src, wt string) {
	t.Helper()
	src, wt = setupRepoWithWorktree(t, name)
	if shared {
		writeFileT(t, src, config.IrisTomlFilename, "schema_version = 1\n")
	}
	if local != "" {
		writeFileT(t, src, config.IrisLocalTomlFilename, local)
	}
	body := "#!/usr/bin/env bash\necho \"tok=[$" + opTarget + "]\"\n"
	writeExecScript(t, filepath.Join(wt, "script", "iris-check"), body)
	writeExecScript(t, filepath.Join(wt, "script", "iris-build"), body)
	return src, wt
}

func TestOpBootstrap_RunChecksAndRunBuild(t *testing.T) {
	for _, tc := range []struct {
		name, token, local, want string
		shared                   bool
	}{
		{"configured", opToken, opLocal, opToken, true},
		{"local file only", opToken, opLocal, opToken, false},
		{"unconfigured", opToken, "", "", true},
		{"failed", "", opLocal, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opSetup(t, tc.token)
			src, wt := opWorktreeScript(t, "op-"+strings.ReplaceAll(tc.name, " ", "-"), tc.local, tc.shared)
			client := stubArgus(t, src, wt)

			chk, err := RunChecks(context.Background(), client, "task-op", RunChecksOptions{Check: "lint"})
			if err != nil {
				t.Fatalf("run checks: %v", err)
			}
			if !strings.Contains(chk.Output, "tok=["+tc.want+"]") {
				t.Fatalf("run_checks saw %q, want tok=[%s]", chk.Output, tc.want)
			}
			bld, err := RunBuild(context.Background(), client, "task-op", RunBuildOptions{})
			if err != nil {
				t.Fatalf("run build: %v", err)
			}
			if !strings.Contains(bld.Output, "tok=["+tc.want+"]") {
				t.Fatalf("run_build saw %q, want tok=[%s]", bld.Output, tc.want)
			}
		})
	}
}

func TestOpBootstrap_MergeToMasterPostMerge(t *testing.T) {
	for _, tc := range []struct {
		name, token, local, want string
	}{
		{"configured", opToken, opLocal, opToken},
		{"unconfigured", opToken, "", ""},
		{"failed", "", opLocal, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opSetup(t, tc.token)
			src, wt := setupRepoWithWorktree(t, "op-pm-"+tc.name)
			writeIrisTomlPostMerge(t, src, []string{"sh", "-c", "echo tok=[$" + opTarget + "]"})
			if tc.local != "" {
				writeFileT(t, src, config.IrisLocalTomlFilename, tc.local)
			}
			client := stubArgus(t, src, wt)
			res, err := MergeToMaster(context.Background(), client, "task-op-pm", MergeOptions{NoFF: true})
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			if res.PostMerge == nil || !strings.Contains(res.PostMerge.Stdout, "tok=["+tc.want+"]") {
				t.Fatalf("post_merge = %+v, want tok=[%s]", res.PostMerge, tc.want)
			}
		})
	}
}

func TestOpBootstrap_MergeToBranchPostMerge(t *testing.T) {
	opSetup(t, opToken)
	src, _, target, sourceBranch := setupIntegrationBranchRepo(t, "op-mtb")
	writeIrisTomlPostMergeOnBranch(t, src, target, []string{"sh", "-c", "echo tok=[$" + opTarget + "]"})
	writeFileT(t, src, config.IrisLocalTomlFilename, opLocal)
	client := stubArgus(t, src, src)
	res, err := MergeToBranch(context.Background(), client, "task-op-mtb", target, sourceBranch, MergeOptions{NoFF: true})
	if err != nil {
		t.Fatalf("merge to branch: %v", err)
	}
	if res.PostMerge == nil || !strings.Contains(res.PostMerge.Stdout, "tok=["+opToken+"]") {
		t.Fatalf("post_merge = %+v, want the bootstrap token", res.PostMerge)
	}
}
