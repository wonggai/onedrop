package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"onedrop/internal/drop"
	"onedrop/internal/runner"
	onedropui "onedrop/internal/ui"
)

const cliVersion = "1.0.0"

// isCLIInvocation returns false when launched as a macOS GUI app (no args, -demo, or LaunchServices -psn_/-NS flags)
// and true whenever a CLI subcommand or help/version flag is passed.
func isCLIInvocation(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, a := range args {
		t := strings.TrimSpace(a)
		if t == "" {
			continue
		}
		if t == "-demo" || t == "--demo" || strings.HasPrefix(t, "-psn_") || strings.HasPrefix(t, "-NS") {
			continue
		}
		return true
	}
	return false
}

type repeatStrings []string

func (r *repeatStrings) String() string { return strings.Join(*r, ", ") }
func (r *repeatStrings) Set(v string) error {
	*r = append(*r, v)
	return nil
}

func runCLI(ctx context.Context, cfg onedropui.Config, args []string) int {
	stdinPipe := false
	if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) == 0 {
		stdinPipe = true
	}
	return runCLIWithIO(ctx, cfg, args, os.Stdin, stdinPipe, os.Stdout, os.Stderr)
}

func runCLIWithIO(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdinIsPipe bool,
	stdout, stderr io.Writer,
) int {
	if len(args) == 0 {
		printCLIUsage(stdout)
		return 0
	}
	sub := strings.TrimSpace(args[0])
	rest := args[1:]

	switch sub {
	case "help", "-h", "--help":
		printCLIUsage(stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "onedrop %s\n", cliVersion)
		return 0
	case "notify", "pin":
		return cmdNotify(ctx, cfg, rest, stdin, stdinIsPipe, stdout, stderr)
	case "task":
		return cmdTask(ctx, cfg, rest, stdin, stdinIsPipe, stdout, stderr)
	case "wrap":
		return cmdWrap(ctx, cfg, rest, stdin, stdout, stderr)
	case "dismiss":
		return cmdDismiss(ctx, cfg, rest, stdout, stderr)
	case "list", "ls":
		return cmdList(cfg, rest, stdout, stderr)
	case "inspect":
		return cmdInspect(cfg, rest, stdout, stderr)
	case "create":
		return cmdCreate(ctx, cfg, rest, stdin, stdinIsPipe, stdout, stderr)
	case "learn":
		return cmdLearn(ctx, cfg, rest, stdin, stdinIsPipe, stdout, stderr)
	case "forge":
		return cmdForge(ctx, cfg, rest, stdout, stderr)
	case "edit":
		return cmdEdit(ctx, cfg, rest, stdout, stderr)
	case "enable":
		return cmdToggleEnable(ctx, cfg, rest, true, stdout, stderr)
	case "disable":
		return cmdToggleEnable(ctx, cfg, rest, false, stdout, stderr)
	case "rm", "remove":
		return cmdRemove(ctx, cfg, rest, stdout, stderr)
	case "uninstall":
		if len(rest) == 0 || strings.HasPrefix(strings.TrimSpace(rest[0]), "-") {
			return cmdUninstallApp(ctx, cfg, rest, stdin, stdout, stderr)
		}
		return cmdRemove(ctx, cfg, rest, stdout, stderr)
	case "validate":
		return cmdValidate(cfg, rest, stdout, stderr)
	case "run":
		return cmdRunNode(ctx, cfg, rest, stdout, stderr)
	case "live":
		return cmdLive(ctx, cfg, rest, stdout, stderr)
	case "dispatch":
		return cmdDispatch(ctx, cfg, rest, stdout, stderr)
	case "ping":
		return cmdPing(ctx, cfg, rest, stdout, stderr)
	case "logs":
		return cmdLogs(cfg, rest, stdout, stderr)
	case "open":
		return cmdOpenBoard(ctx, cfg, rest, stdout, stderr)
	case "status":
		return cmdStatus(ctx, cfg, stdout)
	case "doctor":
		return cmdDoctor(ctx, cfg, rest, stdout, stderr)
	case "skill":
		return cmdSkill(cfg, rest, stdout, stderr)
	case "schema":
		return cmdSchema(rest, stdout)
	case "examples":
		printCLIExamples(stdout)
		return 0
	case "install-cli":
		return cmdInstallCLI(cfg, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "未知子命令 %q（运行 `onedrop --help` 查看完整指令）\n", sub)
		return 2
	}
}

func printCLIUsage(w io.Writer) {
	fmt.Fprint(w, `OneDrop CLI — 外部项目桌面提醒接入 & 零负担节点编排

用法:
  onedrop <command> [flags]

外部提醒与任务生命周期接入 (自动唤醒桌面微条与 12 类液态玻璃便签):
  notify (pin)    推送或原地更新桌面便签卡片（支持简易参数、12-Block JSON 或 --wait 交互回调）
  task            驱动桌面 38px 实时运行胶囊: task start | task step | task done
  wrap            零侵入包裹任意命令: 运行期驱动桌面胶囊，结束自动弹通过/告警卡片（透传退出码）
  dismiss         按 --key 或 --all 关闭桌面便签卡片

节点管理与运行 (无需预装全局 Skill，任何脚本或 AI Agent 均可直接调用):
  list (ls)       列出已安装的 OneDrop 节点 (--json 输出结构化目录)
  inspect <id>    查看节点配置与 DROP.md 详情
  create <id>     原生创建并校验节点（支持参数快捷创建或 --stdin 写入完整 DROP.md）
  learn [经验]    从经验或会话摘要提炼 DROP.md，先预览再用 --apply 确认
  forge "<需求>"  调用 AI 引擎一句话自动生成并校验新节点
  edit <id>       修改节点引擎/模型/目录/输出/便签档位，或 --refine "<指令>" AI 改写
  enable/disable  启用或停用指定节点
  rm <id>         卸载指定节点并同步 registry.yaml
  validate [id]   原生 Go 校验全部或单个 DROP.md、脚本可执行权限与 DISPATCH.md
  run <id> [输入] 触发指定节点（默认联动桌面浮岛；加 --headless 在终端同步执行并输出结果）
  live <id>       零写入无痕试跑节点的 live_blocks 动态块脚本（支持 --param k=v --reason open|interval|manual --json）
  dispatch [输入] 触发智能调度（支持文件、文本或 --clip 剪贴板）
  ping            测试指定或默认 AI 引擎/模型连通性
  logs [id]       查看最近执行记录 (-n 条数)
  open [id]       呼出桌面逻辑面板（可聚焦指定节点）
  status          查看桌面守护进程、节点数、CLI 软链与配套 Skill 状态
  doctor          一键自检并生成给 AI Agent 排障的诊断包与文件坐标（支持 --ping / --prompt / --json）

AI 按需规范与安装 (零上下文常驻开销):
  skill           按需向 stdout 打印内嵌 SKILL.md 完整规范（`+"`onedrop skill install`"+` 可选全局安装）
  schema          输出 12 类卡片 JSON 结构规范与最小 DROP.md 模板（--full 输出完整 CARD_SPEC.md）
  examples        输出 Shell / wrap / --wait / Python / Claude Hook / Agent 建节点示例
  install-cli     一键将 onedrop 软链安装到 PATH (~/.local/bin 或 /opt/homebrew/bin)
  uninstall       交互式卸载 OneDrop（可选择仅卸应用与 CLI，或 --all 彻底清空全部指令与数据）
`)
}

// reorderFlagsFirst moves flag tokens ahead of positional arguments while stopping cleanly at `--`
// so commands like `onedrop create my-node --title "Demo"` work regardless of flag order.
func reorderFlagsFirst(args []string, boolFlags map[string]bool) []string {
	var flagsPart []string
	var posPart []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			posPart = append(posPart, args[i:]...)
			break
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			flagsPart = append(flagsPart, tok)
			name := strings.TrimLeft(tok, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				continue
			}
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flagsPart = append(flagsPart, args[i])
			}
			continue
		}
		posPart = append(posPart, tok)
	}
	return append(flagsPart, posPart...)
}

type notifyFlagSet struct {
	key             string
	title           string
	headline        string
	status          string
	metric          string
	cardPreset      string
	tier            string
	pos             string
	source          string
	cwd             string
	detail          string
	detailFile      string
	jsonSpec        string
	ttlRaw          string
	timeoutRaw      string
	onlyFail        bool
	silent          bool
	wait            bool
	keepOpenOnClick bool
	summaries       repeatStrings
	kvs             repeatStrings
	checks          repeatStrings
	links           repeatStrings
	actions         repeatStrings
}

func bindNotifyFlags(fs *flag.FlagSet, nf *notifyFlagSet) map[string]bool {
	fs.StringVar(&nf.key, "key", "", "便签幂等更新键（同 key 原地刷新不堆叠）")
	fs.StringVar(&nf.key, "k", "", "便签幂等更新键（简写）")
	fs.StringVar(&nf.title, "title", "", "卡片标题")
	fs.StringVar(&nf.title, "t", "", "卡片标题（简写）")
	fs.StringVar(&nf.headline, "headline", "", "核心结论摘要")
	fs.StringVar(&nf.headline, "H", "", "核心结论摘要（简写）")
	fs.StringVar(&nf.status, "status", "", "状态: pass | warn | fail")
	fs.StringVar(&nf.status, "s", "", "状态（简写）")
	fs.StringVar(&nf.metric, "metric", "", "右上角指标胶囊（如 1.4s / 3 项告警）")
	fs.StringVar(&nf.metric, "m", "", "右上角指标胶囊（简写）")
	fs.StringVar(&nf.cardPreset, "card", "", "卡片原型: auto | dashboard | reply | briefing | diff | alert | mini")
	fs.StringVar(&nf.tier, "tier", "", "默认展开档位: peek | standard | wide")
	fs.StringVar(&nf.pos, "pos", "", "屏幕停靠方位: top-right | bottom-right | top-left | bottom-left | right-center")
	fs.StringVar(&nf.source, "source", "", "底栏来源标识（默认 CLI）")
	fs.StringVar(&nf.cwd, "cwd", "", "按钮内联 shell 动作的工作目录")
	fs.StringVar(&nf.detail, "detail", "", "详情页 Markdown 正文")
	fs.StringVar(&nf.detailFile, "detail-file", "", "从文件读取详情页 Markdown 正文")
	fs.StringVar(&nf.jsonSpec, "json", "", "完整 12-Block JSON 字符串、@文件路径 或 - (stdin)")
	fs.StringVar(&nf.ttlRaw, "ttl", "", "自动消失时长（如 15s / 2m）")
	fs.StringVar(&nf.timeoutRaw, "timeout", "", "--wait 最长等待时间（如 5m）")
	fs.BoolVar(&nf.onlyFail, "only-fail", false, "仅在 warn/fail 时弹卡（pass 静默并自动清理同 key 旧告警卡）")
	fs.BoolVar(&nf.silent, "silent", false, "静默贴卡，不弹顶部 Toast")
	fs.BoolVar(&nf.wait, "wait", false, "阻塞等待用户点击卡片按钮或关闭便签，并向 stdout 输出 JSON 回调")
	fs.BoolVar(&nf.keepOpenOnClick, "keep-open", false, "点击按钮后保留便签不自动收起")
	fs.Var(&nf.summaries, "summary", "摘要行（可重复）")
	fs.Var(&nf.kvs, "kv", "键值对 k=v（可重复，自动聚合为 kv 块）")
	fs.Var(&nf.checks, "check", "核验清单项（可重复，支持 '[x] 已完成'，自动聚合为 checklist 块）")
	fs.Var(&nf.links, "link", "链接 '标题=URL或路径'（可重复，自动聚合为 links 块）")
	fs.Var(&nf.actions, "action", "交互按钮 'id:标题[:kind=target]'（可重复，kind 支持 callback|open|copy|copy_checked|run_drop|shell）")

	return map[string]bool{
		"only-fail": true,
		"silent":    true,
		"wait":      true,
		"keep-open": true,
		"h":         true,
		"help":      true,
	}
}

