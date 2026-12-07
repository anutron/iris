// Package verbs: reload implements iris:reload — live-upgrade an
// iris-managed daemon by pulling the default branch, running the project's
// build, and dispatching to a project-declared restart mechanism.
//
// See openspec/changes/add-daemon-self-management/design.md.

package verbs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anutron/iris/internal/argus"
	"github.com/anutron/iris/internal/config"
	"github.com/anutron/iris/internal/hostexec"
	"github.com/anutron/iris/internal/secrets"
)

// exitFunc is the indirection used for self-reload's os.Exit. Tests
// override it to capture the requested exit code without actually
// terminating the test process.
var exitFunc = os.Exit

// ErrCLISelfReloadUnsupported is returned when `iris reload` is invoked from
// the CLI against the iris source repo itself. The exit_code restart
// mechanism only respawns the process that exited, and the CLI is
// short-lived, so the restart cannot land. The message body redirects the
// caller to the three working alternatives. The grep-friendly token
// `cli-self-reload-not-supported` appears here and in the audit log.
var ErrCLISelfReloadUnsupported = errors.New(
	"cli-self-reload-not-supported: self-reload from CLI is not supported: the exit_code restart mechanism\n" +
		"only respawns the process that exited, and the CLI is short-lived. Use\n" +
		"one of:\n" +
		"  - invoke iris_reload via MCP from a Claude session (primary path)\n" +
		"  - iris reload <other-iris-managed-project>  for cross-target\n" +
		"  - iris run-build && launchctl kickstart -k gui/$UID/<label>\n" +
		"    to manually bounce the daemon after a build")

// ReloadInput is the public input shape for iris:reload.
type ReloadInput struct {
	TaskID         string
	Path           string
	NoPull         bool
	TimeoutSeconds int
	// Caller identifies who is invoking the reload — argus task_id when
	// the call came in via MCP, "cli" for direct CLI invocation, or "self"
	// otherwise.
	Caller string
	// BuildBranch selects the tree for internal dogfood deployment and remains checked out.
	BuildBranch string
	// lockHeld is internal: SetDogfood holds the source lock through reload.
	lockHeld      bool
	deferSelfExit bool          // outer SetDogfood must finish lease/lock cleanup first
	target        *ResolvedRepo // pin the target when reusing SetDogfood's source lock
	LeaseOverride bool
}

// ReloadResult is the structured result. The same shape appears in the
// audit log (with the timestamp and caller fields added).
type ReloadResult struct {
	restartCode      *int              // internal handoff to SetDogfood, never serialized
	BuiltCommit      string            `json:"built_commit"`
	ServedCommit     string            `json:"served_commit,omitempty"`
	Readiness        *DogfoodReadiness `json:"readiness"`
	TargetSourceRepo string            `json:"target_source_repo"`
	Mode             string            `json:"mode"`
	Pulled           bool              `json:"pulled"`
	PrePullSha       string            `json:"pre_pull_sha"`
	PostPullSha      string            `json:"post_pull_sha"`
	PreFlightOutput  string            `json:"pre_flight_output"`
	BuildOutput      string            `json:"build_output"`
	RestartMechanism string            `json:"restart_mechanism"`
	RestartOutput    string            `json:"restart_output"`
	VerifyOutput     string            `json:"verify_output"`
	RestartPending   bool              `json:"restart_pending"`
	Warnings         []string          `json:"warnings"`
	Deploy           *DeployReport     `json:"deploy,omitempty"`
}

