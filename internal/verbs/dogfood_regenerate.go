package verbs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anutron/iris/internal/config"
)

// DogfoodRegeneration reports the configured command and its process exit
// code. ExitCode is absent if the command could not start or timed out.
type DogfoodRegeneration struct {
	Command  string `json:"command"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func regenerateCompose(ctx context.Context, dir, base, ref string, signingEnv []string, cfg *config.DogfoodRegenerateBlock) (*DogfoodRegeneration, error) {
	unmerged, err := runDeploymentGit(ctx, dir, "ls-files", "--unmerged", "-z")
	if err != nil || unmerged == "" {
		return nil, err
	}
	if err := seedGeneratedConflicts(ctx, dir, unmerged, cfg.Paths); err != nil {
		return nil, err
	}
	indexTree, err := runDeploymentGit(ctx, dir, "write-tree")
	if err != nil {
		return nil, err
	}

	result := &DogfoodRegeneration{Command: cfg.Command}
	timeout := time.Duration(config.DefaultDeployHookTimeoutSeconds) * time.Second
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	output, err := runArgvDir(commandCtx, dir, 0, nil, "/bin/sh", "-c", cfg.Command)
	cancel()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code := exit.ExitCode()
			result.ExitCode = &code
		}
		return result, fmt.Errorf("command failed: %w; output:\n%s", err, tailLines(output, deployHookOutputLines))
	}
	zero := 0
	result.ExitCode = &zero

	parents, err := runDeploymentGit(ctx, dir, "rev-parse", "HEAD", "MERGE_HEAD")
	if err != nil || !slices.Equal(strings.Fields(parents), []string{base, ref}) {
		return result, fmt.Errorf("command changed the merge state")
	}
	treeAfter, err := runDeploymentGit(ctx, dir, "write-tree")
	if err != nil || treeAfter != indexTree {
		return result, fmt.Errorf("command changed the Git index")
	}
	if err := verifyGeneratedChanges(ctx, dir, cfg.Paths); err != nil {
		return result, err
	}
	if _, err := runDeploymentGit(ctx, dir, append([]string{"--literal-pathspecs", "add", "--"}, cfg.Paths...)...); err != nil {
		return result, err
	}
	_, err = runDeploymentGitWithEnv(ctx, signingEnv, dir, "commit", "--no-edit")
	return result, err
}

func seedGeneratedConflicts(ctx context.Context, dir, unmerged string, paths []string) error {
	type side struct{ option, mode string }
	seeds := make(map[string]side)
	for _, entry := range strings.Split(strings.TrimSuffix(unmerged, "\x00"), "\x00") {
		header, path, found := strings.Cut(entry, "\t")
		fields := strings.Fields(header)
		if !found || len(fields) != 3 {
			return fmt.Errorf("cannot read unmerged index entry %q", entry)
		}
		if !slices.Contains(paths, path) {
			return fmt.Errorf("conflict outside generated paths: %q", path)
		}
		current, ok := seeds[path]
		switch fields[2] {
		case "2":
			seeds[path] = side{"--ours", fields[0]}
		case "3":
			if current.option != "--ours" {
				seeds[path] = side{"--theirs", fields[0]}
			}
		default:
			if !ok {
				seeds[path] = side{}
			}
		}
	}
	// Iterate in config order and check eligibility for all conflicts before
	// touching the worktree. A missing side or a symlink cannot seed a file.
	for path, seed := range seeds {
		if seed.mode != "100644" && seed.mode != "100755" {
			return fmt.Errorf("no regular file to seed for %q", path)
		}
	}
	for _, path := range paths {
		seed, ok := seeds[path]
		if !ok {
			continue
		}
		if _, err := runDeploymentGit(ctx, dir, "--literal-pathspecs", "checkout", seed.option, "--", path); err != nil {
			return err
		}
		if _, err := runDeploymentGit(ctx, dir, "--literal-pathspecs", "add", "--", path); err != nil {
			return err
		}
	}
	return nil
}

func verifyGeneratedChanges(ctx context.Context, dir string, paths []string) error {
	tracked, err := runDeploymentGit(ctx, dir, "diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z")
	if err != nil {
		return err
	}
	// No exclude rules here. Ignored files are unexpected outputs as well.
	untracked, err := runDeploymentGit(ctx, dir, "ls-files", "--others", "-z")
	if err != nil {
		return err
	}
	for _, path := range strings.Split(tracked+untracked, "\x00") {
		if path != "" && !slices.Contains(paths, path) {
			return fmt.Errorf("command changed unexpected path %q", path)
		}
	}
	attrs, err := runDeploymentGit(ctx, dir, append([]string{"check-attr", "--cached", "-z", "conflict-marker-size", "--"}, paths...)...)
	if err != nil {
		return err
	}
	values := strings.Split(strings.TrimSuffix(attrs, "\x00"), "\x00")
	if len(values) != 3*len(paths) {
		return fmt.Errorf("cannot read conflict marker sizes")
	}
	for i, path := range paths {
		file := filepath.Join(dir, path)
		info, err := os.Lstat(file)
		if err != nil {
			return fmt.Errorf("inspect generated path %q: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("generated path %q is not a regular file", path)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		width := 7
		if configured, err := strconv.Atoi(values[i*3+2]); err == nil && configured > 0 {
			width = configured
		}
		if containsConflictMarker(data, 7) || (width != 7 && containsConflictMarker(data, width)) {
			return fmt.Errorf("generated path %q contains a conflict marker", path)
		}
	}
	return nil
}

func containsConflictMarker(data []byte, width int) bool {
	for len(data) >= width {
		line, rest, _ := bytes.Cut(data, []byte("\n"))
		data = rest
		if len(line) < width || !bytes.ContainsRune([]byte("<=>|"), rune(line[0])) {
			continue
		}
		marker := line[0]
		if len(bytes.TrimLeft(line[:width], string(marker))) == 0 &&
			(len(line) == width || bytes.ContainsRune([]byte(" \t\r"), rune(line[width]))) {
			return true
		}
	}
	return false
}