type rawExternalJSONPayload struct {
	Key         string                  `json:"key"`
	Title       string                  `json:"title"`
	Headline    string                  `json:"headline"`
	Status      string                  `json:"status"`
	Passed      *bool                   `json:"passed"`
	Metric      string                  `json:"metric"`
	CardPreset  string                  `json:"card"`
	Tier        string                  `json:"tier"`
	Position    string                  `json:"position"`
	Source      string                  `json:"source"`
	CWD         string                  `json:"cwd"`
	Summary     []string                `json:"summary"`
	Content     string                  `json:"content"`
	Checks      []runner.CheckResult    `json:"checks"`
	Blocks      []runner.CardBlock      `json:"blocks"`
	Links       []runner.ArtifactLink   `json:"links"`
	Suggestions []runner.NextSuggestion `json:"suggestions"`
	OutputFiles []string                `json:"output_files"`
	TTLSeconds  int                     `json:"ttl_sec"`
}

func buildExternalNotifyReq(
	nf notifyFlagSet,
	posArgs []string,
	stdin io.Reader,
	stdinIsPipe bool,
) (onedropui.ExternalNotifyReq, int, error) {
	var req onedropui.ExternalNotifyReq

	// 1. Load optional JSON payload (--json @file | --json '-' | --json '{...}' | piped stdin).
	var rawJSON []byte
	jsonSpec := strings.TrimSpace(nf.jsonSpec)
	if jsonSpec != "" {
		if jsonSpec == "-" {
			if stdin != nil {
				data, err := io.ReadAll(stdin)
				if err != nil {
					return req, 0, fmt.Errorf("读取 stdin JSON 失败: %w", err)
				}
				rawJSON = data
			}
		} else if strings.HasPrefix(jsonSpec, "@") {
			data, err := os.ReadFile(strings.TrimPrefix(jsonSpec, "@"))
			if err != nil {
				return req, 0, fmt.Errorf("读取 JSON 文件失败: %w", err)
			}
			rawJSON = data
		} else {
			rawJSON = []byte(jsonSpec)
		}
	} else if stdinIsPipe && stdin != nil && nf.title == "" && nf.headline == "" && len(posArgs) == 0 && len(nf.kvs) == 0 && len(nf.checks) == 0 {
		data, err := io.ReadAll(stdin)
		if err == nil && bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			rawJSON = data
		}
	}

	if len(bytes.TrimSpace(rawJSON)) > 0 {
		var parsed rawExternalJSONPayload
		if err := json.Unmarshal(rawJSON, &parsed); err != nil {
			return req, 0, fmt.Errorf("解析卡片 JSON 失败: %w", err)
		}
		req.Key = parsed.Key
		req.Title = parsed.Title
		req.Headline = parsed.Headline
		req.Status = parsed.Status
		if req.Status == "" && parsed.Passed != nil {
			if *parsed.Passed {
				req.Status = "pass"
			} else {
				req.Status = "fail"
			}
		}
		req.Metric = parsed.Metric
		req.CardPreset = parsed.CardPreset
		req.Tier = parsed.Tier
		req.Position = parsed.Position
		req.Source = parsed.Source
		req.CWD = parsed.CWD
		req.Summary = append(req.Summary, parsed.Summary...)
		req.Content = parsed.Content
		req.Checks = append(req.Checks, parsed.Checks...)
		req.Blocks = append(req.Blocks, parsed.Blocks...)
		req.Links = append(req.Links, parsed.Links...)
		req.Suggestions = append(req.Suggestions, parsed.Suggestions...)
		req.OutputFiles = append(req.OutputFiles, parsed.OutputFiles...)
		req.TTLSeconds = parsed.TTLSeconds
	}

	// 2. Apply CLI flag overrides.
	if nf.key != "" {
		req.Key = nf.key
	}
	if nf.title != "" {
		req.Title = nf.title
	}
	if nf.headline != "" {
		req.Headline = nf.headline
	} else if req.Headline == "" && len(posArgs) > 0 {
		req.Headline = strings.Join(posArgs, " ")
	}
	if nf.status != "" {
		req.Status = nf.status
	}
	if req.Status == "" {
		req.Status = "pass"
	}
	req.Status = onedropui.NormalizeExternalStatus(req.Status)

	if nf.metric != "" {
		req.Metric = nf.metric
	}
	if nf.cardPreset != "" {
		req.CardPreset = nf.cardPreset
	}
	if nf.tier != "" {
		req.Tier = nf.tier
	}
	if nf.pos != "" {
		req.Position = nf.pos
	}
	if nf.source != "" {
		req.Source = nf.source
	}
	if nf.cwd != "" {
		req.CWD = nf.cwd
	}
	if req.CWD == "" {
		if wd, err := os.Getwd(); err == nil {
			req.CWD = wd
		}
	}
	if len(nf.summaries) > 0 {
		req.Summary = append(req.Summary, nf.summaries...)
	}
	if nf.detailFile != "" {
		data, err := os.ReadFile(nf.detailFile)
		if err != nil {
			return req, 0, fmt.Errorf("读取 --detail-file 失败: %w", err)
		}
		req.Content = string(data)
	}
	if nf.detail != "" {
		req.Content = nf.detail
	}

	// 3. Build structured 12-block entries from shorthand flags (--kv, --check, --link, --action).
	if len(nf.kvs) > 0 {
		items := make([]runner.KVItem, 0, len(nf.kvs))
		for _, raw := range nf.kvs {
			k, v, ok := strings.Cut(raw, "=")
			if !ok {
				k, v, ok = strings.Cut(raw, ":")
			}
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" {
				items = append(items, runner.KVItem{Key: k, Value: v})
			}
		}
		if len(items) > 0 {
			req.Blocks = append(req.Blocks, runner.CardBlock{Type: "kv", Items: items})
		}
	}

	if len(nf.checks) > 0 {
		chkItems := make([]runner.ChecklistItem, 0, len(nf.checks))
		for idx, raw := range nf.checks {
			t := strings.TrimSpace(raw)
			checked := false
			switch {
			case strings.HasPrefix(t, "[x]"), strings.HasPrefix(t, "[X]"):
				checked = true
				t = strings.TrimSpace(t[3:])
			case strings.HasPrefix(t, "[ ]"):
				t = strings.TrimSpace(t[3:])
			}
			if t != "" {
				chkItems = append(chkItems, runner.ChecklistItem{
					ID:      strconv.Itoa(idx + 1),
					Text:    t,
					Checked: checked,
				})
			}
		}
		if len(chkItems) > 0 {
			req.Blocks = append(req.Blocks, runner.CardBlock{Type: "checklist", Checklist: chkItems})
		}
	}

	if len(nf.links) > 0 {
		linkItems := make([]runner.LinkItem, 0, len(nf.links))
		for _, raw := range nf.links {
			lbl, target, ok := strings.Cut(raw, "=")
			if !ok {
				target = strings.TrimSpace(raw)
				lbl = filepath.Base(target)
				if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
					lbl = target
				}
			}
			lbl, target = strings.TrimSpace(lbl), strings.TrimSpace(target)
			if target != "" {
				kind := "file"
				if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
					kind = "url"
				}
				linkItems = append(linkItems, runner.LinkItem{Label: lbl, Value: target, Kind: kind})
			}
		}
		if len(linkItems) > 0 {
			req.Blocks = append(req.Blocks, runner.CardBlock{Type: "links", Links: linkItems})
		}
	}

	if len(nf.actions) > 0 {
		actItems := make([]runner.BlockAction, 0, len(nf.actions))
		for idx, raw := range nf.actions {
			act, inlineCmd, err := parseCLIActionSpec(raw, idx)
			if err != nil {
				return req, 0, err
			}
			if inlineCmd != "" {
				if req.InlineActions == nil {
					req.InlineActions = make(map[string]string)
				}
				req.InlineActions[act.ID] = inlineCmd
			}
			actItems = append(actItems, act)
		}
		if len(actItems) > 0 {
			req.Blocks = append(req.Blocks, runner.CardBlock{Type: "actions", Actions: actItems})
		}
	}

	if nf.ttlRaw != "" {
		sec, err := parseSecondsOrDuration(nf.ttlRaw)
		if err != nil {
			return req, 0, fmt.Errorf("无效的 --ttl %q: %w", nf.ttlRaw, err)
		}
		req.TTLSeconds = sec
	}

	var waitTimeoutSec int
	if nf.timeoutRaw != "" {
		sec, err := parseSecondsOrDuration(nf.timeoutRaw)
		if err != nil {
			return req, 0, fmt.Errorf("无效的 --timeout %q: %w", nf.timeoutRaw, err)
		}
		waitTimeoutSec = sec
	}

	req.OnlyFail = nf.onlyFail
	req.Silent = nf.silent
	req.Wait = nf.wait
	req.DismissOnAction = nf.wait && !nf.keepOpenOnClick
	return req, waitTimeoutSec, nil
}