// Reload performs the full reload sequence.
//
// The function blocks until restart returns (cross-reload) or until the
// response is ready to flush (self-reload). For self-reload, after the
// caller has consumed the response (via the returned RestartCallback),
// the deferred exit fires from a goroutine to release the lock and exit
// the process so the LaunchAgent respawns from the new binary.
func Reload(ctx context.Context, client *argus.Client, in ReloadInput) (*ReloadResult, error) {
	caller := in.Caller
	if caller == "" {
		caller = "unknown"
	}

	// 1. Resolve target (no side effects, no lock held)
	target := in.target
	var err error
	if target == nil {
		target, err = ResolveTarget(ctx, client, in.TaskID, in.Path)
	}
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, Outcome: "failure",
			FailureReason: err.Error(),
		})
		return nil, err
	}

	// 2. Self-vs-cross detection
	isSelf, err := isSelfTarget(ctx, target.SourceRepo)
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	mode := "cross"
	if isSelf {
		mode = "self"
	}

	// 2a. Refuse CLI self-reload before any side effects (no toml load, no
	// working-tree check, no lock, no pull, no build). The exit_code restart
	// only respawns the exiting process; the CLI is short-lived, so the
	// restart cannot land.
	if caller == "cli" && isSelf {
		writeAudit(AuditEntry{
			Caller:           caller,
			TargetSourceRepo: target.SourceRepo,
			Mode:             "self",
			Outcome:          "failure",
			FailureReason:    ErrCLISelfReloadUnsupported.Error(),
		})
		return nil, ErrCLISelfReloadUnsupported
	}

	// 3. Pre-pull tree-state refusals.
	//
	// IMPORTANT: `.iris.toml` content refusals (missing file, malformed TOML,
	// schema/mechanism validation) do NOT run here. They run AFTER the pull,
	// against the post-pull config the rebuilt-and-restarted binary will
	// actually consume — see step 6. Validating the pre-pull file would judge
	// stale state and, fatally, would reject an additive field that the very
	// pull is about to deliver (the old binary's decoder treats it as unknown).
	tomlPath := filepath.Join(target.SourceRepo, config.IrisTomlFilename)

	// Working tree clean?
	if err := checkCleanTree(ctx, target.SourceRepo); err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}

	// Resolve default branch for the fetch target. The override comes from a
	// LENIENT pre-pull peek of `.iris.toml` (override only, never refuses); on
	// a missing/malformed/forward-compatible file the peek yields "" and the
	// git origin/HEAD → "main" fallback applies.
	warnings := []string{}
	defaultBranch, dbWarn, err := resolveDefaultBranch(ctx, target.SourceRepo, config.PeekDefaultBranch(tomlPath))
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	if dbWarn != "" {
		warnings = append(warnings, dbWarn)
	}

	// On branch?
	entryBranch, err := currentBranch(ctx, target.SourceRepo)
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	dogfoodBranch := config.PeekLocalDogfoodBranch(target.SourceRepo)
	if dogfoodBranch == "" {
		// A lenient shared peek supports legacy dogfood declarations.
		if d, _, _, e := config.LoadIrisTomlMode(tomlPath, isSelf, config.LoadMode{TolerateUnknownFields: true}); e == nil && d != nil {
			dogfoodBranch = d.DogfoodBranch
		}
	}
	if entryBranch != defaultBranch && entryBranch != dogfoodBranch {
		err := fmt.Errorf("source repo %s is on branch %q; expected default branch %q", target.SourceRepo, entryBranch, defaultBranch)
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}

	// Origin reachable?
	if _, err := runGit(ctx, target.SourceRepo, "remote", "get-url", "origin"); err != nil {
		err = fmt.Errorf("origin remote missing or unreachable: %w", err)
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}

	// 4. Acquire lock — every subsequent step must release it before returning.
	unlock := func() {}
	if !in.lockHeld {
		mu := lockSourceRepo(target.SourceRepo)
		unlock = mu.Unlock
	}
	lockHeld := true
	releaseLock := func() {
		if lockHeld {
			unlock()
			lockHeld = false
		}
	}
	defer releaseLock()

	// Preserve pre-flight cancellation, including callers cancelled while
	// queued for the lock. After this point the host operation must finish
	// independently of the transport, with per-command Iris-owned deadlines.
	if err := ctx.Err(); err != nil {
		writeAudit(AuditEntry{Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode, Outcome: "failure", FailureReason: err.Error()})
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)

	MarkRunStarted(ctx)
	// Recheck state under the source lock; queued operations may have changed it.
	if err := checkCleanTree(ctx, target.SourceRepo); err != nil {
		return nil, err
	}
	lockedBranch, err := currentBranch(ctx, target.SourceRepo)
	if err != nil {
		return nil, err
	}
	if lockedBranch != defaultBranch && lockedBranch != dogfoodBranch {
		return nil, fmt.Errorf("source repo changed to unrelated branch %q while waiting for reload", lockedBranch)
	}
	if lockedBranch == dogfoodBranch && dogfoodBranch != "" && !in.lockHeld {
		lr, err := resolveLeaseRepo(ctx, target.SourceRepo)
		if err != nil {
			return nil, err
		}
		gate, err := enterLeaseGate(ctx, client, lr, in.TaskID, in.LeaseOverride, false)
		if err != nil {
			return nil, err
		}
		defer gate.finish()
		if gate.overrideWarning != "" {
			warnings = append(warnings, gate.overrideWarning)
		}
	}
	// A composite dogfood tree is intentionally not fast-forwarded from main.
	if lockedBranch == dogfoodBranch && dogfoodBranch != "" && !in.NoPull {
		in.NoPull = true
		warnings = append(warnings, "dogfood checkout: skipped default-branch pull; use iris_dogfood_deploy with compose=true to include upstream commits")
	}
	if in.BuildBranch != "" {
		if out, coErr := runDeploymentGit(ctx, target.SourceRepo, "checkout", in.BuildBranch); coErr != nil {
			err := fmt.Errorf("checkout build branch %q: %w; output:\n%s", in.BuildBranch, coErr, out)
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				Outcome: "failure", FailureReason: err.Error(),
				Warnings: warnings,
			})
			return nil, err
		}
	}

	// 5. Pull (fetch + ff-only merge) unless no_pull
	prePullSha, err := runDeploymentGit(ctx, target.SourceRepo, "rev-parse", "HEAD")
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	prePullSha = strings.TrimSpace(prePullSha)
	postPullSha := prePullSha
	pulled := false
	if !in.NoPull {
		if _, err := runDeploymentGit(ctx, target.SourceRepo, "fetch", "origin", defaultBranch); err != nil {
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				PrePullSha: prePullSha, PostPullSha: prePullSha,
				Outcome: "failure", FailureReason: err.Error(),
			})
			return nil, fmt.Errorf("git fetch origin %s: %w", defaultBranch, err)
		}
		// remote SHA for the diverge-check error message
		remoteRef := "origin/" + defaultBranch
		if _, err := runDeploymentGit(ctx, target.SourceRepo, "merge", "--ff-only", remoteRef); err != nil {
			remoteSha, _ := runDeploymentGit(ctx, target.SourceRepo, "rev-parse", remoteRef)
			reason := fmt.Sprintf("fast-forward not possible: local=%s remote=%s",
				prePullSha, strings.TrimSpace(remoteSha))
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				PrePullSha: prePullSha, PostPullSha: prePullSha,
				Outcome: "failure", FailureReason: reason,
			})
			return nil, fmt.Errorf("%s", reason)
		}
		sha, err := runDeploymentGit(ctx, target.SourceRepo, "rev-parse", "HEAD")
		if err != nil {
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				Outcome: "failure", FailureReason: err.Error(),
			})
			return nil, err
		}
		postPullSha = strings.TrimSpace(sha)
		pulled = true
	}

	// 6. Load + validate the POST-pull `.iris.toml` — the config the rebuilt
	// binary will consume. Forward-compatible mode: an additive field freshly
	// arrived from origin is tolerated as a warning (the old decoder would
	// otherwise reject it as unknown); schema_version mismatch and malformed
	// TOML remain hard refusals. This is where the missing-file and validation
	// refusals fire — after the pull, not before it.
	doc, verrs, tomlWarnings, err := config.LoadIrisTomlMode(tomlPath, isSelf, config.LoadMode{TolerateUnknownFields: true})
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	if doc == nil {
		reason := fmt.Sprintf("%s not found at %s", config.IrisTomlFilename, tomlPath)
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			Outcome: "failure", FailureReason: reason,
		})
		return nil, fmt.Errorf("%s", reason)
	}
	if len(verrs) > 0 {
		reason := joinValidationErrors(verrs)
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			Outcome: "failure", FailureReason: reason,
		})
		return nil, fmt.Errorf("%s invalid: %s", config.IrisTomlFilename, reason)
	}
	warnings = append(warnings, tomlWarnings...)

	// 7. Peek the source repo's local `[secrets]` overlay (.iris.local.toml
	// only — never the shared file just loaded above). Fetched once and
	// reused for every project subprocess below: [pre_flight], [deploy],
	// build, restart and [verify] all receive the `[secrets.op]` bootstrap
	// export, and build/exec-restart also receive `[secrets.env]`. A secret
	// still resolves fresh, at the point of use, inside whichever call execs
	// the subprocess. A missing or malformed local file yields the zero value
	// here (silently for missing, with a logged warning for malformed) and
	// never blocks the reload.
	localSecrets := config.PeekLocalSecrets(target.SourceRepo)

	// 7a. [pre_flight] hook — runs against the freshly-pulled tree (reading the
	// hook definition from the post-pull config), after validation and before
	// the build. On failure nothing is built or restarted.
	var preFlightOutput string
	if doc.PreFlight != nil {
		out, err := runHook(ctx, target.SourceRepo, *doc.PreFlight, config.DefaultHookTimeoutSeconds, localSecrets)
		preFlightOutput = out
		if err != nil {
			err = fmt.Errorf("pre_flight hook failed: %w; output:\n%s", err, out)
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
				PreFlightOutput: preFlightOutput,
				Outcome:         "failure", FailureReason: err.Error(),
				Warnings: warnings,
			})
			return nil, err
		}
	}

	// 7b. [deploy] pre hook — after [pre_flight], before build. A failure
	// aborts with nothing changed. Later build/restart/post failures run the
	// rollback hook. Absent [deploy] hooks => dr is nil and every call is a no-op.
	dr, err := newDeployRun(ctx, doc.Deploy, target.SourceRepo, postPullSha, localSecrets)
	if err != nil {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}
	deployFailed := func(err error, buildOut, restartOut string, restartAttempted bool) (*ReloadResult, error) {
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			PreFlightOutput: preFlightOutput, BuildOutput: buildOut,
			RestartMechanism: string(doc.Restart.Mechanism), RestartOutput: restartOut,
			RestartAttempted: restartAttempted,
			Outcome:          "failure", FailureReason: err.Error(),
			Warnings: warnings, Deploy: dr.Result(),
		})
		return &ReloadResult{
			TargetSourceRepo: target.SourceRepo, Mode: mode, Pulled: pulled,
			PrePullSha: prePullSha, PostPullSha: postPullSha, BuiltCommit: postPullSha,
			PreFlightOutput: preFlightOutput, BuildOutput: buildOut,
			RestartMechanism: string(doc.Restart.Mechanism), RestartOutput: restartOut,
			Warnings: warnings, Deploy: dr.Result(),
		}, err
	}
	if err := dr.Pre(ctx); err != nil {
		return deployFailed(err, "", "", false)
	}

	// 8. Build
	buildOutput, err := runBuildBlock(ctx, target.SourceRepo, doc.Build, localSecrets)
	if err != nil {
		if dr != nil {
			return deployFailed(dr.Fail(ctx, err), buildOutput, "", false)
		}
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			PreFlightOutput: preFlightOutput, BuildOutput: buildOutput,
			Outcome: "failure", FailureReason: err.Error(),
		})
		return nil, err
	}

	// 8. Restart dispatch
	restartOutput, restartWarn, err := dispatchRestart(ctx, doc.Restart, isSelf, localSecrets)
	if restartWarn != "" {
		warnings = append(warnings, restartWarn)
	}
	if err != nil {
		if dr != nil {
			return deployFailed(dr.Fail(ctx, err), buildOutput, restartOutput, true)
		}
		writeAudit(AuditEntry{
			Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
			Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
			PreFlightOutput: preFlightOutput, BuildOutput: buildOutput,
			RestartMechanism: string(doc.Restart.Mechanism), RestartOutput: restartOutput,
			RestartAttempted: true,
			Outcome:          "failure", FailureReason: err.Error(),
			Warnings: warnings,
		})
		return nil, err
	}

	// 8a. [deploy] post hook — runs right after restart. Self-reload cannot
	// run it: the exit_code restart only fires after this response is flushed.
	if dr != nil {
		if isSelf {
			if len(doc.Deploy.Post) > 0 {
				warnings = append(warnings, "deploy.post skipped: self-reload restarts after the response is flushed, so it cannot be health-checked in-process")
			}
		} else if err := dr.Post(ctx); err != nil {
			return deployFailed(dr.Fail(ctx, err), buildOutput, restartOutput, true)
		}
	}

	// 9. [verify] (cross only)
	var verifyOutput string
	if !isSelf && doc.Verify != nil {
		out, vErr := runHook(ctx, target.SourceRepo, *doc.Verify, config.DefaultVerifyTimeoutSeconds, localSecrets)
		verifyOutput = out
		if vErr != nil {
			err = fmt.Errorf("verify hook failed: %w; output:\n%s", vErr, out)
			writeAudit(AuditEntry{
				Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode,
				Pulled: pulled, PrePullSha: prePullSha, PostPullSha: postPullSha,
				PreFlightOutput: preFlightOutput, BuildOutput: buildOutput,
				RestartMechanism: string(doc.Restart.Mechanism), RestartOutput: restartOutput,
				VerifyOutput:     verifyOutput,
				RestartAttempted: true,
				RestartSucceeded: true,
				Outcome:          "failure", FailureReason: err.Error(),
				Warnings: warnings,
			})
			return nil, err
		}
	}

	readiness := &DogfoodReadiness{Status: "pending", Evidence: []string{}}
	servedCommit := ""
	if isSelf {
		warnings = append(warnings, "self-reload: restart_pending; readiness cannot be verified in-process and iris restart discards all in-memory run handles")
	} else {
		var readyErr error
		readiness, readyErr = waitDogfoodReady(ctx, doc.DogfoodReady)
		if readiness.Ready {
			servedCommit = postPullSha
		}
		if readiness.Status == "unconfigured" {
			warnings = append(warnings, "service readiness is unverified: configure [dogfood_ready] ports and/or health_urls")
		}
		if readyErr != nil {
			result := &ReloadResult{TargetSourceRepo: target.SourceRepo, Mode: mode, BuiltCommit: postPullSha, PostPullSha: postPullSha, BuildOutput: buildOutput, RestartMechanism: string(doc.Restart.Mechanism), RestartOutput: restartOutput, Readiness: readiness, Warnings: warnings}
			writeAudit(AuditEntry{Caller: caller, TargetSourceRepo: target.SourceRepo, Mode: mode, PostPullSha: postPullSha, Outcome: "failure", FailureReason: readyErr.Error(), RestartAttempted: true, RestartSucceeded: true, Warnings: warnings})
			return result, readyErr
		}
	}

	result := &ReloadResult{
		BuiltCommit: postPullSha, ServedCommit: servedCommit, Readiness: readiness,
		TargetSourceRepo: target.SourceRepo,
		Mode:             mode,
		Pulled:           pulled,
		PrePullSha:       prePullSha,
		PostPullSha:      postPullSha,
		PreFlightOutput:  preFlightOutput,
		BuildOutput:      buildOutput,
		RestartMechanism: string(doc.Restart.Mechanism),
		RestartOutput:    restartOutput,
		VerifyOutput:     verifyOutput,
		RestartPending:   isSelf,
		Warnings:         warnings,
		Deploy:           dr.Result(),
	}

	writeAudit(AuditEntry{
		Caller:           caller,
		TargetSourceRepo: target.SourceRepo,
		Mode:             mode,
		Pulled:           pulled,
		PrePullSha:       prePullSha,
		PostPullSha:      postPullSha,
		PreFlightOutput:  preFlightOutput,
		BuildOutput:      buildOutput,
		RestartMechanism: string(doc.Restart.Mechanism),
		RestartOutput:    restartOutput,
		VerifyOutput:     verifyOutput,
		RestartPending:   isSelf,
		Warnings:         warnings,
		Outcome:          "success",
		RestartAttempted: true,
		RestartSucceeded: true,
		Deploy:           dr.Result(),
	})

	// 10. Self-reload: schedule exit AFTER response is flushed.
	if isSelf && doc.Restart.Mechanism == config.MechanismExitCode {
		code := doc.Restart.ResolvedExitCode()
		releaseLock()
		if in.deferSelfExit {
			result.restartCode = &code
		} else {
			scheduleSelfExit(code)
		}
	}
	return result, nil
}

