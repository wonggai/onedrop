package runner

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// AgentStatus reports local CLI availability for one supported external Agent.
type AgentStatus struct {
	ID         string
	ShortLabel string
	Binary     string
	Installed  bool
	BinaryPath string
}

var hydratePathOnce sync.Once

// HydrateLoginPATH augments the process PATH with the user's login shell PATH and common
// macOS tool directories so .app launches from Finder/Login Items can resolve claude/codex/grok/agy/git.
func HydrateLoginPATH() string {
	var merged string
	hydratePathOnce.Do(func() {
		home, _ := os.UserHomeDir()
		loginPath := readLoginShellPATH(1500 * time.Millisecond)
		merged = mergePATH(os.Getenv("PATH"), loginPath, defaultUserBinDirs(home))
		if merged != "" {
			_ = os.Setenv("PATH", merged)
		}
	})
	if merged == "" {
		return os.Getenv("PATH")
	}
	return merged
}

func readLoginShellPATH(timeout time.Duration) string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	const startMark = "__ONEDROP_PATH_START__"
	const endMark = "__ONEDROP_PATH_END__"
	cmd := exec.CommandContext(ctx, shell, "-lc", `printf '%s%s%s' "`+startMark+`" "$PATH" "`+endMark+`"`)
	cmd.Stdin = nil
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	_, after, ok := strings.Cut(out.String(), startMark)
	if !ok {
		return ""
	}
	val, _, ok := strings.Cut(after, endMark)
	if !ok {
		return ""
	}
	return strings.TrimSpace(val)
}

func defaultUserBinDirs(home string) []string {
	dirs := []string{
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/bin",
	}
	if home == "" {
		return dirs
	}
	dirs = append(dirs,
		filepath.Join(home, ".grok", "bin"),
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, "go", "bin"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".bun", "bin"),
	)
	nvmRoot := filepath.Join(home, ".nvm", "versions", "node")
	if entries, err := os.ReadDir(nvmRoot); err == nil && len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for i := len(names) - 1; i >= 0; i-- {
			candidate := filepath.Join(nvmRoot, names[i], "bin")
			if st, err := os.Stat(candidate); err == nil && st.IsDir() {
				dirs = append(dirs, candidate)
				break
			}
		}
	}
	return dirs
}

func mergePATH(current, loginPath string, fallbackDirs []string) string {
	seen := make(map[string]struct{}, 16)
	var out []string
	add := func(dir string, mustExist bool) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		dir = filepath.Clean(dir)
		if _, dup := seen[dir]; dup {
			return
		}
		if mustExist {
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return
			}
		}
		seen[dir] = struct{}{}
		out = append(out, dir)
	}
	for _, p := range filepath.SplitList(current) {
		add(p, false)
	}
	for _, p := range filepath.SplitList(loginPath) {
		add(p, false)
	}
	for _, d := range fallbackDirs {
		add(d, true)
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// ProbeAgent checks whether the CLI binary for agentID is resolvable in PATH.
func ProbeAgent(agentID string) AgentStatus {
	spec := FindAgentSpec(agentID)
	st := AgentStatus{
		ID:         spec.ID,
		ShortLabel: spec.ShortLabel,
		Binary:     spec.Binary,
	}
	if p, err := exec.LookPath(spec.Binary); err == nil && strings.TrimSpace(p) != "" {
		st.Installed = true
		st.BinaryPath = p
	}
	return st
}

// ProbeAgents checks PATH availability for all supported external Agent CLIs.
func ProbeAgents() []AgentStatus {
	specs := SupportedAgents()
	out := make([]AgentStatus, 0, len(specs))
	for _, s := range specs {
		out = append(out, ProbeAgent(s.ID))
	}
	return out
}