// parseCLIActionSpec parses:
// - "approve!:确认发布" -> ID="approve", Tone="primary", Kind="callback"
// - "abort~:放弃发布"   -> ID="abort", Tone="danger", Kind="callback"
// - "logs:打开日志:open=/tmp/build.log"
// - "fix:一键排查:run_drop=log-triage"
// - "retry:重试构建:shell=make test"
func parseCLIActionSpec(raw string, idx int) (runner.BlockAction, string, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return runner.BlockAction{}, "", errors.New("空的 --action 定义")
	}
	parts := strings.SplitN(spec, ":", 3)
	rawID := strings.TrimSpace(parts[0])
	tone := ""
	switch {
	case strings.HasSuffix(rawID, "!"):
		tone = "primary"
		rawID = strings.TrimSuffix(rawID, "!")
	case strings.HasSuffix(rawID, "~"):
		tone = "danger"
		rawID = strings.TrimSuffix(rawID, "~")
	}
	if rawID == "" {
		rawID = fmt.Sprintf("act_%d", idx+1)
	}
	title := rawID
	if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
		title = strings.TrimSpace(parts[1])
	}
	if tone == "" && idx == 0 && len(parts) == 2 {
		tone = "primary"
	}

	act := runner.BlockAction{
		ID:    rawID,
		Title: title,
		Kind:  "callback",
		Tone:  tone,
	}
	if len(parts) < 3 || strings.TrimSpace(parts[2]) == "" {
		return act, "", nil
	}

	kindSpec := strings.TrimSpace(parts[2])
	kind, target, hasTarget := strings.Cut(kindSpec, "=")
	kind = strings.ToLower(strings.TrimSpace(kind))
	target = strings.TrimSpace(target)

	switch kind {
	case "callback":
		act.Kind = "callback"
	case "open":
		if !hasTarget || target == "" {
			return act, "", fmt.Errorf("--action %q 的 open 类型需要指定 =URL或路径", raw)
		}
		act.Kind = "open"
		act.Target = target
	case "copy":
		act.Kind = "copy"
		act.Target = target
	case "copy_checked", "copy_unchecked":
		act.Kind = kind
	case "run_drop":
		if !hasTarget || target == "" {
			return act, "", fmt.Errorf("--action %q 的 run_drop 类型需要指定 =节点ID", raw)
		}
		dropID, inputOverride, _ := strings.Cut(target, ":")
		act.Kind = "run_drop"
		act.Drop = strings.TrimSpace(dropID)
		act.Target = strings.TrimSpace(inputOverride)
	case "shell":
		if !hasTarget || target == "" {
			return act, "", fmt.Errorf("--action %q 的 shell 类型需要指定 =命令", raw)
		}
		act.Kind = "shell"
		return act, target, nil
	default:
		return act, "", fmt.Errorf("--action %q 不支持的动作类型 %q（可选: callback|open|copy|copy_checked|copy_unchecked|run_drop|shell）", raw, kind)
	}
	return act, "", nil
}

func parseSecondsOrDuration(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return 0, errors.New("不能为负数")
		}
		return n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, nil
	}
	sec := int(d.Round(time.Second) / time.Second)
	if sec < 1 {
		sec = 1
	}
	return sec, nil
}

func cmdNotify(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdinIsPipe bool,
	stdout, stderr io.Writer,
) int {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var nf notifyFlagSet
	bools := bindNotifyFlags(fs, &nf)
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	req, waitTimeoutSec, err := buildExternalNotifyReq(nf, fs.Args(), stdin, stdinIsPipe)
	if err != nil {
		fmt.Fprintf(stderr, "参数错误: %v\n", err)
		return 2
	}
	return dispatchNotifyOrTaskDone(ctx, cfg, "notify", req, waitTimeoutSec, stdout, stderr)
}

func dispatchNotifyOrTaskDone(
	ctx context.Context,
	cfg onedropui.Config,
	op string,
	req onedropui.ExternalNotifyReq,
	waitTimeoutSec int,
	stdout, stderr io.Writer,
) int {
	sendCtx := ctx
	if !req.Wait {
		var cancel context.CancelFunc
		sendCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	} else if waitTimeoutSec > 0 {
		var cancel context.CancelFunc
		sendCtx, cancel = context.WithTimeout(ctx, time.Duration(waitTimeoutSec+2)*time.Second)
		defer cancel()
	}

	resp, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
		Op:             op,
		Key:            req.Key,
		Title:          req.Title,
		WaitTimeoutSec: waitTimeoutSec,
		Notify:         req,
	}, true)
	if err != nil {
		fmt.Fprintf(stderr, "发送提醒失败: %v\n", err)
		return 1
	}
	if req.Wait {
		wr := resp.WaitResult
		if wr == nil {
			wr = &onedropui.StickyWaitResult{Dismissed: true}
		}
		enc, _ := json.Marshal(wr)
		fmt.Fprintln(stdout, string(enc))
		if wr.Dismissed || wr.Action == "" {
			return 130
		}
		return 0
	}
	if !req.Silent && !resp.Suppressed {
		if resp.Key != "" {
			fmt.Fprintf(stdout, "✓ 已推送便签 [%s] (id=%s)\n", resp.Key, resp.StickyID)
		} else {
			fmt.Fprintf(stdout, "✓ 已推送便签 (id=%s)\n", resp.StickyID)
		}
	}
	return 0
}

func cmdTask(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdinIsPipe bool,
	stdout, stderr io.Writer,
) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop task <start|step|done> --key <id> [flags]")
		return 2
	}
	sub := strings.TrimSpace(args[0])
	rest := args[1:]

	switch sub {
	case "start":
		fs := flag.NewFlagSet("task start", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var key, title, step, source string
		fs.StringVar(&key, "key", "", "任务唯一标识")
		fs.StringVar(&key, "k", "", "任务唯一标识（简写）")
		fs.StringVar(&title, "title", "", "胶囊显示标题")
		fs.StringVar(&title, "t", "", "胶囊显示标题（简写）")
		fs.StringVar(&step, "step", "", "初始阶段描述")
		fs.StringVar(&source, "source", "CLI", "来源标签")
		bools := map[string]bool{"h": true, "help": true}
		if err := fs.Parse(reorderFlagsFirst(rest, bools)); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if title == "" && len(fs.Args()) > 0 {
			title = strings.Join(fs.Args(), " ")
		}
		if key == "" && title == "" {
			fmt.Fprintln(stderr, "task start 需要指定 --key 或 --title")
			return 2
		}
		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		resp, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
			Op:     "task_start",
			Key:    key,
			Title:  title,
			Step:   step,
			Source: source,
		}, true)
		if err != nil {
			fmt.Fprintf(stderr, "启动桌面任务胶囊失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "%s\n", resp.Key)
		return 0

	case "step":
		fs := flag.NewFlagSet("task step", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var key, title, step string
		fs.StringVar(&key, "key", "", "任务唯一标识")
		fs.StringVar(&key, "k", "", "任务唯一标识（简写）")
		fs.StringVar(&title, "title", "", "可选更新标题")
		fs.StringVar(&step, "step", "", "当前步骤文本")
		bools := map[string]bool{"h": true, "help": true}
		if err := fs.Parse(reorderFlagsFirst(rest, bools)); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if step == "" && len(fs.Args()) > 0 {
			step = strings.Join(fs.Args(), " ")
		}
		if key == "" {
			fmt.Fprintln(stderr, "task step 需要指定 --key")
			return 2
		}
		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
			Op:    "task_step",
			Key:   key,
			Title: title,
			Step:  step,
		}, true); err != nil {
			fmt.Fprintf(stderr, "更新任务进度失败: %v\n", err)
			return 1
		}
		return 0

	case "done":
		fs := flag.NewFlagSet("task done", flag.ContinueOnError)
		fs.SetOutput(stderr)
		var nf notifyFlagSet
		bools := bindNotifyFlags(fs, &nf)
		if err := fs.Parse(reorderFlagsFirst(rest, bools)); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		req, waitTimeoutSec, err := buildExternalNotifyReq(nf, fs.Args(), stdin, stdinIsPipe)
		if err != nil {
			fmt.Fprintf(stderr, "参数错误: %v\n", err)
			return 2
		}
		return dispatchNotifyOrTaskDone(ctx, cfg, "task_done", req, waitTimeoutSec, stdout, stderr)

	default:
		fmt.Fprintf(stderr, "未知 task 子命令 %q（可选: start | step | done）\n", sub)
		return 2
	}
}

type rollingTailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (rb *rollingTailBuffer) Write(p []byte) (int, error) {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	if rb.max <= 0 {
		rb.max = 8192
	}
	rb.buf = append(rb.buf, p...)
	if len(rb.buf) > rb.max {
		rb.buf = append([]byte(nil), rb.buf[len(rb.buf)-rb.max:]...)
	}
	return len(p), nil
}

func (rb *rollingTailBuffer) String() string {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	return string(rb.buf)
}

