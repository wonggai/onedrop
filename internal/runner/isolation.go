package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PrepareWorktree creates a temporary detached git worktree so isolated write tasks never touch
// the user's main working tree or uncommitted dirty files.
func PrepareWorktree(ctx context.Context, repoDir, runID string) (wtPath string, cleanup func(), err error) {
	if strings.TrimSpace(repoDir) == "" {
		return "", func() {}, fmt.Errorf("worktree isolation requires a non-empty cwd")
	}
	root := canonicalGitRoot(repoDir)
	wtPath = filepath.Join(os.TempDir(), "onedrop-wt-"+runID)

	cmd := exec.CommandContext(ctx, "git", "-C", root, "worktree", "add", "--detach", wtPath, "HEAD")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", func() {}, fmt.Errorf("create git worktree: %v (%s)", err, strings.TrimSpace(out.String()))
	}
	cleanup = func() {
		_ = exec.Command("git", "-C", root, "worktree", "remove", "--force", wtPath).Run()
		_ = os.RemoveAll(wtPath)
		_ = exec.Command("git", "-C", root, "worktree", "prune").Run()
	}
	return wtPath, cleanup, nil
}

// CaptureWorktreePatch saves uncommitted tracked diffs from wtPath into outDir before cleanup
// so isolated write tasks never silently discard unpushed edits.
func CaptureWorktreePatch(wtPath, outDir, dropID, runID string) (patchPath string, dirtyCount int) {
	if wtPath == "" || outDir == "" {
		return "", 0
	}
	statusOut, err := exec.Command("git", "-C", wtPath, "status", "--porcelain").Output()
	if err != nil {
		return "", 0
	}
	var dirty []string
	for _, ln := range strings.Split(strings.TrimSpace(string(statusOut)), "\n") {
		if strings.TrimSpace(ln) != "" {
			dirty = append(dirty, ln)
		}
	}
	if len(dirty) == 0 {
		return "", 0
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# OneDrop Worktree Diff (%s / %s)\n", dropID, runID)
	for _, ln := range dirty {
		fmt.Fprintf(&buf, "#   %s\n", ln)
	}
	buf.WriteByte('\n')
	if diffOut, err := exec.Command("git", "-C", wtPath, "diff", "HEAD").Output(); err == nil && len(diffOut) > 0 {
		buf.Write(diffOut)
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", 0
	}
	patchPath = filepath.Join(outDir, fmt.Sprintf("worktree-%s-%s.patch", dropID, runID))
	if err := os.WriteFile(patchPath, buf.Bytes(), 0o600); err != nil {
		return "", 0
	}
	return patchPath, len(dirty)
}

func canonicalGitRoot(dir string) string {
	var out bytes.Buffer
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	cmd.Stdout = &out
	if err := cmd.Run(); err == nil {
		if root := strings.TrimSpace(out.String()); root != "" {
			if resolved, err := filepath.EvalSymlinks(root); err == nil {
				return resolved
			}
			return filepath.Clean(root)
		}
	}
	return filepath.Clean(dir)
}