// isSelfTarget compares the resolved target source repo to iris's own.
func isSelfTarget(ctx context.Context, target string) (bool, error) {
	self, err := ResolveSelf(ctx)
	if err != nil {
		// We can't tell whether this is self-reload, but we're allowed to
		// resolve a foreign target. Treat as cross.
		return false, nil
	}
	return EqualSourceRepos(target, self.SourceRepo), nil
}

func resolveDefaultBranch(ctx context.Context, sourceRepo, override string) (string, string, error) {
	if override != "" {
		return override, "", nil
	}
	branch, err := DefaultBranch(ctx, sourceRepo)
	if err == nil {
		return branch, "", nil
	}
	// Fall back to "main" with a warning.
	return "main", fmt.Sprintf("origin/HEAD unset, defaulted to main; run `git -C %s remote set-head origin --auto` to fix", sourceRepo), nil
}

func checkCleanTree(ctx context.Context, sourceRepo string) error {
	out, err := runGit(ctx, sourceRepo, "status", "--porcelain=v1")
	if err != nil {
		return fmt.Errorf("working tree status: %w", err)
	}
	dirty := filterIrisManagedStatus(out)
	if dirty != "" {
		return fmt.Errorf("working tree is dirty:\n%s", dirty)
	}
	return nil
}

