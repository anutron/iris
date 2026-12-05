package verbs

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deployToml builds a cross-reload .iris.toml whose build/restart/hooks append
// their name to $LOG so tests can assert ordering. Hook bodies are given as
// shell snippets; "" omits the key.
func deployToml(log, build, restart, pre, post, rollback, extra string) string {
	hook := func(key, body string) string {
		if body == "" {
			return ""
		}
		return key + " = [\"sh\", \"-c\", '" + body + "']\n"
	}
	return "schema_version = 1\n" +
		"[build]\ncommand = [\"sh\", \"-c\", '" + build + "']\n" +
		"[restart]\nmechanism = \"exec\"\ncommand = [\"sh\", \"-c\", '" + restart + "']\n" +
		"[deploy]\n" + hook("pre", pre) + hook("post", post) + hook("rollback", rollback) + extra
}

func readLog(t *testing.T, p string) string {
	t.Helper()
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func reloadDeploy(t *testing.T, body string) (*ReloadResult, error) {
	t.Helper()
	src, client := reloadFixture(t, body, false)
	return Reload(context.Background(), client, ReloadInput{NoPull: true, Path: src, Caller: "cli"})
}

func TestDeployHooks_NoTableUnchanged(t *testing.T) {
	res, err := reloadDeploy(t, `schema_version = 1
[build]
command = ["true"]
[restart]
mechanism = "none"
`)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if res.Deploy != nil {
		t.Fatalf("expected no deploy report, got %+v", res.Deploy)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), `"deploy"`) {
		t.Fatalf("result JSON must not mention deploy without a [deploy] table: %s", raw)
	}
}

func TestDeployHooks_EmptyTableUnchanged(t *testing.T) {
	res, err := reloadDeploy(t, `schema_version = 1
[build]
command = ["true"]
[restart]
mechanism = "none"
[deploy]
timeout_seconds = 5
`)
	if err != nil || res.Deploy != nil {
		t.Fatalf("a [deploy] table with no hooks must be a no-op: res=%+v err=%v", res.Deploy, err)
	}
}

func TestDeployHooks_SuccessRunsInOrder(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log, "echo restart >> "+log,
		"echo pre >> "+log, "echo post >> "+log, "echo rollback >> "+log, ""))
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := readLog(t, log); got != "pre\nbuild\nrestart\npost" {
		t.Fatalf("order = %q", got)
	}
	d := res.Deploy
	if d == nil || d.Status != DeployOK || d.Pre.Status != HookOK || d.Post.Status != HookOK || d.Rollback.Status != HookSkipped {
		t.Fatalf("report = %+v", d)
	}
	if d.Pre.ExitCode == nil || *d.Pre.ExitCode != 0 {
		t.Fatalf("pre exit code = %v", d.Pre.ExitCode)
	}
	if st, err := os.Stat(d.Dir); err != nil || !st.IsDir() || !filepath.IsAbs(d.Dir) {
		t.Fatalf("deploy dir %q not an absolute existing dir: %v", d.Dir, err)
	}
}