func tailLines(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

func cmdWrap(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	var flagPart []string
	var cmdPart []string
	dashIdx := -1
	for i, a := range args {
		if a == "--" {
			dashIdx = i
			break
		}
	}
	if dashIdx >= 0 {
		flagPart = args[:dashIdx]
		cmdPart = args[dashIdx+1:]
	} else {
		flagPart = args
	}

	fs := flag.NewFlagSet("wrap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var key, title, source, ttlRaw, tier, onFailDrop string
	var onlyFail, silent bool
	fs.StringVar(&key, "key", "", "任务唯一键（默认取命令名）")
	fs.StringVar(&key, "k", "", "任务唯一键（简写）")
	fs.StringVar(&title, "title", "", "胶囊与便签标题（默认取命令文本）")
	fs.StringVar(&title, "t", "", "标题（简写）")
	fs.StringVar(&source, "source", "wrap", "来源标签")
	fs.StringVar(&ttlRaw, "ttl", "", "成功卡片自动消失时长（如 15s）")
	fs.StringVar(&tier, "tier", "", "便签展开档位: peek | standard | wide")
	fs.StringVar(&onFailDrop, "on-fail-drop", "", "失败卡片附带一键联动排查的 OneDrop 节点 ID")
	fs.BoolVar(&onlyFail, "only-fail", false, "成功静默，仅失败时弹出红色告警卡片")
	fs.BoolVar(&silent, "silent", false, "静默贴卡不弹 Toast")

	if err := fs.Parse(flagPart); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(cmdPart) == 0 {
		cmdPart = fs.Args()
	}
	if len(cmdPart) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop wrap [--key id] [--title 标题] [--only-fail] [--ttl 15s] -- <command> [args...]")
		return 2
	}

	ttlSec, err := parseSecondsOrDuration(ttlRaw)
	if err != nil {
		fmt.Fprintf(stderr, "无效的 --ttl %q: %v\n", ttlRaw, err)
		return 2
	}

	cmdDisplay := strings.Join(cmdPart, " ")
	if title == "" {
		title = compactRunes(cmdDisplay, 32)
	}
	if key == "" {
		base := filepath.Base(cmdPart[0])
		if base == "" || base == "." {
			base = "wrap"
		}
		key = "wrap-" + sanitizeKeySlug(base)
	}

	startTime := time.Now()
	startCtx, cancelStart := context.WithTimeout(ctx, 3*time.Second)
	_, _ = onedropui.EnsureDaemonAndSend(startCtx, cfg, onedropui.IPCRequest{
		Op:     "task_start",
		Key:    key,
		Title:  title,
		Step:   cmdDisplay,
		Source: source,
	}, true)
	cancelStart()

	tail := &rollingTailBuffer{max: 8192}
	child := exec.CommandContext(ctx, cmdPart[0], cmdPart[1:]...)
	child.Stdin = stdin
	child.Stdout = io.MultiWriter(stdout, tail)
	child.Stderr = io.MultiWriter(stderr, tail)

	runErr := child.Run()
	elapsed := time.Since(startTime)
	exitCode := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}

	status := "pass"
	headline := fmt.Sprintf("执行通过 · %s", cmdDisplay)
	if exitCode != 0 {
		status = "fail"
		headline = fmt.Sprintf("退出码 %d · %s", exitCode, cmdDisplay)
	}

	wd, _ := os.Getwd()
	var blocks []runner.CardBlock
	blocks = append(blocks, runner.CardBlock{
		Type: "kv",
		Items: []runner.KVItem{
			{Key: "命令", Value: cmdDisplay},
			{Key: "耗时", Value: formatCLIDuration(elapsed)},
			{Key: "退出码", Value: strconv.Itoa(exitCode)},
		},
	})
	tailSnippet := tailLines(tail.String(), 18)
	if exitCode != 0 && tailSnippet != "" {
		blocks = append(blocks, runner.CardBlock{
			Type:     "snippet",
			Title:    "末尾输出",
			Language: "text",
			Code:     tailSnippet,
			Copy:     true,
		})
	}
	if exitCode != 0 && strings.TrimSpace(onFailDrop) != "" {
		blocks = append(blocks, runner.CardBlock{
			Type: "actions",
			Actions: []runner.BlockAction{
				{
					ID:    "triage",
					Title: "转交 " + strings.TrimSpace(onFailDrop) + " 排查",
					Kind:  "run_drop",
					Drop:  strings.TrimSpace(onFailDrop),
					Tone:  "primary",
				},
			},
		})
	}

	doneCtx, cancelDone := context.WithTimeout(context.Background(), 4*time.Second)
	_, _ = onedropui.EnsureDaemonAndSend(doneCtx, cfg, onedropui.IPCRequest{
		Op:    "task_done",
		Key:   key,
		Title: title,
		Notify: onedropui.ExternalNotifyReq{
			Key:        key,
			Title:      title,
			Headline:   headline,
			Status:     status,
			Metric:     formatCLIDuration(elapsed),
			Tier:       tier,
			Source:     source,
			CWD:        wd,
			Content:    tailSnippet,
			Blocks:     blocks,
			TTLSeconds: ttlSec,
			OnlyFail:   onlyFail,
			Silent:     silent,
		},
	}, true)
	cancelDone()

	return exitCode
}

func cmdDismiss(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dismiss", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var key string
	var all bool
	fs.StringVar(&key, "key", "", "指定关闭的便签 key 或 ID")
	fs.StringVar(&key, "k", "", "指定关闭的便签 key（简写）")
	fs.BoolVar(&all, "all", false, "关闭全部桌面便签")
	bools := map[string]bool{"all": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if key == "" && len(fs.Args()) > 0 {
		key = strings.TrimSpace(fs.Args()[0])
	}
	if !all && key == "" {
		fmt.Fprintln(stderr, "用法: onedrop dismiss <key> 或 onedrop dismiss --all")
		return 2
	}
	sendCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	resp, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
		Op:  "dismiss",
		Key: key,
		All: all,
	}, false)
	if err != nil {
		fmt.Fprintf(stderr, "关闭便签失败: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "✓ 已关闭 %d 张便签\n", resp.DismissedCount)
	return 0
}

type nodeListJSONItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Engine      string `json:"engine"`
	Model       string `json:"model,omitempty"`
	Output      string `json:"output"`
	Trigger     string `json:"trigger"`
	Enabled     bool   `json:"enabled"`
	Path        string `json:"path"`
}

func cmdList(cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "输出 JSON 数组")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"json": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	drops, errs := drop.LoadAll(cfg.DropsDir)
	userCfg := onedropui.LoadUserConfig(cfg.ConfigPath)
	if asJSON {
		items := make([]nodeListJSONItem, 0, len(drops))
		for _, d := range drops {
			eng := d.Engine
			if eng == "" {
				eng = userCfg.DefaultAgent
			}
			items = append(items, nodeListJSONItem{
				ID:          d.ID,
				Title:       d.Title,
				Description: d.Description,
				Engine:      eng,
				Model:       d.Model,
				Output:      string(d.Output),
				Trigger:     d.MatchBadge(),
				Enabled:     d.IsEnabled(),
				Path:        d.FilePath,
			})
		}
		data, _ := json.MarshalIndent(items, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return 0
	}

	if len(drops) == 0 {
		fmt.Fprintf(stdout, "当前无节点 (%s)\n提示: 使用 `onedrop create <id> --title \"...\"` 创建节点\n", cfg.DropsDir)
		return 0
	}
	fmt.Fprintf(stdout, "%-24s  %-18s  %-14s  %-8s  %s\n", "ID", "引擎", "触发", "状态", "标题")
	fmt.Fprintln(stdout, strings.Repeat("─", 82))
	for _, d := range drops {
		state := "已启用"
		if !d.IsEnabled() {
			state = "已停用"
		}
		fmt.Fprintf(stdout, "%-24s  %-18s  %-14s  %-8s  %s\n",
			d.ID,
			compactRunes(d.EngineBadge(userCfg.DefaultAgent), 18),
			compactRunes(d.MatchBadge(), 12),
			state,
			d.Title,
		)
	}
	for _, le := range errs {
		fmt.Fprintf(stderr, "⚠ 加载错误: %v\n", le)
	}
	return 0
}

func cmdInspect(cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var asJSON bool
	fs.BoolVar(&asJSON, "json", false, "输出 JSON")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"json": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop inspect <node-id> [--json]")
		return 2
	}
	id := strings.TrimSpace(fs.Args()[0])
	drops, _ := drop.LoadAll(cfg.DropsDir)
	var target *drop.Drop
	for _, d := range drops {
		if d.ID == id {
			target = d
			break
		}
	}
	if target == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", id)
		return 1
	}
	if asJSON {
		raw, _ := os.ReadFile(target.FilePath)
		payload := map[string]any{
			"id":          target.ID,
			"title":       target.Title,
			"description": target.Description,
			"engine":      target.Engine,
			"model":       target.Model,
			"cwd":         target.CWD,
			"mode":        target.Mode,
			"output":      target.Output,
			"session":     target.Session,
			"live_blocks": target.LiveBlocks,
			"enabled":     target.IsEnabled(),
			"path":        target.FilePath,
			"raw_drop_md": string(raw),
		}
		enc, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintln(stdout, string(enc))
		return 0
	}
	raw, _ := os.ReadFile(target.FilePath)
	fmt.Fprintf(stdout, "# %s (%s)\nPath: %s\n\n%s\n", target.Title, target.ID, target.FilePath, strings.TrimSpace(string(raw)))
	return 0
}