// filterIrisManagedStatus drops iris's own managed working-tree files from
// `git status --porcelain=v1` output and returns the remaining (genuinely
// dirtying) lines joined by newlines ("" when none remain).
//
// `.iris.local.toml` is the per-developer overlay iris itself writes via
// iris:set_local_config; it lives at the source-repo root and is gitignored
// once the default branch adopts iris. A clean-tree pre-flight (reload, publish)
// must not refuse to operate because of it — otherwise the documented dogfood
// bootstrap (set_local_config then set_dogfood) refuses on the very file it just
// wrote, before the gitignore entry has reached the default branch.
func filterIrisManagedStatus(porcelain string) string {
	var kept []string
	for _, line := range strings.Split(porcelain, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if porcelainStatusPath(line) == config.IrisLocalTomlFilename {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// porcelainStatusPath extracts the path from a `git status --porcelain=v1`
// line. The format is two status columns plus a space, then the path
// ("XY path"); rename entries use "XY old -> new" but iris's managed files are
// never renamed, so the leading-path read is sufficient for matching them.
func porcelainStatusPath(line string) string {
	if len(line) < 4 {
		return ""
	}
	return line[3:]
}

// runHook runs a [pre_flight] or [verify] hook. sc is the source repo's
// local `[secrets]` overlay; only its `[secrets.op]` bootstrap is exported
// into the hook's environment (see secrets.BootstrapEnv) — `[secrets.env]`
// keeps its build/restart/check scope.
func runHook(ctx context.Context, sourceRepo string, hook config.HookBlock, defaultSec int, sc config.SecretsBlock) (string, error) {
	if len(hook.Command) == 0 {
		return "", nil
	}
	timeout := time.Duration(hook.ResolvedTimeoutSeconds(defaultSec)) * time.Second
	hookCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	env := append(os.Environ(), secrets.BootstrapEnv(ctx, sc, nil)...)
	cmd := hostexec.CommandContext(hookCtx, env, hook.Command[0], hook.Command[1:]...)
	cmd.Dir = sourceRepo
	if hook.WorkingDirectory != "" {
		cmd.Dir = filepath.Join(sourceRepo, hook.WorkingDirectory)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start hook %v: %w", hook.Command, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return buf.String(), fmt.Errorf("hook %v exited %w", hook.Command, err)
		}
		return buf.String(), nil
	case <-hookCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return buf.String(), fmt.Errorf("hook %v timed out after %s", hook.Command, timeout)
	}
}

// runBuildBlock runs the project's configured build command. sc supplies
// the source repo's local `[secrets]` overlay (see config.PeekLocalSecrets);
// every resolvable `[secrets.env]` mapping is appended onto cmd.Env AFTER
// mergedEnv's static `[build].env` entries — distinct from, but ending up
// alongside, those static entries in the same subprocess environment. The
// `[secrets.op]` bootstrap export is appended too, unless `[build].env`
// sets its target explicitly (explicit config wins). This is one of the
// secrets-injection call sites covering iris:reload and iris:publish (both
// call this function directly).
func runBuildBlock(ctx context.Context, sourceRepo string, b config.BuildBlock, sc config.SecretsBlock) (string, error) {
	timeout := time.Duration(b.ResolvedTimeoutSeconds()) * time.Second
	buildCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := hostexec.CommandContext(buildCtx, append(mergedEnv(b.Env), secrets.ResolveEnvPreserving(ctx, sc, b.Env)...), b.Command[0], b.Command[1:]...)
	cmd.Dir = filepath.Join(sourceRepo, b.ResolvedWorkingDirectory())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start build %v: %w", b.Command, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return buf.String(), fmt.Errorf("build %v failed: %w; output:\n%s", b.Command, err, buf.String())
		}
		return buf.String(), nil
	case <-buildCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return buf.String(), fmt.Errorf("build %v timed out after %s", b.Command, timeout)
	}
}