func TestDeployHooks_PreFailureAbortsBeforeBuild(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log, "echo restart >> "+log,
		"echo pre >> "+log+"; echo backup-broke; exit 9", "echo post >> "+log, "echo rollback >> "+log, ""))
	if err == nil {
		t.Fatal("expected pre failure")
	}
	if got := readLog(t, log); got != "pre" {
		t.Fatalf("nothing but pre may run, got %q", got)
	}
	d := res.Deploy
	if d == nil || d.Status != DeployPreFailed || d.Pre.Status != HookFailed || d.Rollback.Status != HookSkipped || d.Post.Status != HookSkipped {
		t.Fatalf("report = %+v", d)
	}
	if d.Pre.ExitCode == nil || *d.Pre.ExitCode != 9 || !strings.Contains(d.Pre.Output, "backup-broke") {
		t.Fatalf("pre outcome = %+v", d.Pre)
	}
	if !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeployHooks_PostFailureRollsBackAndStillFails(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log, "echo restart >> "+log,
		"echo pre >> "+log, "echo post >> "+log+"; exit 3", "echo rollback >> "+log, ""))
	if err == nil {
		t.Fatal("deploy must be failed when post failed, even though rollback succeeded")
	}
	if got := readLog(t, log); got != "pre\nbuild\nrestart\npost\nrollback" {
		t.Fatalf("order = %q", got)
	}
	d := res.Deploy
	if d.Status != DeployRolledBack || d.Post.Status != HookFailed || d.Rollback.Status != HookOK {
		t.Fatalf("report = %+v", d)
	}
	if !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("err = %v", err)
	}
	entries, _ := ReadAudit(AuditReadOpts{})
	if len(entries) != 1 || entries[0].Outcome != "failure" || entries[0].Deploy == nil || entries[0].Deploy.Status != DeployRolledBack {
		t.Fatalf("audit = %+v", entries)
	}
}

func TestDeployHooks_RollbackFailureReportedLoudlyNoLoop(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log, "echo restart >> "+log,
		"echo pre >> "+log, "exit 1", "echo rollback >> "+log+"; echo restore-broke; exit 4", ""))
	if err == nil || !strings.Contains(err.Error(), "ROLLBACK ALSO FAILED") {
		t.Fatalf("err = %v", err)
	}
	if got := readLog(t, log); strings.Count(got, "rollback") != 1 {
		t.Fatalf("rollback must run exactly once, log = %q", got)
	}
	d := res.Deploy
	if d.Status != DeployRollbackFailed || d.Rollback.Status != HookFailed || d.Rollback.ExitCode == nil || *d.Rollback.ExitCode != 4 || !strings.Contains(d.Rollback.Output, "restore-broke") {
		t.Fatalf("report = %+v", d)
	}
}

func TestDeployHooks_BuildFailureAfterPreRollsBack(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log+"; exit 2", "echo restart >> "+log,
		"echo pre >> "+log, "echo post >> "+log, "echo rollback >> "+log, ""))
	if err == nil {
		t.Fatal("expected build failure")
	}
	if got := readLog(t, log); got != "pre\nbuild\nrollback" {
		t.Fatalf("order = %q (restart/post must not run)", got)
	}
	if res.Deploy.Status != DeployRolledBack || res.Deploy.Post.Status != HookSkipped {
		t.Fatalf("report = %+v", res.Deploy)
	}
}

func TestDeployHooks_RestartFailureAfterPreRollsBack(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	res, err := reloadDeploy(t, deployToml(log,
		"echo build >> "+log, "echo restart >> "+log+"; exit 5",
		"echo pre >> "+log, "echo post >> "+log, "echo rollback >> "+log, ""))
	if err == nil {
		t.Fatal("expected restart failure")
	}
	if got := readLog(t, log); got != "pre\nbuild\nrestart\nrollback" {
		t.Fatalf("order = %q", got)
	}
	if res.Deploy.Status != DeployRolledBack {
		t.Fatalf("report = %+v", res.Deploy)
	}
}

func TestDeployHooks_RollbackSkippedWhenPreNotDeclaredButBuildFails(t *testing.T) {
	// No pre hook: nothing was backed up, but rollback is still declared and
	// "pre succeeded" is vacuously true, so the user's rollback runs.
	log := filepath.Join(t.TempDir(), "log")
	_, err := reloadDeploy(t, deployToml(log, "exit 1", "true", "", "", "echo rollback >> "+log, ""))
	if err == nil || readLog(t, log) != "rollback" {
		t.Fatalf("err=%v log=%q", err, readLog(t, log))
	}
}