func cmdCreate(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdinIsPipe bool,
	stdout, stderr io.Writer,
) int {
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var title, desc, engine, model, cwd, mode, output, session, card, tier, extCSV, regex, watchAt, watchEvery, process, runSH string
	var fromStdin, force bool
	var verifies repeatStrings

	fs.StringVar(&title, "title", "", "节点中文显示标题")
	fs.StringVar(&title, "t", "", "节点显示标题（简写）")
	fs.StringVar(&desc, "desc", "", "智能调度语义路由描述")
	fs.StringVar(&engine, "engine", "", "执行引擎: claude | codex | grok | agy | shell | workflow（默认留空继承全局）")
	fs.StringVar(&model, "model", "", "可选模型覆盖")
	fs.StringVar(&cwd, "cwd", "", "工作目录（跨机器建议用 \"{{vars.key}}\"）")
	fs.StringVar(&mode, "mode", "", "执行模式: quick | verified")
	fs.StringVar(&output, "output", "", "输出方式: card | sticky | copy | file")
	fs.StringVar(&session, "session", "", "会话策略: ephemeral | keep | continue")
	fs.StringVar(&card, "card", "", "卡片原型: auto | dashboard | reply | briefing | diff | alert | mini")
	fs.StringVar(&tier, "tier", "", "默认便签档位: peek | standard | wide | silent")
	fs.StringVar(&extCSV, "ext", "", "匹配文件后缀（逗号分隔，如 .log,.txt）")
	fs.StringVar(&regex, "regex", "", "匹配文本正则")
	fs.StringVar(&watchAt, "at", "", "定时哨兵日历时间（如 'workdays 09:30'）")
	fs.StringVar(&watchEvery, "every", "", "定时哨兵轮询间隔（如 '15m'）")
	fs.StringVar(&process, "process", "", "## Process 执行步骤正文")
	fs.StringVar(&runSH, "run-sh", "", "创建可执行 scripts/run.sh 的脚本内容（自动启用 0 Token shell 引擎）")
	fs.Var(&verifies, "verify", "## Verification 核验条目（可重复，自动加 [V1] 前缀并启用 verified 模式）")
	fs.BoolVar(&fromStdin, "stdin", false, "从 stdin 读取完整 DROP.md 原文并自动校验落盘")
	fs.BoolVar(&force, "force", false, "允许覆盖同名或相似节点")

	bools := map[string]bool{"stdin": true, "force": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	var id string
	if len(fs.Args()) > 0 {
		id = strings.TrimSpace(fs.Args()[0])
	}

	var created *drop.Drop
	var err error
	if fromStdin {
		if stdin == nil {
			fmt.Fprintln(stderr, "--stdin 需要从标准输入传入完整 DROP.md 内容")
			return 2
		}
		raw, rdErr := io.ReadAll(stdin)
		if rdErr != nil {
			fmt.Fprintf(stderr, "读取 stdin 失败: %v\n", rdErr)
			return 1
		}
		created, err = drop.CreateDropFromRaw(cfg.DropsDir, cfg.RegistryPath, id, raw, force)
	} else {
		if id == "" {
			fmt.Fprintln(stderr, "用法: onedrop create <kebab-id> --title \"节点名\" [--process \"...\"]（或加 --stdin 传入完整 DROP.md）")
			return 2
		}
		if process == "" && stdinIsPipe && stdin != nil {
			if data, rdErr := io.ReadAll(stdin); rdErr == nil && len(bytes.TrimSpace(data)) > 0 {
				trimmed := bytes.TrimSpace(data)
				if bytes.HasPrefix(trimmed, []byte("---\n")) {
					created, err = drop.CreateDropFromRaw(cfg.DropsDir, cfg.RegistryPath, id, data, force)
					goto doneCreate
				}
				process = string(trimmed)
			}
		}
		var exts []string
		if extCSV != "" {
			for _, p := range strings.Split(extCSV, ",") {
				if tp := strings.TrimSpace(p); tp != "" {
					exts = append(exts, tp)
				}
			}
		}
		created, err = drop.CreateDrop(cfg.DropsDir, cfg.RegistryPath, drop.CreateDropSpec{
			ID:           id,
			Title:        title,
			Description:  desc,
			Engine:       engine,
			Model:        model,
			CWD:          cwd,
			Mode:         drop.Mode(strings.ToLower(strings.TrimSpace(mode))),
			Output:       drop.OutputMode(strings.ToLower(strings.TrimSpace(output))),
			Session:      drop.SessionMode(strings.ToLower(strings.TrimSpace(session))),
			Card:         card,
			StickyTier:   tier,
			MatchExts:    exts,
			MatchRegex:   regex,
			WatchAt:      watchAt,
			WatchEvery:   watchEvery,
			Process:      process,
			Verification: verifies,
			RunScriptSH:  runSH,
			Overwrite:    force,
		})
	}

doneCreate:
	if err != nil {
		fmt.Fprintf(stderr, "创建节点失败: %v\n", err)
		return 1
	}
	notifyDaemonReloadBestEffort(ctx, cfg)
	fmt.Fprintf(stdout, "✓ 已创建并校验通过节点 [%s] %s\n  路径: %s\n", created.ID, created.Title, created.FilePath)
	return 0
}

func cmdForge(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("forge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var useClip bool
	fs.BoolVar(&useClip, "clip", false, "附带当前系统剪贴板文本作为样例上下文")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"clip": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	instruction := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if instruction == "" {
		fmt.Fprintln(stderr, "用法: onedrop forge \"用自然语言描述你想沉淀的节点\" [--clip]")
		return 2
	}
	clipText := ""
	if useClip {
		clipText = readSystemClipboardText()
	}
	orch := newConfiguredOrchestrator(cfg)
	fmt.Fprintf(stderr, "正在生成节点: %s ...\n", instruction)
	d, err := orch.ForgeDrop(ctx, cfg.DropsDir, instruction, clipText)
	if err != nil {
		fmt.Fprintf(stderr, "AI 生成节点失败: %v\n", err)
		var authErr *runner.AuthoringError
		if errors.As(err, &authErr) && authErr.LogPath != "" {
			fmt.Fprintf(stderr, "详细日志: %s\n", authErr.LogPath)
		}
		fmt.Fprintln(stderr, "提示: 运行 `onedrop doctor --ping` 可排查引擎与配置，或用 `onedrop create <id> --stdin` 直接建节点")
		return 1
	}
	drops, _ := drop.LoadAll(cfg.DropsDir)
	_ = drop.SyncRegistry(cfg.RegistryPath, cfg.DropsDir, drops)
	notifyDaemonReloadBestEffort(ctx, cfg)
	fmt.Fprintf(stdout, "✓ 已生成节点 [%s] %s (%s)\n", d.ID, d.Title, d.FilePath)
	return 0
}

func cmdEdit(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var engine, model, cwd, output, session, tier, refine string
	var setEngine, setModel, setCWD, setOutput, setSession, setTier bool
	var enableFlag, disableFlag bool

	fs.Func("engine", "修改执行引擎（传 default 恢复跟随全局）", func(v string) error { setEngine = true; engine = v; return nil })
	fs.Func("model", "修改执行模型（传空串清除覆盖）", func(v string) error { setModel = true; model = v; return nil })
	fs.Func("cwd", "修改启动目录", func(v string) error { setCWD = true; cwd = v; return nil })
	fs.Func("output", "修改输出方式: card | sticky | copy | file", func(v string) error { setOutput = true; output = v; return nil })
	fs.Func("session", "修改会话模式: ephemeral | keep | continue", func(v string) error { setSession = true; session = v; return nil })
	fs.Func("tier", "修改默认便签档位: peek | standard | wide | silent", func(v string) error { setTier = true; tier = v; return nil })
	fs.StringVar(&refine, "refine", "", "使用 AI 自然语言改写此节点（自动保留 .bak 备份）")
	fs.BoolVar(&enableFlag, "enable", false, "启用该节点")
	fs.BoolVar(&disableFlag, "disable", false, "停用该节点")

	bools := map[string]bool{"enable": true, "disable": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop edit <node-id> [--engine ...] [--model ...] [--output ...] [--tier ...] [--enable|--disable] [--refine \"...\"]")
		return 2
	}
	id := strings.TrimSpace(fs.Args()[0])
	d := findDropByID(cfg.DropsDir, id)
	if d == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", id)
		return 1
	}

	changed := false
	if setEngine || setModel || setCWD || setOutput || setSession || setTier {
		patch := drop.ConfigPatch{
			Engine:  d.Engine,
			Model:   d.Model,
			CWD:     d.CWD,
			Output:  d.Output,
			Session: d.Session,
		}
		if setEngine {
			e := strings.ToLower(strings.TrimSpace(engine))
			if e == "default" {
				e = ""
			}
			patch.Engine = e
		}
		if setModel {
			patch.Model = strings.TrimSpace(model)
		}
		if setCWD {
			patch.CWD = strings.TrimSpace(cwd)
		}
		if setOutput {
			patch.Output = drop.OutputMode(strings.ToLower(strings.TrimSpace(output)))
		}
		if setSession {
			patch.Session = drop.SessionMode(strings.ToLower(strings.TrimSpace(session)))
		}
		if setTier {
			patch.HasStickyConfig = true
			patch.StickyDefaultTier = strings.ToLower(strings.TrimSpace(tier))
			patch.StickyTiers = d.Sticky.Tiers
		}
		if err := drop.UpdateConfig(d, patch); err != nil {
			fmt.Fprintf(stderr, "更新节点配置失败: %v\n", err)
			return 1
		}
		changed = true
	}

	if enableFlag || disableFlag {
		if err := drop.SetEnabled(d, enableFlag && !disableFlag); err != nil {
			fmt.Fprintf(stderr, "切换启用状态失败: %v\n", err)
			return 1
		}
		changed = true
	}

	if strings.TrimSpace(refine) != "" {
		d = findDropByID(cfg.DropsDir, id)
		orch := newConfiguredOrchestrator(cfg)
		fmt.Fprintf(stderr, "正在改写节点 [%s]: %s ...\n", id, refine)
		if _, err := orch.RefineDrop(ctx, d, refine); err != nil {
			fmt.Fprintf(stderr, "AI 改写节点失败: %v\n", err)
			var authErr *runner.AuthoringError
			if errors.As(err, &authErr) && authErr.LogPath != "" {
				fmt.Fprintf(stderr, "详细日志: %s\n", authErr.LogPath)
			}
			return 1
		}
		changed = true
	}

	if !changed {
		fmt.Fprintln(stderr, "未指定任何修改项（可传 --engine / --model / --cwd / --output / --session / --tier / --enable / --disable / --refine）")
		return 2
	}

	if _, _, errs := drop.ValidateDropDir(d.Dir); len(errs) > 0 {
		fmt.Fprintf(stderr, "警告: 修改后校验发现问题:\n  - %s\n", strings.Join(errs, "\n  - "))
		return 1
	}
	drops, _ := drop.LoadAll(cfg.DropsDir)
	_ = drop.SyncRegistry(cfg.RegistryPath, cfg.DropsDir, drops)
	notifyDaemonReloadBestEffort(ctx, cfg)
	fmt.Fprintf(stdout, "✓ 已更新节点 [%s]\n", id)
	return 0
}

func cmdToggleEnable(ctx context.Context, cfg onedropui.Config, args []string, enabled bool, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "用法: onedrop %s <node-id>\n", map[bool]string{true: "enable", false: "disable"}[enabled])
		return 2
	}
	id := strings.TrimSpace(args[0])
	d := findDropByID(cfg.DropsDir, id)
	if d == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", id)
		return 1
	}
	if err := drop.SetEnabled(d, enabled); err != nil {
		fmt.Fprintf(stderr, "切换状态失败: %v\n", err)
		return 1
	}
	drops, _ := drop.LoadAll(cfg.DropsDir)
	_ = drop.SyncRegistry(cfg.RegistryPath, cfg.DropsDir, drops)
	notifyDaemonReloadBestEffort(ctx, cfg)
	if enabled {
		fmt.Fprintf(stdout, "✓ 已启用节点 [%s]\n", id)
	} else {
		fmt.Fprintf(stdout, "✓ 已停用节点 [%s]\n", id)
	}
	return 0
}

func cmdRemove(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop rm <node-id>")
		return 2
	}
	id := strings.TrimSpace(fs.Args()[0])
	d := findDropByID(cfg.DropsDir, id)
	if d == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", id)
		return 1
	}
	if err := drop.UninstallDrop(cfg.DropsDir, cfg.RegistryPath, d); err != nil {
		fmt.Fprintf(stderr, "卸载节点失败: %v\n", err)
		return 1
	}
	notifyDaemonReloadBestEffort(ctx, cfg)
	fmt.Fprintf(stdout, "✓ 已卸载节点 [%s]\n", id)
	return 0
}

func cmdValidate(cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dispatchOnly bool
	fs.BoolVar(&dispatchOnly, "dispatch", false, "仅校验 DISPATCH.md")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"dispatch": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	dispatchPath := drop.DispatchFilePath(cfg.DropsDir)
	if dispatchOnly {
		target := dispatchPath
		if len(fs.Args()) > 0 {
			target = fs.Args()[0]
		}
		errs := drop.ValidateDispatchFile(target, cfg.DropsDir)
		if len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "FAIL: %s\n", e)
			}
			return 1
		}
		fmt.Fprintf(stdout, "PASS: %s 校验通过\n", target)
		return 0
	}

	if len(fs.Args()) > 0 {
		arg := strings.TrimSpace(fs.Args()[0])
		dir := arg
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			dir = filepath.Join(cfg.DropsDir, arg)
		}
		d, warnings, errs := drop.ValidateDropDir(dir)
		for _, w := range warnings {
			fmt.Fprintf(stderr, "WARN: %s\n", w)
		}
		if len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintf(stderr, "FAIL: %s\n", e)
			}
			return 1
		}
		fmt.Fprintf(stdout, "PASS: [%s] %s 校验通过\n", filepath.Base(dir), d.Title)
		return 0
	}

	validCount, warnings, errs := drop.ValidateWorkspace(cfg.DropsDir, dispatchPath)
	for _, w := range warnings {
		fmt.Fprintf(stderr, "WARN: %s\n", w)
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintf(stderr, "FAIL: %s\n", e)
		}
		return 1
	}
	fmt.Fprintf(stdout, "PASS: 全部 %d 个节点与调度配置校验通过\n", validCount)
	return 0
}