// mergedEnv returns os.Environ() overlaid with the project's extra env.
// Project values win on conflict; iris does not interpolate anything.
func mergedEnv(extra map[string]string) []string {
	if len(extra) == 0 {
		return os.Environ()
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra))
	override := make(map[string]bool, len(extra))
	for k := range extra {
		override[k] = true
	}
	for _, kv := range base {
		eq := strings.IndexByte(kv, '=')
		if eq < 0 {
			out = append(out, kv)
			continue
		}
		if !override[kv[:eq]] {
			out = append(out, kv)
		}
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

// dispatchRestart runs the restart mechanism. Returns (output, warning, err).
// For mechanism="exit_code" returns ("", "", nil) — the caller schedules
// the exit AFTER the response is flushed. sc supplies the source repo's
// local `[secrets]` overlay (see config.PeekLocalSecrets); it is consulted
// ONLY by the MechanismExec case — the one restart mechanism that execs a
// project-configured command with a customizable environment. Other
// mechanisms (exit_code, none, launchagent, launchdaemon, signal) never
// attempt secrets resolution, matching the iris-reload spec's "Non-exec
// mechanisms are unaffected" scenario.
func dispatchRestart(ctx context.Context, r config.RestartBlock, isSelf bool, sc config.SecretsBlock) (string, string, error) {
	switch r.Mechanism {
	case config.MechanismExitCode:
		if !isSelf {
			return "", "", fmt.Errorf("restart mechanism exit_code is self-only")
		}
		return "", "", nil
	case config.MechanismNone:
		return "", "", nil
	case config.MechanismLaunchAgent:
		uid := os.Getuid()
		out, err := runArgv(ctx, 30*time.Second, nil,
			"launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", uid, r.Label))
		if err != nil {
			return out, "", fmt.Errorf("launchctl kickstart: %w; output:\n%s", err, out)
		}
		return out, "", nil
	case config.MechanismLaunchDaemon:
		warn := ""
		if os.Geteuid() != 0 {
			warn = "launchdaemon mechanism selected but iris is not root; the kickstart may fail"
		}
		out, err := runArgv(ctx, 30*time.Second, nil,
			"launchctl", "kickstart", "-k", fmt.Sprintf("system/%s", r.Label))
		if err != nil {
			return out, warn, fmt.Errorf("launchctl kickstart: %w; output:\n%s", err, out)
		}
		return out, warn, nil
	case config.MechanismSignal:
		return dispatchSignal(r)
	case config.MechanismExec:
		timeout := time.Duration(r.ResolvedExecTimeoutSeconds()) * time.Second
		extraEnv := secrets.ResolveEnv(ctx, sc)
		out, err := runArgv(ctx, timeout, extraEnv, r.Command[0], r.Command[1:]...)
		if err != nil {
			return out, "", fmt.Errorf("exec %v: %w; output:\n%s", r.Command, err, out)
		}
		return out, "", nil
	default:
		return "", "", fmt.Errorf("unsupported restart mechanism %q (should have been caught at parse)", r.Mechanism)
	}
}

