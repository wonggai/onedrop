package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// UninstallOptions configures discovery and execution for OneDrop uninstallation.
type UninstallOptions struct {
	AppBundlePath    string   // defaults to /Applications/OneDrop.app (or running bundle)
	HomeDir          string   // defaults to os.UserHomeDir()
	CLICandidates    []string // optional override (used in isolated tests)
	SkillPaths       []string // optional override (used in isolated tests)
	RemoveAllData    bool     // true -> remove app + CLI + companion skills + ~/.onedrop/
	DryRun           bool
	DeferAppRemoval  bool // true when called from inside the running .app bundle
	SkipProcessStop  bool
	AllowTestDataDir bool // allows non-.onedrop DataDir base in unit tests
}

// UninstallPlan lists every OneDrop artifact discovered on the machine for explicit user review.
type UninstallPlan struct {
	DaemonRunning bool     `json:"daemon_running"`
	DaemonPID     int      `json:"daemon_pid,omitempty"`
	AppBundle     string   `json:"app_bundle,omitempty"`
	CLILinks      []string `json:"cli_links,omitempty"`
	SkillPaths    []string `json:"skill_paths,omitempty"`
	SocketPath    string   `json:"socket_path,omitempty"`
	DataDir       string   `json:"data_dir,omitempty"`
	DropsCount    int      `json:"drops_count"`
	LogsCount     int      `json:"logs_count"`
	RemoveAllData bool     `json:"remove_all_data"`
}

// UninstallReport records the outcome of ExecuteUninstall.
type UninstallReport struct {
	Removed           []string `json:"removed,omitempty"`
	Kept              []string `json:"kept,omitempty"`
	Errors            []string `json:"errors,omitempty"`
	DryRun            bool     `json:"dry_run,omitempty"`
	DeferredAppBundle string   `json:"deferred_app_bundle,omitempty"`
}

func resolveHomeDir(explicit string) string {
	if h := strings.TrimSpace(explicit); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func isOneDropOwnedLink(p string, forceMatch bool) bool {
	fi, err := os.Lstat(p)
	if err != nil || fi.IsDir() {
		return false
	}
	if forceMatch {
		return true
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return false
		}
		lower := strings.ToLower(target)
		return strings.Contains(lower, "onedrop")
	}
	return false
}