func resolveCLIInputArgs(rawArgs []string, useClip bool) ([]string, string) {
	var files []string
	var texts []string
	for _, a := range rawArgs {
		trimmed := strings.TrimSpace(a)
		if trimmed == "" {
			continue
		}
		if fi, err := os.Stat(trimmed); err == nil && !fi.IsDir() {
			if abs, absErr := filepath.Abs(trimmed); absErr == nil {
				files = append(files, abs)
				continue
			}
			files = append(files, trimmed)
			continue
		}
		texts = append(texts, a)
	}
	text := strings.TrimSpace(strings.Join(texts, " "))
	if useClip && len(files) == 0 && text == "" {
		text = readSystemClipboardText()
	}
	return files, text
}

func cmdRunNode(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var useClip, headless, pinCard, asJSON bool
	fs.BoolVar(&useClip, "clip", false, "使用系统剪贴板作为输入")
	fs.BoolVar(&headless, "headless", false, "在终端无头同步执行并等待最终结果（不强制唤醒桌面窗口）")
	fs.BoolVar(&pinCard, "pin", false, "无头执行完成后将结果同步贴为桌面便签")
	fs.BoolVar(&asJSON, "json", false, "无头执行并输出结构化 JSON 结果")
	bools := map[string]bool{"clip": true, "headless": true, "pin": true, "json": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop run <node-id> [文件路径或文本...] [--clip] [--headless] [--pin] [--json]")
		return 2
	}
	dropID := strings.TrimSpace(fs.Args()[0])
	files, text := resolveCLIInputArgs(fs.Args()[1:], useClip)

	if asJSON {
		headless = true
	}

	if !headless {
		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
			Op:         "trigger_node",
			DropID:     dropID,
			Files:      files,
			Text:       text,
			Background: true,
		}, true)
		if err != nil {
			fmt.Fprintf(stderr, "触发桌面节点失败: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "✓ 已在桌面触发节点 [%s]\n", dropID)
		return 0
	}

	drops, _ := drop.LoadAll(cfg.DropsDir)
	d := findDropInSlice(drops, dropID)
	if d == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", dropID)
		return 1
	}
	in := drop.ClassifyInput(files, text, "cli")
	plan, err := drop.BuildPlan(drops, []string{d.ID}, in)
	if err != nil {
		fmt.Fprintf(stderr, "构建执行计划失败: %v\n", err)
		return 1
	}
	return executePlanHeadlessCLI(ctx, cfg, drops, plan, pinCard, asJSON, stdout, stderr)
}

func cmdLive(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("live", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var blockFilter, reason, textInput string
	var paramsRaw, fileInputs repeatStrings
	var asJSON bool
	fs.StringVar(&blockFilter, "block", "", "仅执行指定 ID 的 live_blocks 槽位（留空运行全部）")
	fs.StringVar(&reason, "reason", "manual", "触发原因: open | interval | manual")
	fs.StringVar(&textInput, "text", "", "可选输入文本 (注入 ONEDROP_INPUT_TEXT)")
	fs.Var(&paramsRaw, "param", "参数覆盖 k=v（可重复，注入 ONEDROP_PARAM_*）")
	fs.Var(&fileInputs, "file", "可选文件路径（可重复，注入 ONEDROP_INPUT_FILE）")
	fs.BoolVar(&asJSON, "json", false, "以结构化 JSON 输出执行结果")
	bools := map[string]bool{"json": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "用法: onedrop live <node-id> [--block <id>] [--param k=v]... [--reason open|interval|manual] [--text \"...\"] [--file path]... [--json]")
		return 2
	}
	dropID := strings.TrimSpace(fs.Args()[0])
	reason = strings.ToLower(strings.TrimSpace(reason))
	switch reason {
	case "open", "interval", "manual":
	default:
		fmt.Fprintf(stderr, "无效 --reason %q（可选: open|interval|manual）\n", reason)
		return 2
	}

	drops, _ := drop.LoadAll(cfg.DropsDir)
	d := findDropInSlice(drops, dropID)
	if d == nil {
		fmt.Fprintf(stderr, "未找到节点 %q\n", dropID)
		return 1
	}
	if !d.HasLiveBlocks() {
		fmt.Fprintf(stderr, "节点 %q 未声明 live_blocks\n", d.ID)
		return 1
	}

	params := make(map[string]string, len(d.Params))
	for _, ps := range d.Params {
		if def := strings.TrimSpace(ps.Default); def != "" {
			params[ps.Key] = def
		} else if len(ps.Options) > 0 {
			params[ps.Key] = strings.TrimSpace(ps.Options[0])
		}
	}
	for _, rawKV := range paramsRaw {
		k, v, ok := strings.Cut(rawKV, "=")
		if !ok || strings.TrimSpace(k) == "" {
			fmt.Fprintf(stderr, "无效 --param %q（应为 key=value）\n", rawKV)
			return 2
		}
		params[strings.TrimSpace(k)] = v
	}

	specs := d.LiveBlocks
	if strings.TrimSpace(blockFilter) != "" {
		sp := d.LiveBlockByID(blockFilter)
		if sp == nil {
			fmt.Fprintf(stderr, "节点 %q 中未找到 live_blocks id=%q\n", d.ID, blockFilter)
			return 1
		}
		specs = []drop.LiveBlockSpec{*sp}
	}

	uc := onedropui.LoadUserConfig(cfg.ConfigPath)
	exitCode := 0
	results := make([]runner.LiveBlockResult, 0, len(specs))
	for _, spec := range specs {
		res, err := runner.RunLiveBlock(ctx, runner.LiveBlockRequest{
			Drop:       d,
			Spec:       spec,
			Reason:     reason,
			Params:     params,
			InputText:  textInput,
			InputFiles: fileInputs,
			Vars:       uc.Vars,
		})
		if err != nil {
			exitCode = 1
			if asJSON {
				results = append(results, runner.LiveBlockResult{
					BlockID: spec.ID,
					Status:  "fail",
					Metric:  err.Error(),
				})
				continue
			}
			fmt.Fprintf(stderr, "FAIL [%s.%s] (%s): %v\n", d.ID, spec.ID, res.Duration.Round(time.Millisecond), err)
			continue
		}
		results = append(results, res)
		if !asJSON {
			if res.Noop {
				fmt.Fprintf(stdout, "NOOP [%s.%s] (%s)\n", d.ID, spec.ID, res.Duration.Round(time.Millisecond))
				continue
			}
			bTypes := make([]string, 0, len(res.Blocks))
			for _, b := range res.Blocks {
				bTypes = append(bTypes, b.Type)
			}
			fmt.Fprintf(stdout, "PASS [%s.%s] blocks=%v metric=%q (%s)\n", d.ID, spec.ID, bTypes, res.Metric, res.Duration.Round(time.Millisecond))
			if res.Headline != "" {
				fmt.Fprintf(stdout, "  headline: %s\n", res.Headline)
			}
		}
	}
	if asJSON {
		enc, _ := json.MarshalIndent(map[string]any{
			"drop_id": d.ID,
			"reason":  reason,
			"results": results,
		}, "", "  ")
		fmt.Fprintln(stdout, string(enc))
	}
	return exitCode
}