func TestDeployHooks_EnvAndCwd(t *testing.T) {
	out := filepath.Join(t.TempDir(), "env.txt")
	script := `echo "dir=$IRIS_DEPLOY_DIR" >> ` + out + `; echo "id=$IRIS_DEPLOY_ID" >> ` + out +
		`; echo "sha=$IRIS_DEPLOY_SHA" >> ` + out + `; echo "cwd=$(pwd -P)" >> ` + out +
		`; echo backup > "$IRIS_DEPLOY_DIR/backup.txt"`
	rb := `echo "rb_dir=$IRIS_DEPLOY_DIR" >> ` + out + `; cat "$IRIS_DEPLOY_DIR/backup.txt" >> ` + out + `; echo "rb_cwd=$(pwd -P)" >> ` + out
	src, client := reloadFixture(t, deployToml("", "true", "true", script, "exit 1", rb, ""), false)
	res, err := Reload(context.Background(), client, ReloadInput{NoPull: true, Path: src, Caller: "cli"})
	if err == nil {
		t.Fatal("post fails, deploy must fail")
	}
	got := readLog(t, out)
	d := res.Deploy
	wantSrc, _ := filepath.EvalSymlinks(src)
	for _, want := range []string{
		"dir=" + d.Dir, "id=" + d.ID, "sha=" + d.SHA, "cwd=" + wantSrc,
		"rb_dir=" + d.Dir, "backup", "rb_cwd=" + wantSrc,
	} {
		if !strings.Contains(got, want+"\n") && !strings.HasSuffix(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if len(d.SHA) != 40 || d.ID == "" {
		t.Fatalf("sha/id = %q/%q", d.SHA, d.ID)
	}
	if _, err := os.Stat(filepath.Join(d.Dir, "backup.txt")); err != nil {
		t.Fatalf("deploy dir must be kept after the deploy: %v", err)
	}
}

func TestDeployHooks_Timeout(t *testing.T) {
	start := time.Now()
	res, err := reloadDeploy(t, deployToml("", "true", "true", "sleep 20", "", "", "timeout_seconds = 1\n"))
	if err == nil {
		t.Fatal("expected timeout")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("timeout not enforced promptly: %v", time.Since(start))
	}
	if !strings.Contains(res.Deploy.Pre.Error, "timed out after 1s") {
		t.Fatalf("pre = %+v", res.Deploy.Pre)
	}
}

func TestDeployHooks_OutputTruncatedToTail(t *testing.T) {
	res, err := reloadDeploy(t, deployToml("", "true", "true", "i=1; while [ $i -le 50 ]; do echo line$i; i=$((i+1)); done; exit 1", "", "", ""))
	if err == nil {
		t.Fatal("expected failure")
	}
	o := res.Deploy.Pre.Output
	if strings.Contains(o, "line30\n") || !strings.HasSuffix(o, "line50") || strings.Count(o, "\n") != deployHookOutputLines-1 {
		t.Fatalf("output tail wrong (%d lines): %q", strings.Count(o, "\n")+1, o)
	}
}

func TestDeployHooks_RelativeScriptRunsInCheckout(t *testing.T) {
	src, client := reloadFixture(t, `schema_version = 1
[build]
command = ["true"]
[restart]
mechanism = "none"
[deploy]
pre = ["scripts/hook.sh", "backup", "--yes"]
`, false)
	if err := os.MkdirAll(filepath.Join(src, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "scripts", "hook.sh"), []byte("#!/bin/sh\necho \"args=$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := gitRunner(t)
	g(src, "add", "scripts")
	g(src, "commit", "-m", "hook script")
	res, err := Reload(context.Background(), client, ReloadInput{NoPull: true, Path: src, Caller: "cli"})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !strings.Contains(res.Deploy.Pre.Output, "args=backup --yes") {
		t.Fatalf("pre = %+v", res.Deploy.Pre)
	}
}

func TestDeployHooks_HooksAreLogged(t *testing.T) {
	logs := captureLogs(t)
	if _, err := reloadDeploy(t, deployToml("", "true", "true", "true", "true", "", "")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hook=pre", "hook=post", "deploy_id="} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log missing %q:\n%s", want, logs.String())
		}
	}
}