// DiscoverUninstallPlan inspects OneDrop's installed app bundle, CLI symlinks, companion skills,
// active daemon, and user data directory (~/.onedrop/).
func DiscoverUninstallPlan(ctx context.Context, cfg Config, opts UninstallOptions) UninstallPlan {
	if ctx == nil {
		ctx = context.Background()
	}
	home := resolveHomeDir(opts.HomeDir)
	plan := UninstallPlan{
		RemoveAllData: opts.RemoveAllData,
	}

	// 1. Running daemon check.
	if !opts.SkipProcessStop && cfg.RuntimeDir != "" {
		pingCtx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
		resp, err := SendIPCRequest(pingCtx, cfg.RuntimeDir, IPCRequest{Op: "ping"})
		cancel()
		if err == nil && resp.OK {
			plan.DaemonRunning = true
			plan.DaemonPID = resp.PID
		}
	}
	if sock := SocketPath(cfg.RuntimeDir); sock != "" {
		if _, err := os.Lstat(sock); err == nil {
			plan.SocketPath = sock
		}
	}

	// 2. Application bundle.
	appCand := strings.TrimSpace(opts.AppBundlePath)
	if appCand == "" {
		const stdApp = "/Applications/OneDrop.app"
		if fi, err := os.Stat(stdApp); err == nil && fi.IsDir() {
			appCand = stdApp
		} else if cur := detectCurrentAppBundle(); cur != "" {
			if fi, err := os.Stat(cur); err == nil && fi.IsDir() {
				appCand = cur
			}
		}
	}
	if appCand != "" {
		if fi, err := os.Stat(appCand); err == nil && fi.IsDir() {
			plan.AppBundle = appCand
		}
	}

	// 3. CLI symlinks.
	seenLink := make(map[string]bool)
	var cliCands []string
	explicitCands := len(opts.CLICandidates) > 0
	if explicitCands {
		cliCands = append(cliCands, opts.CLICandidates...)
	} else {
		for _, dir := range candidateCLILinkDirs(home) {
			cliCands = append(cliCands, filepath.Join(dir, "onedrop"))
		}
		if found, err := exec.LookPath("onedrop"); err == nil && found != "" {
			cliCands = append(cliCands, found)
		}
	}
	for _, cand := range cliCands {
		clean := filepath.Clean(cand)
		if seenLink[clean] {
			continue
		}
		if isOneDropOwnedLink(clean, explicitCands) {
			seenLink[clean] = true
			plan.CLILinks = append(plan.CLILinks, clean)
		}
	}

	// 4. Companion skill directories / symlinks.
	skillCands := opts.SkillPaths
	if len(skillCands) == 0 && home != "" {
		skillCands = []string{
			filepath.Join(home, ".agents", "skills", "onedrop-workflow"),
			filepath.Join(home, ".claude", "skills", "onedrop-workflow"),
			filepath.Join(home, ".agents", "skills", "onedrop-learn"),
			filepath.Join(home, ".claude", "skills", "onedrop-learn"),
		}
	}
	for _, sp := range skillCands {
		if sp == "" {
			continue
		}
		if _, err := os.Lstat(sp); err == nil {
			plan.SkillPaths = append(plan.SkillPaths, filepath.Clean(sp))
		}
	}

	// 5. User data root (~/.onedrop/).
	dataDir := ""
	if strings.TrimSpace(cfg.DropsDir) != "" {
		dataDir = filepath.Dir(filepath.Clean(cfg.DropsDir))
	} else if home != "" {
		dataDir = filepath.Join(home, ".onedrop")
	}
	if dataDir != "" {
		if fi, err := os.Stat(dataDir); err == nil && fi.IsDir() {
			plan.DataDir = dataDir
			if cfg.DropsDir != "" {
				if entries, err := os.ReadDir(cfg.DropsDir); err == nil {
					for _, e := range entries {
						if e.IsDir() {
							if _, statErr := os.Stat(filepath.Join(cfg.DropsDir, e.Name(), "DROP.md")); statErr == nil {
								plan.DropsCount++
							}
						}
					}
				}
			}
			if cfg.LogsDir != "" {
				if entries, err := os.ReadDir(cfg.LogsDir); err == nil {
					for _, e := range entries {
						if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
							plan.LogsCount++
						}
					}
				}
			}
		}
	}
	return plan
}

// FormatUninstallPlanSummary formats detected OneDrop components into a concise summary.
func FormatUninstallPlanSummary(plan UninstallPlan) string {
	var b strings.Builder
	b.WriteString("已检测到以下 OneDrop 组件:\n")
	if plan.DaemonRunning {
		fmt.Fprintf(&b, "  • 运行中进程: PID %d\n", plan.DaemonPID)
	}
	if plan.AppBundle != "" {
		fmt.Fprintf(&b, "  • 桌面应用:   %s\n", plan.AppBundle)
	} else {
		b.WriteString("  • 桌面应用:   (未在 /Applications 找到 OneDrop.app)\n")
	}
	if len(plan.CLILinks) > 0 {
		fmt.Fprintf(&b, "  • CLI 软链:   %s\n", strings.Join(plan.CLILinks, ", "))
	} else {
		b.WriteString("  • CLI 软链:   (未安装)\n")
	}
	if len(plan.SkillPaths) > 0 {
		fmt.Fprintf(&b, "  • 配套 Skill: %s\n", strings.Join(plan.SkillPaths, ", "))
	}
	if plan.DataDir != "" {
		fmt.Fprintf(&b, "  • 指令与数据: %s（%d 个节点，%d 条运行日志）\n", plan.DataDir, plan.DropsCount, plan.LogsCount)
	} else {
		b.WriteString("  • 指令与数据: (无 ~/.onedrop 数据目录)\n")
	}
	return b.String()
}

func isSafeDataDirToPurge(dataDir, home string, allowTestDir bool) bool {
	clean := filepath.Clean(strings.TrimSpace(dataDir))
	if clean == "" || clean == "/" || clean == "." {
		return false
	}
	if home != "" && clean == filepath.Clean(home) {
		return false
	}
	if allowTestDir {
		return true
	}
	return filepath.Base(clean) == ".onedrop"
}

func removeSymlinkOrDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return os.Remove(path)
	}
	return os.RemoveAll(path)
}