func cmdDispatch(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dispatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var useClip, headless, pinCard, asJSON bool
	fs.BoolVar(&useClip, "clip", false, "使用系统剪贴板作为输入")
	fs.BoolVar(&headless, "headless", false, "在终端无头同步完成路由分析与执行")
	fs.BoolVar(&pinCard, "pin", false, "无头执行完成后将结果同步贴为桌面便签")
	fs.BoolVar(&asJSON, "json", false, "无头执行并输出 JSON 结果")
	bools := map[string]bool{"clip": true, "headless": true, "pin": true, "json": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	files, text := resolveCLIInputArgs(fs.Args(), useClip || len(fs.Args()) == 0)
	if asJSON {
		headless = true
	}

	if !headless {
		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
			Op:         "dispatch",
			Files:      files,
			Text:       text,
			Background: true,
		}, true); err != nil {
			fmt.Fprintf(stderr, "触发桌面智能调度失败: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "✓ 已提交至桌面智能调度")
		return 0
	}

	drops, _ := drop.LoadAll(cfg.DropsDir)
	spec := drop.LoadDispatchFile(drop.DispatchFilePath(cfg.DropsDir))
	in := drop.ClassifyInput(files, text, "cli")

	var plan *drop.Plan
	if flow := spec.MatchFlow(drops, in); flow != nil {
		p, err := drop.BuildStagedPlan(drops, flow.Stages, flow.Hints, in)
		if err == nil {
			plan = p
		}
	}
	if plan == nil {
		matched := drop.RouteWithDispatch(drops, in, spec)
		if len(matched) == 1 {
			p, err := drop.BuildPlan(drops, []string{matched[0].Drop.ID}, in)
			if err == nil {
				plan = p
			}
		}
	}
	if plan == nil {
		orch := newConfiguredOrchestrator(cfg)
		orch.SetCatalog(drops, spec)
		dec, err := orch.DecideNodes(ctx, cfg.DropsDir, drops, in)
		if err != nil {
			fmt.Fprintf(stderr, "智能调度决策失败: %v\n", err)
			return 1
		}
		if dec == nil || dec.Action != "run" || len(dec.EffectiveStages()) == 0 {
			reason := "未匹配到合适节点"
			if dec != nil && dec.Reason != "" {
				reason = dec.Reason
			}
			fmt.Fprintf(stderr, "未执行任何节点: %s\n", reason)
			return 1
		}
		p, err := drop.BuildStagedPlan(drops, dec.EffectiveStages(), dec.Hints, in)
		if err != nil {
			fmt.Fprintf(stderr, "构建多阶段计划失败: %v\n", err)
			return 1
		}
		plan = p
	}
	return executePlanHeadlessCLI(ctx, cfg, drops, plan, pinCard, asJSON, stdout, stderr)
}

func executePlanHeadlessCLI(
	ctx context.Context,
	cfg onedropui.Config,
	drops []*drop.Drop,
	plan *drop.Plan,
	pinCard, asJSON bool,
	stdout, stderr io.Writer,
) int {
	orch := newConfiguredOrchestrator(cfg)
	spec := drop.LoadDispatchFile(drop.DispatchFilePath(cfg.DropsDir))
	orch.SetCatalog(drops, spec)

	var mu sync.Mutex
	finalUpdates := make(map[string]runner.NodeUpdate)
	var order []string

	orch.RunPlanSync(ctx, plan, func(u runner.NodeUpdate) {
		mu.Lock()
		defer mu.Unlock()
		if !asJSON && u.Step != nil && strings.TrimSpace(u.Step.Text) != "" {
			fmt.Fprintf(stderr, "  [%s] %s\n", u.DropID, u.Step.Text)
		}
		if u.Status == runner.StatusPass || u.Status == runner.StatusWarn || u.Status == runner.StatusFail || u.Status == runner.StatusCanceled {
			if _, exists := finalUpdates[u.DropID]; !exists {
				order = append(order, u.DropID)
			}
			finalUpdates[u.DropID] = u
		}
	})

	exitCode := 0
	var jsonResults []map[string]any
	for _, id := range order {
		u := finalUpdates[id]
		if u.Status == runner.StatusFail || u.Status == runner.StatusCanceled {
			exitCode = 1
		}
		d := findDropInSlice(drops, id)
		title := id
		if d != nil && d.Title != "" {
			title = d.Title
		}
		if pinCard && u.Result != nil {
			pinCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, _ = onedropui.EnsureDaemonAndSend(pinCtx, cfg, onedropui.IPCRequest{
				Op: "notify",
				Notify: onedropui.ExternalNotifyReq{
					Key:         id,
					Title:       title,
					Headline:    u.Result.Headline,
					Status:      u.Result.Status,
					Metric:      u.Result.Metric,
					Source:      u.AgentUsed,
					Summary:     u.Result.Summary,
					Content:     u.Result.Content,
					Checks:      u.Result.Checks,
					Blocks:      u.Result.Blocks,
					Links:       u.Result.Links,
					Suggestions: u.Result.Suggestions,
					OutputFiles: u.Result.OutputFiles,
					LogPath:     u.LogPath,
				},
			}, true)
			cancel()
		}
		if asJSON {
			jsonResults = append(jsonResults, map[string]any{
				"drop_id":  id,
				"title":    title,
				"status":   u.Status,
				"elapsed":  u.Elapsed.String(),
				"log_path": u.LogPath,
				"error":    u.Error,
				"result":   u.Result,
			})
			continue
		}
		badge := strings.ToUpper(string(u.Status))
		headline := u.Error
		if u.Result != nil && u.Result.Headline != "" {
			headline = u.Result.Headline
		}
		fmt.Fprintf(stdout, "[%s] %s (%s) — %s\n", badge, title, formatCLIDuration(u.Elapsed), headline)
		if u.Result != nil {
			for _, s := range u.Result.Summary {
				fmt.Fprintf(stdout, "  • %s\n", s)
			}
			if strings.TrimSpace(u.Result.Content) != "" && len(u.Result.Summary) == 0 {
				fmt.Fprintln(stdout, strings.TrimSpace(u.Result.Content))
			}
		}
	}
	if asJSON {
		if len(jsonResults) == 1 {
			enc, _ := json.MarshalIndent(jsonResults[0], "", "  ")
			fmt.Fprintln(stdout, string(enc))
		} else {
			enc, _ := json.MarshalIndent(jsonResults, "", "  ")
			fmt.Fprintln(stdout, string(enc))
		}
	}
	return exitCode
}

func cmdPing(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ping", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var agent, model string
	fs.StringVar(&agent, "agent", "", "引擎 ID: claude | codex | grok | agy | shell")
	fs.StringVar(&model, "model", "", "可选模型名")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	userCfg := onedropui.LoadUserConfig(cfg.ConfigPath)
	opts := userCfg.RunOptions()
	if agent == "" {
		agent = opts.DefaultAgent
	}
	if model == "" {
		if ed, ok := opts.Engines[agent]; ok && ed.Model != "" {
			model = ed.Model
		} else if agent == opts.DefaultAgent {
			model = opts.Model
		}
	}
	if strings.EqualFold(agent, "shell") {
		fmt.Fprintln(stdout, "PASS: shell (0 Token 本地脚本直接就绪)")
		return 0
	}
	orch := runner.NewOrchestrator(cfg.LogsDir, cfg.RuntimeDir)
	orch.SetOptions(opts)
	res := orch.PingModel(ctx, agent, model)
	if !res.OK {
		fmt.Fprintf(stderr, "FAIL: %s %s (%s) — %s\n", res.Agent, res.Model, formatCLIDuration(res.Elapsed), res.ErrText)
		return 1
	}
	fmt.Fprintf(stdout, "PASS: %s %s (%s) → %s\n", res.Agent, res.Model, formatCLIDuration(res.Elapsed), res.Reply)
	return 0
}

func cmdLogs(cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var limit int
	var asJSON bool
	fs.IntVar(&limit, "n", 10, "显示最近条数")
	fs.BoolVar(&asJSON, "json", false, "输出 JSON")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{"json": true, "h": true, "help": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	filterID := ""
	if len(fs.Args()) > 0 {
		filterID = strings.TrimSpace(fs.Args()[0])
	}
	records := runner.ListRunHistory(cfg.LogsDir, max(limit*3, 30))
	var filtered []runner.RunHistoryRecord
	for _, r := range records {
		if filterID != "" && r.DropID != filterID {
			continue
		}
		filtered = append(filtered, r)
		if len(filtered) >= limit {
			break
		}
	}
	if asJSON {
		enc, _ := json.MarshalIndent(filtered, "", "  ")
		fmt.Fprintln(stdout, string(enc))
		return 0
	}
	if len(filtered) == 0 {
		fmt.Fprintln(stdout, "暂无运行记录")
		return 0
	}
	for _, r := range filtered {
		fmt.Fprintf(stdout, "%s  %-6s  %-22s  %s\n",
			r.Time.Format("01-02 15:04:05"),
			strings.ToUpper(r.Status),
			compactRunes(r.DropID, 22),
			compactRunes(r.Headline, 54),
		)
	}
	return 0
}

func cmdOpenBoard(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	dropID := ""
	if len(args) > 0 {
		dropID = strings.TrimSpace(args[0])
	}
	sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := onedropui.EnsureDaemonAndSend(sendCtx, cfg, onedropui.IPCRequest{
		Op:     "open_board",
		DropID: dropID,
	}, true); err != nil {
		fmt.Fprintf(stderr, "打开桌面面板失败: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "✓ 已呼出 OneDrop 面板")
	return 0
}

func cmdStatus(ctx context.Context, cfg onedropui.Config, stdout io.Writer) int {
	pingCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	resp, err := onedropui.SendIPCRequest(pingCtx, cfg.RuntimeDir, onedropui.IPCRequest{Op: "ping"})
	cancel()

	if err == nil && resp.OK {
		fmt.Fprintf(stdout, "桌面守护进程: 运行中 (PID %d · %d 节点 · %d 运行中 · %d 桌面便签)\n",
			resp.PID, resp.DropsCount, resp.RunningCount, resp.StickiesCount)
	} else {
		drops, _ := drop.LoadAll(cfg.DropsDir)
		stickies := onedropui.LoadStickies(cfg.StickiesPath)
		fmt.Fprintf(stdout, "桌面守护进程: 未启动（执行 notify/task/wrap/open 时将自动静默拉起 · 本地 %d 节点 · %d 持久化便签）\n",
			len(drops), len(stickies))
	}
	cliSt := onedropui.DetectCLIInstallStatus()
	if cliSt.Installed {
		pathNote := "已在 PATH 中"
		if !cliSt.InPATH {
			pathNote = "未在当前 PATH 中，建议将 " + filepath.Dir(cliSt.LinkPath) + " 加入 PATH"
		}
		fmt.Fprintf(stdout, "命令行工具:   %s (%s)\n", cliSt.LinkPath, pathNote)
	} else {
		fmt.Fprintln(stdout, "命令行工具:   未安装到 PATH（可运行 `onedrop install-cli` 或在 设置 → 目录与任务 一键安装）")
	}
	fmt.Fprintf(stdout, "本地通信端点: %s\n", onedropui.SocketPath(cfg.RuntimeDir))
	return 0
}

func cmdDoctor(ctx context.Context, cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var runPing, asJSON, asPrompt bool
	fs.BoolVar(&runPing, "ping", false, "同时实测已安装的外部 Agent CLI 连通性")
	fs.BoolVar(&asJSON, "json", false, "以结构化 JSON 输出完整诊断报告")
	fs.BoolVar(&asPrompt, "prompt", false, "输出可直接贴给个人 AI Agent 排查的完整诊断提示词")
	bools := map[string]bool{"ping": true, "json": true, "prompt": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	rep := onedropui.BuildDiagnosticReport(ctx, cfg, onedropui.DiagnosticOptions{
		RunPing: runPing,
	})
	switch {
	case asJSON:
		enc, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(stdout, string(enc))
	case asPrompt:
		fmt.Fprint(stdout, onedropui.FormatAgentPrompt(rep, ""))
	default:
		fmt.Fprint(stdout, onedropui.FormatDiagnosticText(rep))
	}
	if !rep.Healthy {
		return 1
	}
	return 0
}

func cmdSkill(cfg onedropui.Config, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "install":
			if cfg.InstallSkillFunc == nil {
				fmt.Fprintln(stderr, "当前未配置 Skill 安装器")
				return 1
			}
			dir, err := cfg.InstallSkillFunc()
			if err != nil {
				fmt.Fprintf(stderr, "安装配套 Skill 失败: %v\n", err)
				return 1
			}
			fmt.Fprintf(stdout, "✓ 已安装 onedrop-learn 和 onedrop-workflow，编排规范位于 %s\n", dir)
			return 0
		case "path":
			home, _ := os.UserHomeDir()
			fmt.Fprintln(stdout, filepath.Join(home, ".agents", "skills", "onedrop-workflow", "SKILL.md"))
			return 0
		}
	}
	// Default: print embedded SKILL.md on demand so any AI Agent can read it with zero permanent Skill install!
	_, _ = stdout.Write(companionSkillMD)
	if len(companionSkillMD) > 0 && companionSkillMD[len(companionSkillMD)-1] != '\n' {
		fmt.Fprintln(stdout)
	}
	return 0
}

func cmdSchema(args []string, stdout io.Writer) int {
	for _, a := range args {
		if a == "--full" {
			_, _ = stdout.Write(cardSpecMD)
			if len(cardSpecMD) > 0 && cardSpecMD[len(cardSpecMD)-1] != '\n' {
				fmt.Fprintln(stdout)
			}
			return 0
		}
	}
	fmt.Fprint(stdout, `# OneDrop 快速结构契约 (加 --full 查看完整 12-Block CARD_SPEC.md)

## 1. 外部提醒 JSON (`+"`onedrop notify --json @card.json`"+` 或管道 `+"`cat card.json | onedrop notify`"+`)
{
  "key": "deploy-api",
  "title": "API 发布巡检",
  "status": "pass",
  "metric": "1.8s",
  "headline": "灰度集群 12 实例全部健康",
  "tier": "peek",
  "ttl_sec": 20,
  "blocks": [
    {"type": "metrics", "metrics": [{"label": "实例", "value": "12/12", "tone": "pass"}, {"label": "P99", "value": "42ms"}]},
    {"type": "kv", "items": [{"key": "集群", "value": "hn1-prod"}, {"key": "版本", "value": "v2.4.1"}]},
    {"type": "checklist", "checklist": [{"id": "1", "text": "核对监控无抖动", "checked": true}]},
    {"type": "links", "links": [{"label": "发布单", "value": "https://example.com/deploy/42", "kind": "url"}]},
    {"type": "actions", "actions": [{"id": "ok", "title": "确认放量", "kind": "callback", "tone": "primary"}]}
  ],
  "content": "可选 Markdown 详情页内容"
}

支持的 14 类原生卡片组件 (blocks[].type):
  metrics | bars | table | kv | snippet | links | callout | timeline | checklist | diff | image | actions | quote | markdown

可选动态局部刷新槽位 (DROP.md frontmatter -> live_blocks):
  live_blocks:
    - id: slot-id
      blocks: [quote, kv]        # 局部替换的组件白名单
      source: ./scripts/live.sh  # 仅允许节点目录内确定性脚本（严禁调用大模型）
      trigger: [open, interval, manual]
      interval: 15s              # >= 5s；仅卡片可见时运行，隐藏即停
      timeout_sec: 5             # 1..30；失败保旧(SWR)，{"noop":true} 跳过重绘
      update_header: true        # 可选同步更新顶部 metric / headline / 更新时间

## 2. 最小节点 DROP.md (`+"`onedrop create <id> --stdin`"+`)
---
name: <kebab-case-id>
title: <简短中文名>
description: <何时调度此节点的精准语义说明>
---

## Process

1. 执行步骤...
`)
	return 0
}

func printCLIExamples(w io.Writer) {
	fmt.Fprint(w, `# OneDrop CLI 常用接入与编排示例

# 1. 一行推送桌面提醒（pass 默认迷你态防打扰，同 --key 原地更新不堆叠）
onedrop notify --key build-web --title "前端构建" --headline "产物打包完成 (4.2MB)" --metric "3.1s" --ttl 15s

# 2. 零代码改造包裹任意长耗时命令（运行期桌面球变 38px 计时胶囊，仅失败时弹红卡并附带末尾报错）
onedrop wrap --key ci-test --title "全量单测" --only-fail -- go test -race ./...

# 3. 分阶段驱动桌面实时胶囊 + 结束落地多组件结果卡
onedrop task start --key release --title "生产发版" --step "正在编译镜像"
onedrop task step  --key release "正在滚动灰度 3/12"
onedrop task done  --key release --status pass --headline "12 实例全部就绪" --kv "版本=v2.4.0" --kv "耗时=48s"

# 4. 阻塞式人机协同审批 (--wait 等待用户在桌面便签勾选清单并点按钮，JSON 回传给脚本/Agent)
CHOICE=$(onedrop notify --wait --key approve-prod --title "生产放量确认" \
  --status warn --headline "灰度 5 分钟零报错，是否全量？" \
  --check "[x] 错误率 < 0.01%" --check "已完成回滚预案核对" \
  --action "approve!:确认全量" --action "abort~:中止放量")
echo "用户决策: $CHOICE"

# 5. Claude Code / Cursor Stop Hook 一行接入
onedrop notify --key agent-turn --title "Agent 已完成当前任务" --headline "请回到编辑器审阅改动" --ttl 20s

# 6. 无需安装全局 Skill，让任意 AI Agent 按需读取规范并直接通过 CLI 创建与校验节点
onedrop skill
onedrop create pr-risk-check --title "PR 风险速查" --desc "粘贴 git diff 或 PR 链接时排查潜在回归风险" \
  --output sticky --process "1. 提取核心变更文件与破坏性风险；2. 给出核验清单。"
onedrop validate pr-risk-check

# 7. 无痕测试带有 live_blocks 动态块的节点（0 磁盘日志写入）
onedrop live a-stock-quote --reason open --param stock=上证指数 --json

# 8. 一键全面自检并导出可直接发给个人 AI Agent 排查的诊断包
onedrop doctor --ping
onedrop doctor --prompt | pbcopy

# 9. 卸载 OneDrop（交互询问保留 ~/.onedrop 指令数据或全部清空）
onedrop uninstall --dry-run --all --yes
onedrop uninstall
`)
}

func cmdInstallCLI(cfg onedropui.Config, stdout, stderr io.Writer) int {
	var linkPath string
	var inPATH bool
	var err error
	if cfg.InstallCLIFunc != nil {
		linkPath, inPATH, err = cfg.InstallCLIFunc()
	} else {
		linkPath, inPATH, err = onedropui.InstallCLISymlink("")
	}
	if err != nil {
		fmt.Fprintf(stderr, "安装 onedrop 到 PATH 失败: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "✓ 已安装 CLI 软链: %s\n", linkPath)
	if !inPATH {
		fmt.Fprintf(stdout, "提示: %s 当前不在 PATH 中，可在 ~/.zshrc 添加:\n  export PATH=\"%s:$PATH\"\n",
			filepath.Dir(linkPath), filepath.Dir(linkPath))
	}
	return 0
}

var defaultUninstallOptsForTest func(onedropui.Config) onedropui.UninstallOptions

func cmdUninstallApp(
	ctx context.Context,
	cfg onedropui.Config,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var allFlag, keepData, yesFlag, dryRun bool
	fs.BoolVar(&allFlag, "all", false, "彻底全部移除（应用 + CLI + 配套 Skill + ~/.onedrop/ 全部指令与日志）")
	fs.BoolVar(&keepData, "keep-data", false, "仅卸载应用与 CLI 软链（保留 ~/.onedrop/ 下指令、配置与日志）")
	fs.BoolVar(&yesFlag, "yes", false, "跳过交互确认（需搭配 --all 或 --keep-data）")
	fs.BoolVar(&yesFlag, "y", false, "跳过交互确认（简写）")
	fs.BoolVar(&dryRun, "dry-run", false, "仅预览将移除和保留的项，不执行删除")
	bools := map[string]bool{"all": true, "keep-data": true, "yes": true, "y": true, "dry-run": true, "h": true, "help": true}
	if err := fs.Parse(reorderFlagsFirst(args, bools)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if allFlag && keepData {
		fmt.Fprintln(stderr, "参数冲突: --all 与 --keep-data 不能同时使用")
		return 2
	}

	var opts onedropui.UninstallOptions
	if defaultUninstallOptsForTest != nil {
		opts = defaultUninstallOptsForTest(cfg)
	}
	opts.DryRun = dryRun

	plan := onedropui.DiscoverUninstallPlan(ctx, cfg, opts)
	fmt.Fprint(stdout, onedropui.FormatUninstallPlanSummary(plan))
	fmt.Fprintln(stdout)

	reader := bufio.NewReader(stdin)
	readLine := func() string {
		line, _ := reader.ReadString('\n')
		return strings.TrimSpace(line)
	}

	removeAll := allFlag
	if !allFlag && !keepData {
		fmt.Fprint(stdout, `请选择卸载范围:
  [1] 仅卸载应用与 CLI（保留 ~/.onedrop/ 中的指令节点、配置与日志）
  [2] 彻底全部移除（删除应用、CLI、配套 Skill 及 ~/.onedrop/ 下所有指令与数据）
  [0] 取消
请输入选项 [0/1/2] (默认 0): `)
		choice := strings.ToLower(readLine())
		switch choice {
		case "1", "keep":
			removeAll = false
		case "2", "all":
			removeAll = true
		default:
			fmt.Fprintln(stdout, "已取消卸载。")
			return 0
		}
	} else if allFlag && !yesFlag && !dryRun {
		fmt.Fprint(stdout, "确认彻底清除应用、CLI、配套 Skill 与 ~/.onedrop/ 全部指令与日志（不可恢复）？[y/N]: ")
		ans := strings.ToLower(readLine())
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(stdout, "已取消卸载。")
			return 0
		}
	}

	opts.RemoveAllData = removeAll
	rep := onedropui.ExecuteUninstall(ctx, plan, opts)

	if rep.DryRun {
		fmt.Fprintln(stdout, "[dry-run] 预览结果（未修改任何文件）:")
	} else {
		fmt.Fprintln(stdout, "✓ OneDrop 卸载完成:")
	}
	for _, r := range rep.Removed {
		fmt.Fprintf(stdout, "  - 已移除: %s\n", r)
	}
	for _, k := range rep.Kept {
		fmt.Fprintf(stdout, "  - 已保留: %s\n", k)
	}
	if len(rep.Errors) > 0 {
		for _, e := range rep.Errors {
			fmt.Fprintf(stderr, "FAIL: %s\n", e)
		}
		return 1
	}
	if !rep.DryRun && len(plan.CLILinks) > 0 {
		fmt.Fprintln(stdout, "提示: 若此前在 ~/.zshrc 添加过 ~/.local/bin 的 PATH 导出行，可按需手动清理。")
	}
	return 0
}

func notifyDaemonReloadBestEffort(ctx context.Context, cfg onedropui.Config) {
	pingCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	_, _ = onedropui.SendIPCRequest(pingCtx, cfg.RuntimeDir, onedropui.IPCRequest{Op: "reload"})
}

func newConfiguredOrchestrator(cfg onedropui.Config) *runner.Orchestrator {
	userCfg := onedropui.LoadUserConfig(cfg.ConfigPath)
	orch := runner.NewOrchestrator(cfg.LogsDir, cfg.RuntimeDir)
	orch.SetOptions(userCfg.RunOptions())
	return orch
}

func findDropByID(dropsDir, id string) *drop.Drop {
	drops, _ := drop.LoadAll(dropsDir)
	return findDropInSlice(drops, id)
}

func findDropInSlice(drops []*drop.Drop, id string) *drop.Drop {
	for _, d := range drops {
		if d != nil && d.ID == id {
			return d
		}
	}
	return nil
}

func readSystemClipboardText() string {
	out, err := exec.Command("pbpaste").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func sanitizeKeySlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "task"
	}
	return res
}

func compactRunes(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes || maxRunes <= 1 {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}

func formatCLIDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int((d%time.Minute)/time.Second))
}
