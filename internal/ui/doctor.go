package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
)

// DiagnosticOptions controls optional live checks executed during BuildDiagnosticReport.
type DiagnosticOptions struct {
	RunPing      bool
	PingTimeout  time.Duration
	MaxFailures  int
	IncludeDraft bool
}

// DiagnosticDaemon captures desktop daemon reachability and local counts.
type DiagnosticDaemon struct {
	Running       bool   `json:"running"`
	PID           int    `json:"pid,omitempty"`
	DropsCount    int    `json:"drops_count"`
	RunningCount  int    `json:"running_count,omitempty"`
	StickiesCount int    `json:"stickies_count"`
	SocketPath    string `json:"socket_path,omitempty"`
}

// DiagnosticCLI records `onedrop` binary availability in PATH.
type DiagnosticCLI struct {
	Installed bool   `json:"installed"`
	LinkPath  string `json:"link_path,omitempty"`
	InPATH    bool   `json:"in_path"`
}

// DiagnosticPaths enumerates all OneDrop workspace files so external Agents can inspect directly.
type DiagnosticPaths struct {
	ConfigPath   string `json:"config_path,omitempty"`
	DropsDir     string `json:"drops_dir,omitempty"`
	RegistryPath string `json:"registry_path,omitempty"`
	DispatchPath string `json:"dispatch_path,omitempty"`
	LogsDir      string `json:"logs_dir,omitempty"`
	RuntimeDir   string `json:"runtime_dir,omitempty"`
	StickiesPath string `json:"stickies_path,omitempty"`
	MetricsPath  string `json:"metrics_path,omitempty"`
}

// DiagnosticConfig summarizes non-secret ~/.onedrop/config.yaml settings.
type DiagnosticConfig struct {
	ConfigExists    bool                             `json:"config_exists"`
	DefaultAgent    string                           `json:"default_agent"`
	DefaultModel    string                           `json:"default_model,omitempty"`
	DecisionAgent   string                           `json:"decision_agent"`
	DecisionModel   string                           `json:"decision_model,omitempty"`
	DispatchMode    string                           `json:"dispatch_mode"`
	DefaultWorkDir  string                           `json:"default_cwd,omitempty"`
	TerminalApp     string                           `json:"terminal_app,omitempty"`
	SentinelsPaused bool                             `json:"sentinels_paused"`
	Engines         map[string]runner.EngineDefaults `json:"engines,omitempty"`
	VarKeys         []string                         `json:"var_keys,omitempty"` // keys only, never secret values
}

// DiagnosticAgent summarizes one external Agent CLI's PATH availability and optional live ping result.
type DiagnosticAgent struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Binary     string `json:"binary"`
	Installed  bool   `json:"installed"`
	BinaryPath string `json:"binary_path,omitempty"`
	PingStatus string `json:"ping_status"` // skipped | pass | fail | unavailable
	PingModel  string `json:"ping_model,omitempty"`
	PingDetail string `json:"ping_detail,omitempty"`
	PingMs     int64  `json:"ping_ms,omitempty"`
}

// DiagnosticValidation captures workspace DROP.md, live_blocks, and DISPATCH.md validation status.
type DiagnosticValidation struct {
	ValidDrops int      `json:"valid_drops"`
	Warnings   []string `json:"warnings,omitempty"`
	Errors     []string `json:"errors,omitempty"`
}

// DiagnosticFailure points directly to one recent failed or warned run log.
type DiagnosticFailure struct {
	Time        string `json:"time"`
	DropID      string `json:"drop_id"`
	Status      string `json:"status"`
	Headline    string `json:"headline"`
	EngineModel string `json:"engine_model,omitempty"`
	LogPath     string `json:"log_path"`
}

