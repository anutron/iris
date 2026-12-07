package verbs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/anutron/iris/internal/config"
	"github.com/anutron/iris/internal/secrets"
)

// Hook outcome statuses reported in DeployReport.
const (
	HookOK      = "ok"
	HookFailed  = "failed"
	HookSkipped = "skipped"
)

// Overall DeployReport statuses.
const (
	DeployOK             = "ok"
	DeployPreFailed      = "pre_failed"  // aborted before anything changed
	DeployFailed         = "failed"      // build/restart/post failed, no rollback ran
	DeployRolledBack     = "rolled_back" // build/restart/post failed, rollback succeeded
	DeployRollbackFailed = "rollback_failed"
)

// deployHookOutputLines bounds the output tail reported per hook.
const deployHookOutputLines = 20

// HookOutcome is one hook's result in the tool response.
type HookOutcome struct {
	Status     string   `json:"status"`
	Command    []string `json:"command,omitempty"`
	ExitCode   *int     `json:"exit_code,omitempty"`
	DurationMS int64    `json:"duration_ms"`
	Output     string   `json:"output,omitempty"` // last ~20 lines
	Error      string   `json:"error,omitempty"`
}

// DeployReport is attached to reload/publish results when `[deploy]` declares
// at least one hook. Absent entirely when there is no `[deploy]` table.
type DeployReport struct {
	ID       string      `json:"id"`
	Dir      string      `json:"dir"`
	SHA      string      `json:"sha"`
	Status   string      `json:"status"`
	Pre      HookOutcome `json:"pre"`
	Post     HookOutcome `json:"post"`
	Rollback HookOutcome `json:"rollback"`
}

// deployRun drives the hooks of one deploy. A nil *deployRun (no `[deploy]`
// hooks configured) makes every method a no-op, so the call sites in
// reload/publish stay branch-free and behavior without the table is unchanged.
type deployRun struct {
	cfg     *config.DeployBlock
	repo    string
	env     []string
	timeout time.Duration
	preRan  bool // pre succeeded: rollback is now eligible
	Report  DeployReport
}

// newDeployRun creates the per-deploy directory and report. Returns (nil, nil)
// when no hook is configured. sc is the source repo's local `[secrets]`
// overlay: its `[secrets.op]` bootstrap is exported into every hook's
// environment (see secrets.BootstrapEnv); a failed resolve leaves it unset.
func newDeployRun(ctx context.Context, cfg *config.DeployBlock, repo, sha string, sc config.SecretsBlock) (*deployRun, error) {
	if !cfg.Configured() {
		return nil, nil
	}
	base, err := AuditDir()
	if err != nil {
		return nil, fmt.Errorf("deploy dir: %w", err)
	}
	var rnd [3]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, fmt.Errorf("deploy id: %w", err)
	}
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	id := fmt.Sprintf("%s-%s-%s", time.Now().UTC().Format("20060102T150405Z"), short, hex.EncodeToString(rnd[:]))
	dir := filepath.Join(base, "deploys", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create deploy dir %s: %w", dir, err)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	d := &deployRun{
		cfg: cfg, repo: repo,
		timeout: time.Duration(cfg.ResolvedTimeoutSeconds()) * time.Second,
		env: append([]string{
			"IRIS_DEPLOY_DIR=" + dir,
			"IRIS_DEPLOY_ID=" + id,
			"IRIS_DEPLOY_SHA=" + sha,
		}, secrets.BootstrapEnv(ctx, sc, nil)...),
	}
	d.Report = DeployReport{
		ID: id, Dir: dir, SHA: sha, Status: DeployOK,
		Pre: skipped(cfg.Pre), Post: skipped(cfg.Post), Rollback: skipped(cfg.Rollback),
	}
	return d, nil
}

func skipped(argv []string) HookOutcome {
	return HookOutcome{Status: HookSkipped, Command: argv}
}

// run executes one hook argv in the checkout and records its outcome.
func (d *deployRun) run(ctx context.Context, name string, argv []string) HookOutcome {
	out := HookOutcome{Command: argv}
	if len(argv) == 0 {
		out.Status = HookSkipped
		return out
	}
	start := time.Now()
	output, err := runArgvDir(ctx, d.repo, d.timeout, d.env, argv[0], argv[1:]...)
	out.DurationMS = time.Since(start).Milliseconds()
	out.Output = tailLines(output, deployHookOutputLines)
	if err == nil {
		out.Status = HookOK
		zero := 0
		out.ExitCode = &zero
	} else {
		out.Status = HookFailed
		out.Error = err.Error()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code := ee.ExitCode()
			out.ExitCode = &code
		}
		if errors.Is(err, context.DeadlineExceeded) {
			out.Error = fmt.Sprintf("hook timed out after %s", d.timeout)
		}
	}
	args := []any{"deploy_id", d.Report.ID, "hook", name, "status", out.Status, "duration_ms", out.DurationMS, "cmd", argv, "repo", d.repo}
	if out.ExitCode != nil {
		args = append(args, "exit_code", *out.ExitCode)
	}
	if out.Error != "" {
		args = append(args, "error", out.Error)
	}
	if out.Status == HookOK {
		slog.Info("deploy hook", args...)
	} else {
		slog.Error("deploy hook", args...)
	}
	return out
}

// Pre runs the pre hook. A failure leaves nothing to roll back.
func (d *deployRun) Pre(ctx context.Context) error {
	if d == nil || len(d.cfg.Pre) == 0 {
		if d != nil {
			d.preRan = true
		}
		return nil
	}
	d.Report.Pre = d.run(ctx, "pre", d.cfg.Pre)
	if d.Report.Pre.Status != HookOK {
		d.Report.Status = DeployPreFailed
		return fmt.Errorf("deploy pre hook failed (nothing was changed): %s; output:\n%s", d.Report.Pre.Error, d.Report.Pre.Output)
	}
	d.preRan = true
	return nil
}

// Post runs the post hook after restart; failure is a failed deploy.
func (d *deployRun) Post(ctx context.Context) error {
	if d == nil || len(d.cfg.Post) == 0 {
		return nil
	}
	d.Report.Post = d.run(ctx, "post", d.cfg.Post)
	if d.Report.Post.Status != HookOK {
		return fmt.Errorf("deploy post hook failed: %s; output:\n%s", d.Report.Post.Error, d.Report.Post.Output)
	}
	return nil
}

// Fail records a failed deploy step, runs rollback when eligible (pre
// succeeded and a rollback hook is declared) and returns the error to surface.
// Rollback never loops: it runs at most once, and its own failure is reported
// loudly in the returned error.
func (d *deployRun) Fail(ctx context.Context, cause error) error {
	if d == nil {
		return cause
	}
	d.Report.Status = DeployFailed
	if !d.preRan || len(d.cfg.Rollback) == 0 {
		return cause
	}
	d.Report.Rollback = d.run(ctx, "rollback", d.cfg.Rollback)
	if d.Report.Rollback.Status != HookOK {
		d.Report.Status = DeployRollbackFailed
		return fmt.Errorf("%w; ROLLBACK ALSO FAILED (manual recovery needed, backup dir %s): %s; output:\n%s",
			cause, d.Report.Dir, d.Report.Rollback.Error, d.Report.Rollback.Output)
	}
	d.Report.Status = DeployRolledBack
	return fmt.Errorf("%w; rolled back (deploy dir %s)", cause, d.Report.Dir)
}

// Result returns the report to attach to a result (nil when no hooks).
func (d *deployRun) Result() *DeployReport {
	if d == nil {
		return nil
	}
	r := d.Report
	return &r
}

func tailLines(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