func dispatchSignal(r config.RestartBlock) (string, string, error) {
	sig, ok := config.SignalByName(r.Signal)
	if !ok {
		return "", "", fmt.Errorf("unknown signal %q", r.Signal)
	}
	pidBytes, err := os.ReadFile(r.PidFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", fmt.Errorf("pid_file %s does not exist", r.PidFile)
		}
		return "", "", fmt.Errorf("read pid_file %s: %w", r.PidFile, err)
	}
	pidStr := strings.TrimSpace(string(pidBytes))
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return "", "", fmt.Errorf("pid_file %s does not contain a valid PID (got %q)", r.PidFile, pidStr)
	}
	if err := syscall.Kill(pid, sig); err != nil {
		return fmt.Sprintf("kill(%d, %s): %v", pid, r.Signal, err), "", fmt.Errorf("kill(%d, %s): %w", pid, r.Signal, err)
	}
	return fmt.Sprintf("sent %s to pid %d", r.Signal, pid), "", nil
}

// runArgv runs name/args and captures combined stdout+stderr, bounding it
// with timeout (0 = no timeout) via a process-group kill. extraEnv, when
// non-empty, is appended onto a copy of the ambient environment (os.Environ())
// for THIS subprocess only — used by dispatchRestart's MechanismExec case to
// inject resolved secrets. extraEnv is nil for every other caller (the
// launchctl kickstart invocations). All commands also receive the shared host
// PATH augmentation for Go-installed tools.
func runArgv(ctx context.Context, timeout time.Duration, extraEnv []string, name string, args ...string) (string, error) {
	return runArgvDir(ctx, "", timeout, extraEnv, name, args...)
}