// DiagnosticReport is the canonical read-only self-diagnosis snapshot shared by CLI `onedrop doctor`
// and the desktop UI's Agent troubleshooting copy helper.
type DiagnosticReport struct {
	GeneratedAt    string               `json:"generated_at"`
	Healthy        bool                 `json:"healthy"`
	Daemon         DiagnosticDaemon     `json:"daemon"`
	CLI            DiagnosticCLI        `json:"cli"`
	Paths          DiagnosticPaths      `json:"paths"`
	Config         DiagnosticConfig     `json:"config"`
	Agents         []DiagnosticAgent    `json:"agents"`
	Validation     DiagnosticValidation `json:"validation"`
	RecentFailures []DiagnosticFailure  `json:"recent_failures,omitempty"`
}

// BuildDiagnosticReport gathers live daemon, CLI, config, validation, and failure-log state cleanly.
func BuildDiagnosticReport(ctx context.Context, cfg Config, opts DiagnosticOptions) DiagnosticReport {
	if ctx == nil {
		ctx = context.Background()
	}
	maxFail := opts.MaxFailures
	if maxFail <= 0 {
		maxFail = 6
	}
	userCfg := LoadUserConfig(cfg.ConfigPath)
	runOpts := userCfg.RunOptions()

	regPath := cfg.RegistryPath
	if regPath == "" && cfg.DropsDir != "" {
		regPath = filepath.Join(filepath.Dir(cfg.DropsDir), "registry.yaml")
	}
	dispPath := drop.DispatchFilePath(cfg.DropsDir)
	stickiesPath := cfg.StickiesPath
	if stickiesPath == "" && cfg.RuntimeDir != "" {
		stickiesPath = filepath.Join(cfg.RuntimeDir, "stickies.json")
	}
	metricsPath := ""
	if cfg.RuntimeDir != "" {
		metricsPath = filepath.Join(cfg.RuntimeDir, "metrics.jsonl")
	}

	var varKeys []string
	for k := range userCfg.Vars {
		varKeys = append(varKeys, k)
	}
	sort.Strings(varKeys)

	_, cfgErr := os.Stat(cfg.ConfigPath)

	rep := DiagnosticReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Paths: DiagnosticPaths{
			ConfigPath:   cfg.ConfigPath,
			DropsDir:     cfg.DropsDir,
			RegistryPath: regPath,
			DispatchPath: dispPath,
			LogsDir:      cfg.LogsDir,
			RuntimeDir:   cfg.RuntimeDir,
			StickiesPath: stickiesPath,
			MetricsPath:  metricsPath,
		},
		Config: DiagnosticConfig{
			ConfigExists:    cfgErr == nil,
			DefaultAgent:    runOpts.DefaultAgent,
			DefaultModel:    runOpts.Model,
			DecisionAgent:   runOpts.DecisionAgent,
			DecisionModel:   runOpts.DecisionModel,
			DispatchMode:    userCfg.DispatchMode,
			DefaultWorkDir:  runOpts.DefaultWorkDir,
			TerminalApp:     userCfg.TerminalApp,
			SentinelsPaused: userCfg.SentinelsPaused,
			Engines:         userCfg.Engines,
			VarKeys:         varKeys,
		},
	}
	if rep.Config.DispatchMode == "" {
		rep.Config.DispatchMode = DispatchModeAuto
	}

	// 1. Daemon reachability (non-blocking 400ms ping).
	if cfg.RuntimeDir != "" {
		pingCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		resp, err := SendIPCRequest(pingCtx, cfg.RuntimeDir, IPCRequest{Op: "ping"})
		cancel()
		rep.Daemon.SocketPath = SocketPath(cfg.RuntimeDir)
		if err == nil && resp.OK {
			rep.Daemon.Running = true
			rep.Daemon.PID = resp.PID
			rep.Daemon.DropsCount = resp.DropsCount
			rep.Daemon.RunningCount = resp.RunningCount
			rep.Daemon.StickiesCount = resp.StickiesCount
		} else {
			drops, _ := drop.LoadAll(cfg.DropsDir)
			rep.Daemon.DropsCount = len(drops)
			rep.Daemon.StickiesCount = len(LoadStickies(stickiesPath))
		}
	}

	// 2. CLI install state.
	cliSt := DetectCLIInstallStatus()
	rep.CLI = DiagnosticCLI{
		Installed: cliSt.Installed,
		LinkPath:  cliSt.LinkPath,
		InPATH:    cliSt.InPATH,
	}

	// 3. Agents PATH + optional Ping.
	statuses := runner.ProbeAgents()
	var pingOrch *runner.Orchestrator
	if opts.RunPing {
		pingOrch = runner.NewOrchestrator(cfg.LogsDir, cfg.RuntimeDir)
		pingOrch.SetOptions(runOpts)
	}
	pingTimeout := opts.PingTimeout
	if pingTimeout <= 0 {
		pingTimeout = 20 * time.Second
	}
	for _, st := range statuses {
		da := DiagnosticAgent{
			ID:         st.ID,
			Label:      st.ShortLabel,
			Binary:     st.Binary,
			Installed:  st.Installed,
			BinaryPath: st.BinaryPath,
			PingStatus: "skipped",
		}
		if ed, ok := runOpts.Engines[st.ID]; ok && strings.TrimSpace(ed.Model) != "" {
			da.PingModel = strings.TrimSpace(ed.Model)
		} else if st.ID == runOpts.DecisionAgent && strings.TrimSpace(runOpts.DecisionModel) != "" {
			da.PingModel = strings.TrimSpace(runOpts.DecisionModel)
		} else if st.ID == runOpts.DefaultAgent && strings.TrimSpace(runOpts.Model) != "" {
			da.PingModel = strings.TrimSpace(runOpts.Model)
		}
		if !st.Installed {
			da.PingStatus = "unavailable"
		} else if opts.RunPing && pingOrch != nil {
			// Ping configured decision/default engines eagerly, plus any other installed engines.
			pCtx, pCancel := context.WithTimeout(ctx, pingTimeout)
			res := pingOrch.PingModel(pCtx, st.ID, da.PingModel)
			pCancel()
			da.PingMs = res.Elapsed.Milliseconds()
			if res.OK {
				da.PingStatus = "pass"
				da.PingDetail = compactPreview(strings.TrimSpace(res.Reply), 60)
			} else {
				da.PingStatus = "fail"
				da.PingDetail = compactPreview(strings.TrimSpace(res.ErrText), 140)
			}
		}
		rep.Agents = append(rep.Agents, da)
	}

	// 4. Workspace DROP.md + live_blocks + DISPATCH.md validation.
	if cfg.DropsDir != "" {
		vc, warns, errs := drop.ValidateWorkspace(cfg.DropsDir, dispPath)
		rep.Validation.ValidDrops = vc
		rep.Validation.Warnings = warns
		rep.Validation.Errors = errs
	}

	// 5. Recent failed/warned logs.
	if cfg.LogsDir != "" {
		recs := runner.ListRunHistory(cfg.LogsDir, 40)
		for _, r := range recs {
			if r.Passed && r.Status == "pass" {
				continue
			}
			rep.RecentFailures = append(rep.RecentFailures, DiagnosticFailure{
				Time:        r.Time.Format("2006-01-02 15:04:05"),
				DropID:      r.DropID,
				Status:      r.Status,
				Headline:    compactPreview(r.Headline, 72),
				EngineModel: r.EngineModel,
				LogPath:     r.LogPath,
			})
			if len(rep.RecentFailures) >= maxFail {
				break
			}
		}
	}

	rep.Healthy = len(rep.Validation.Errors) == 0
	for _, a := range rep.Agents {
		if (a.ID == rep.Config.DecisionAgent || a.ID == rep.Config.DefaultAgent) && !a.Installed {
			rep.Healthy = false
		}
		if a.PingStatus == "fail" && (a.ID == rep.Config.DecisionAgent || a.ID == rep.Config.DefaultAgent) {
			rep.Healthy = false
		}
	}
	return rep
}

