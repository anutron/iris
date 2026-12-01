package hostrollout

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHostRollout(t *testing.T) {
	for _, tc := range []struct {
		name          string
		wantExit      int
		wantCommands  []string
		wantFinalStep string
	}{
		{"pass", 0, []string{"pull", "install-dev", "kickstart"}, "Verify restarted Iris daemon exited 0"},
		{"pull-failure", 41, []string{"pull"}, "git pull --ff-only origin main exited 41"},
		{"restart-failure", 42, []string{"pull", "install-dev", "kickstart"}, "launchctl kickstart exited 42"},
		{"stale-pid", 1, []string{"pull", "install-dev", "kickstart"}, "Verify restarted Iris daemon exited 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			stubs := map[string]string{
				"git": `
case "$3" in
	symbolic-ref) printf 'main\n' ;;
	status) ;;
	pull)
		[ "$4 $5 $6" = "--ff-only origin main" ] || exit 99
		printf 'pull\n' >> "$HOME/commands"
		[ "$CASE" != pull-failure ] || exit 41 ;;
	*) exit 99 ;;
esac
`,
				"make": `
[ "$3" = install-dev ] || exit 99
printf 'install-dev\n' >> "$HOME/commands"
`,
				"launchctl": `
[ "$1 $2" = "kickstart -k" ] || exit 99
case "$3" in gui/*/com.anutron.iris) ;; *) exit 99 ;; esac
printf 'kickstart\n' >> "$HOME/commands"
[ "$CASE" != restart-failure ] || exit 42
touch "$HOME/restarted"
`,
				"iris": `
[ "$1" = status ] || exit 99
if [ -f "$HOME/restarted" ] && [ "$CASE" != stale-pid ]; then
	printf 'iris: running (pid 102)\n'
else
	printf 'iris: running (pid 101)\n'
fi
`,
				"sleep": "exit 0\n",
			}
			for name, body := range stubs {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("../host-rollout.sh", "/fixture/host-checkout")
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+":/usr/bin:/bin", "CASE="+tc.name)
			out, err := cmd.CombinedOutput()
			exit := 0
			if err != nil {
				exitErr, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatal(err)
				}
				exit = exitErr.ExitCode()
			}
			if exit != tc.wantExit {
				t.Fatalf("exit %d, want %d: %s", exit, tc.wantExit, out)
			}
			logs, err := filepath.Glob(filepath.Join(home, ".sketch", "logs", "iris-rollout-*Z.log"))
			if err != nil || len(logs) != 1 {
				t.Fatalf("want one UTC rollout log, got %v: %v", logs, err)
			}
			outcome := "PASS"
			if exit != 0 {
				outcome = "FAIL"
			}
			if !strings.HasPrefix(string(out), outcome) || !strings.Contains(string(out), logs[0]) {
				t.Fatalf("unexpected terminal output: %s", out)
			}
			log, err := os.ReadFile(logs[0])
			if err != nil || !strings.Contains(string(log), tc.wantFinalStep) || !strings.Contains(string(log), outcome) {
				t.Fatalf("unexpected log: %s (%v)", log, err)
			}
			commands, err := os.ReadFile(filepath.Join(home, "commands"))
			if err != nil || !reflect.DeepEqual(strings.Fields(string(commands)), tc.wantCommands) {
				t.Fatalf("unexpected command sequence: %s (%v)", commands, err)
			}
		})
	}
}