// runArgvDir is runArgv with an explicit working directory ("" inherits).
func runArgvDir(ctx context.Context, dir string, timeout time.Duration, extraEnv []string, name string, args ...string) (string, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := hostexec.CommandContext(ctx, append(os.Environ(), extraEnv...), name, args...)
	cmd.Dir = dir
	// Put the child in its own process group so a timeout-kill propagates to
	// any grandchildren (e.g. a launchctl that forks, an exec script that
	// spawns helpers). Mirrors runBuildBlock and runHook.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Capture output into a temp FILE, not a pipe. With a non-*os.File writer
	// os/exec makes a pipe plus a copying goroutine, and cmd.Wait blocks until
	// EVERY holder of the write end closes it — including a disowned/backgrounded
	// grandchild (e.g. a restart script that relaunches a dev server and exits).
	// A file has no such coupling: Wait returns as soon as the direct child exits.
	f, ferr := os.CreateTemp("", "iris-argv-*.log")
	if ferr != nil {
		return "", ferr
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd.Stdout = f
	cmd.Stderr = f

	read := func() string {
		data, _ := os.ReadFile(f.Name())
		if len(data) > maxArgvOutput {
			data = append([]byte("...[truncated]...\n"), data[len(data)-maxArgvOutput:]...)
		}
		return string(data)
	}

	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return read(), err
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		out := read()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && timeout > 0 {
			return out, fmt.Errorf("timed out after %s (raise [restart] timeout_seconds if the command legitimately needs longer): %w", timeout, ctx.Err())
		}
		return out, ctx.Err()
	}
}

// maxArgvOutput caps the captured output returned to callers (tail kept).
const maxArgvOutput = 64 << 10

// scheduleSelfExit fires os.Exit(code) from a deferred goroutine so the
// MCP handler returns first and the kernel has time to ACK the response.
// Tests override exitFunc to capture the requested code without dying.
var selfExitDelay = 100 * time.Millisecond

func scheduleSelfExit(code int) {
	// Snapshot the indirected values so a test-cleanup-time reset of
	// `exitFunc`/`selfExitDelay` doesn't race against the goroutine that
	// is about to read them.
	delay := selfExitDelay
	fn := exitFunc
	go func() {
		time.Sleep(delay)
		fn(code)
	}()
}

func writeAudit(e AuditEntry) {
	AppendAuditBestEffort(e, slog.Default())
}

func joinValidationErrors(errs []config.ValidationError) string {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return strings.Join(parts, "; ")
}