// FormatDiagnosticText renders a clear plain-text report + OneDrop troubleshooting map for humans and AI Agents.
func FormatDiagnosticText(rep DiagnosticReport) string {
	var b strings.Builder
	b.WriteString("# OneDrop 诊断报告 (Diagnostic Report)\n\n")
	fmt.Fprintf(&b, "- 生成时间: %s\n", rep.GeneratedAt)

	if rep.Daemon.Running {
		fmt.Fprintf(&b, "- 桌面守护进程: 运行中 (PID %d · %d 节点 · %d 运行中 · %d 桌面便签)\n",
			rep.Daemon.PID, rep.Daemon.DropsCount, rep.Daemon.RunningCount, rep.Daemon.StickiesCount)
	} else {
		fmt.Fprintf(&b, "- 桌面守护进程: 未启动（%d 节点 · %d 持久化便签）\n", rep.Daemon.DropsCount, rep.Daemon.StickiesCount)
	}
	if rep.CLI.Installed {
		pState := "已在 PATH"
		if !rep.CLI.InPATH {
			pState = "未在当前 PATH"
		}
		fmt.Fprintf(&b, "- CLI 软链: %s (%s)\n", rep.CLI.LinkPath, pState)
	} else {
		b.WriteString("- CLI 软链: 未安装到 PATH（可运行 `/Applications/OneDrop.app/Contents/MacOS/OneDrop install-cli`）\n")
	}

	b.WriteString("\n## 1. 全局配置 (~/.onedrop/config.yaml)\n")
	fmt.Fprintf(&b, "- 配置文件: %s (存在=%v)\n", rep.Paths.ConfigPath, rep.Config.ConfigExists)
	fmt.Fprintf(&b, "- 调度 / 建节点 / 改写引擎 (`decision_agent`): %s", rep.Config.DecisionAgent)
	if rep.Config.DecisionModel != "" {
		fmt.Fprintf(&b, " (model=%s)", rep.Config.DecisionModel)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "- 默认执行引擎 (`default_agent`): %s", rep.Config.DefaultAgent)
	if rep.Config.DefaultModel != "" {
		fmt.Fprintf(&b, " (model=%s)", rep.Config.DefaultModel)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "- 智能调度模式 (`dispatch_mode`): %s\n", rep.Config.DispatchMode)
	if rep.Config.DefaultWorkDir != "" {
		fmt.Fprintf(&b, "- 默认启动目录 (`default_cwd`): %s\n", rep.Config.DefaultWorkDir)
	}
	if rep.Config.TerminalApp != "" {
		fmt.Fprintf(&b, "- 接管终端 (`terminal_app`): %s\n", rep.Config.TerminalApp)
	}
	if len(rep.Config.VarKeys) > 0 {
		fmt.Fprintf(&b, "- 已配置 vars 键: %s\n", strings.Join(rep.Config.VarKeys, ", "))
	} else {
		b.WriteString("- 已配置 vars 键: (无)\n")
	}

	b.WriteString("\n## 2. 本机 Agent CLI 检测\n")
	for _, a := range rep.Agents {
		if !a.Installed {
			fmt.Fprintf(&b, "- %-7s %-11s : 未检测到 `%s`\n", a.ID, "("+a.Label+")", a.Binary)
			continue
		}
		line := fmt.Sprintf("- %-7s %-11s : %s", a.ID, "("+a.Label+")", a.BinaryPath)
		switch a.PingStatus {
		case "pass":
			line += fmt.Sprintf(" | PING PASS (%dms): %s", a.PingMs, a.PingDetail)
		case "fail":
			line += fmt.Sprintf(" | PING FAIL (%dms): %s", a.PingMs, a.PingDetail)
		}
		if a.PingModel != "" {
			line += fmt.Sprintf(" [model=%s]", a.PingModel)
		}
		b.WriteString(line + "\n")
	}

	b.WriteString("\n## 3. 节点与调度规则校验 (`onedrop validate`)\n")
	fmt.Fprintf(&b, "- 有效节点数: %d | 警告: %d | 错误: %d\n",
		rep.Validation.ValidDrops, len(rep.Validation.Warnings), len(rep.Validation.Errors))
	for _, w := range rep.Validation.Warnings {
		fmt.Fprintf(&b, "  - WARN: %s\n", w)
	}
	for _, e := range rep.Validation.Errors {
		fmt.Fprintf(&b, "  - FAIL: %s\n", e)
	}

	b.WriteString("\n## 4. 最近异常日志（含执行 / 调度 / 建节点 / 改写记录）\n")
	if len(rep.RecentFailures) == 0 {
		b.WriteString("- 最近记录无 FAIL / WARN。\n")
	} else {
		for _, f := range rep.RecentFailures {
			meta := strings.ToUpper(f.Status)
			if f.EngineModel != "" {
				meta += " · " + f.EngineModel
			}
			fmt.Fprintf(&b, "- [%s] %s (%s) — %s\n  log: %s\n",
				f.Time, f.DropID, meta, f.Headline, f.LogPath)
		}
	}

	b.WriteString("\n## 5. 给 AI Agent 的全量排障地图（文件坐标与常用命令）\n")
	fmt.Fprintf(&b, "- 配置中心: `%s`\n", rep.Paths.ConfigPath)
	fmt.Fprintf(&b, "- 节点目录: `%s`（每个节点 `<id>/DROP.md` + `scripts/` + `references/`）\n", rep.Paths.DropsDir)
	fmt.Fprintf(&b, "- 节点注册表: `%s`（自动维护）\n", rep.Paths.RegistryPath)
	fmt.Fprintf(&b, "- 智能调度规则: `%s`\n", rep.Paths.DispatchPath)
	fmt.Fprintf(&b, "- 运行与建节点日志目录: `%s`（Markdown 含执行命令、输入与原始 stdout/stderr）\n", rep.Paths.LogsDir)
	fmt.Fprintf(&b, "- 指标与运行时: `%s` | `%s`\n", rep.Paths.MetricsPath, rep.Paths.StickiesPath)
	b.WriteString("\n常见故障定位速查（Agent 请按用户现象直接读取对应文件或跑以下命令）：\n" +
		"1. **新建节点 / AI 改写失败**：读取日志目录中最近的 `*-forge-drop-*` / `*-refine-drop-*` 文件；新建与改写使用 `decision_agent`（不是单卡表单的偏好引擎），运行 `onedrop ping --agent <decision_agent>` 查连通性；Agent 自身建节点更推荐先看 `onedrop skill`，再用 `onedrop create <id> --stdin` + `onedrop validate <id>` 一步到位。\n" +
		"2. **节点运行报错 / 权限被拒 / MCP 异常**：读取上文「最近异常日志」里的 `.md` 文件看执行命令与 `rawLog`；终端同步复现：`onedrop run <drop-id> [输入文件或文本] --headless`。若使用 `agy` 报权限被拒，检查 `cwd` / `add_dirs`、`~/.gemini/antigravity-cli/settings.json` 或 `permission: full`。\n" +
		"3. **动态卡片 `live_blocks` 离线或不更新**：运行 `onedrop live <drop-id> --reason open --json` 无痕试跑（不写日志），检查 `DROP.md` 中 `live_blocks[].source` 权限与超时。\n" +
		"4. **节点未出现在面板或改完未生效**：运行 `onedrop validate [<drop-id> | --dispatch]` 检查 YAML 语法、引号（如 `\"{{vars.xxx}}\"`）或 `.sh` 可执行权限。\n" +
		"5. **需要带连通性实测再看一次**：运行 `onedrop doctor --ping`（或 `--json`）。\n")
	return b.String()
}

// FormatAgentPrompt wraps the live diagnostic report in a ready-to-paste prompt for any external AI Agent.
func FormatAgentPrompt(rep DiagnosticReport, focusHint string) string {
	var b strings.Builder
	b.WriteString("请帮我排查本机 OneDrop 遇到的问题。下面是我本机的实时诊断报告与排障坐标；请先读取其中的报错摘要和对应日志文件，再定位根因并直接给出或执行修复方案（修改节点/配置后请运行 `onedrop validate` 验证）：\n\n")
	if strings.TrimSpace(focusHint) != "" {
		b.WriteString("## 当前现场报错\n")
		b.WriteString(strings.TrimSpace(focusHint))
		b.WriteString("\n\n")
	}
	b.WriteString(FormatDiagnosticText(rep))
	return b.String()
}