// ExecuteUninstall removes OneDrop components according to opts.RemoveAllData.
func ExecuteUninstall(ctx context.Context, plan UninstallPlan, opts UninstallOptions) UninstallReport {
	rep := UninstallReport{DryRun: opts.DryRun}
	home := resolveHomeDir(opts.HomeDir)

	if opts.DryRun {
		if plan.DaemonRunning {
			rep.Removed = append(rep.Removed, fmt.Sprintf("process(PID %d)", plan.DaemonPID))
		}
		if plan.AppBundle != "" {
			rep.Removed = append(rep.Removed, plan.AppBundle)
		}
		rep.Removed = append(rep.Removed, plan.CLILinks...)
		if plan.SocketPath != "" {
			rep.Removed = append(rep.Removed, plan.SocketPath)
		}
		if opts.RemoveAllData {
			rep.Removed = append(rep.Removed, plan.SkillPaths...)
			if plan.DataDir != "" {
				rep.Removed = append(rep.Removed, plan.DataDir)
			}
		} else {
			rep.Kept = append(rep.Kept, plan.SkillPaths...)
			if plan.DataDir != "" {
				rep.Kept = append(rep.Kept, plan.DataDir)
			}
		}
		return rep
	}

	// 1. Stop running desktop daemon cleanly.
	if !opts.SkipProcessStop && plan.DaemonRunning {
		if runtimeDir := ""; plan.DataDir != "" {
			runtimeDir = filepath.Join(plan.DataDir, "runtime")
			qCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
			_, _ = SendIPCRequest(qCtx, runtimeDir, IPCRequest{Op: "quit"})
			cancel()
			time.Sleep(180 * time.Millisecond)
		}
		if plan.DaemonPID > 0 && plan.DaemonPID != os.Getpid() {
			if err := syscall.Kill(plan.DaemonPID, 0); err == nil {
				_ = syscall.Kill(plan.DaemonPID, syscall.SIGTERM)
				time.Sleep(120 * time.Millisecond)
			}
		}
		rep.Removed = append(rep.Removed, fmt.Sprintf("daemon(PID %d)", plan.DaemonPID))
	}

	// 2. Remove OneDrop CLI symlinks.
	for _, link := range plan.CLILinks {
		if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("删除 CLI %s 失败: %v", link, err))
		} else {
			rep.Removed = append(rep.Removed, link)
		}
	}

	// 3. Remove IPC socket if left behind.
	if plan.SocketPath != "" {
		if err := os.Remove(plan.SocketPath); err != nil && !os.IsNotExist(err) {
			rep.Errors = append(rep.Errors, fmt.Sprintf("清理通信端点 %s 失败: %v", plan.SocketPath, err))
		} else {
			rep.Removed = append(rep.Removed, plan.SocketPath)
		}
	}

	// 4. Purge or preserve user data + companion skills.
	if opts.RemoveAllData {
		for _, sp := range plan.SkillPaths {
			if err := removeSymlinkOrDir(sp); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("移除 Skill %s 失败: %v", sp, err))
			} else {
				rep.Removed = append(rep.Removed, sp)
			}
		}
		if plan.DataDir != "" {
			if !isSafeDataDirToPurge(plan.DataDir, home, opts.AllowTestDataDir) {
				rep.Errors = append(rep.Errors, fmt.Sprintf("安全拦截: 拒绝删除异常数据目录 %s", plan.DataDir))
			} else if err := os.RemoveAll(plan.DataDir); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("移除数据目录 %s 失败: %v", plan.DataDir, err))
			} else {
				rep.Removed = append(rep.Removed, plan.DataDir)
			}
		}
	} else {
		rep.Kept = append(rep.Kept, plan.SkillPaths...)
		if plan.DataDir != "" {
			rep.Kept = append(rep.Kept, plan.DataDir)
		}
	}

	// 5. Remove .app bundle (deferred when self-uninstalling from inside GUI).
	if plan.AppBundle != "" {
		if opts.DeferAppRemoval {
			cmd := exec.Command("/bin/sh", "-c", `sleep 0.45; rm -rf "$1"`, "_", plan.AppBundle)
			if err := cmd.Start(); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("安排退出后移除应用 %s 失败: %v", plan.AppBundle, err))
			} else {
				rep.DeferredAppBundle = plan.AppBundle
				rep.Removed = append(rep.Removed, plan.AppBundle)
			}
		} else {
			if err := os.RemoveAll(plan.AppBundle); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("移除应用 %s 失败: %v", plan.AppBundle, err))
			} else {
				rep.Removed = append(rep.Removed, plan.AppBundle)
			}
		}
	}

	return rep
}
