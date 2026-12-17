package verbs

import (
	"context"
	"fmt"
	"strings"

	"github.com/anutron/iris/internal/hostexec"
)

// runDeploymentGit bounds each git step in an already-detached deployment.
// WaitDelay also bounds inherited output pipes after timeout or process exit.
// A separate budget per command leaves the build/restart budgets independent.
func runDeploymentGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runDeploymentGitWithEnv(ctx, nil, dir, args...)
}

func runDeploymentGitWithEnv(ctx context.Context, env []string, dir string, args ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, gitTransferTimeout(dir))
	defer cancel()
	cmd := hostexec.CommandContext(commandCtx, env, "git", append([]string{"-C", dir}, args...)...)
	cmd.WaitDelay = gitTransferWaitDelay
	out, err := cmd.CombinedOutput()
	if commandCtx.Err() != nil {
		err = commandCtx.Err()
	}
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), err
}
