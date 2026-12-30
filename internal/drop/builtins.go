package drop

import (
	"fmt"
	"os"
	"path/filepath"
)

type builtinDropSpec struct {
	ID         string
	DropMD     string
	Scripts    map[string]string
	References map[string]string
}

var builtinDrops = []builtinDropSpec{
	{
		ID: "log-extract",
		DropMD: `---
name: log-extract
title: 日志异常抽取
description: 0 Token 秒级提取 .log/.out 中的 ERROR/FATAL/panic 关键片段，供下游根因排查
mode: quick
output: card
engine: shell
run_script: ./scripts/extract.sh
match:
  kinds: [file]
  extensions: [.log, .out]
  priority: 95
---

## Process
使用本地 shell 快速过滤日志异常行并输出结构化 JSON 摘要。
`,
		Scripts: map[string]string{
			"extract.sh": `#!/bin/sh
set -e
INPUT="${ONEDROP_INPUT_FILE:-}"
if [ -z "$INPUT" ] || [ ! -f "$INPUT" ]; then
  echo '{"headline":"未收到有效日志文件","metric":"0 行","summary":["请拖入 .log 或 .out 文件"],"content":""}'
  exit 1
fi
TOTAL=$(wc -l < "$INPUT" | tr -d ' ')
ERR_OUT="$ONEDROP_OUT_DIR/extracted-errors.log"
grep -nEi 'error|fatal|panic|exception|timeout|50[0-9]' "$INPUT" | tail -n 80 > "$ERR_OUT" || true
ERR_CNT=$(wc -l < "$ERR_OUT" | tr -d ' ')
TOP_LINE=$(head -n 1 "$ERR_OUT" | tr '"' "'" | cut -c1-90)
if [ -z "$TOP_LINE" ]; then
  TOP_LINE="未发现显式 ERROR/FATAL/panic 关键字"
fi
cat <<EOF
{"headline":"抽取完成 · 共 ${TOTAL} 行，命中 ${ERR_CNT} 条异常","metric":"${ERR_CNT} 异常","summary":["文件: $(basename "$INPUT") (${TOTAL} 行)","异常命中: ${ERR_CNT} 行","首条线索: ${TOP_LINE}"],"content":"已将最多 80 条异常上下文写入 ${ERR_OUT}","output_files":["${ERR_OUT}"]}
EOF
`,
		},
	},
	{
		ID: "log-triage",
		DropMD: `---
name: log-triage
title: 日志根因排查
description: 串行承接日志异常抽取结果，定位根因与修复步骤并自动钉成桌面便签
mode: quick
output: sticky
after:
  - log-extract
permission: readonly
timeout_sec: 120
---

## Process
1. 阅读上游抽取的异常日志摘要 ` + "`{{prev_output}}`" + ` 与文件 ` + "`{{prev_file}}`" + `（原始文件：` + "`{{input_file}}`" + `）。
2. 用中文给出最可能的根因、影响面，以及最多 3 条立即可执行的排查/修复步骤。
3. 严禁修改任何代码文件，只返回结构化 JSON（headline、metric、summary、content）。
`,
	},
	{
		ID: "log-stats",
		DropMD: `---
name: log-stats
title: 错误频次统计
description: 与日志抽取并行运行的 0 Token 脚本，统计各级别日志分布与异常占比
mode: quick
output: copy
engine: shell
run_script: ./scripts/stats.sh
match:
  kinds: [file]
  extensions: [.log, .out]
  priority: 85
---

## Process
本地统计 ERROR / WARN / FATAL 出现频次。
`,
		Scripts: map[string]string{
			"stats.sh": `#!/bin/sh
set -e
INPUT="${ONEDROP_INPUT_FILE:-}"
if [ -z "$INPUT" ] || [ ! -f "$INPUT" ]; then
  echo '{"headline":"缺少输入文件","metric":"0","summary":["请拖入日志文件"],"content":""}'
  exit 1
fi
E_CNT=$(grep -ciE 'error|fatal|panic' "$INPUT" || true)
W_CNT=$(grep -ciE 'warn' "$INPUT" || true)
T_CNT=$(wc -l < "$INPUT" | tr -d ' ')
cat <<EOF
{"headline":"日志分级统计完成","metric":"E:${E_CNT} W:${W_CNT}","summary":["总行数: ${T_CNT}","ERROR/FATAL: ${E_CNT}","WARN: ${W_CNT}"],"content":"File: $(basename "$INPUT")\nTotal: ${T_CNT}\nERROR/FATAL: ${E_CNT}\nWARN: ${W_CNT}"}
EOF
`,
		},
	},
	{
		ID: "session-debug-extract",
		DropMD: `---
name: session-debug-extract
title: 调试包异常抽取
description: 0 Token 解析导出的 session-debug-*.json，提取会话 ID、错误码与异常消息喂给下游定位
mode: quick
output: card
engine: shell
run_script: ./scripts/parse_debug.sh
match:
  kinds: [file]
  extensions: [.json]
  filename_glob: "*session-debug*|*debug-trace*"
  priority: 98
---

## Process
使用本地 python3 提取调试包 JSON 里的错误节点、HTTP 状态码与时间线。
`,
		Scripts: map[string]string{
			"parse_debug.sh": `#!/bin/sh
set -e
INPUT="${ONEDROP_INPUT_FILE:-}"
OUT_FILE="$ONEDROP_OUT_DIR/debug-digest.txt"
python3 - "$INPUT" "$OUT_FILE" <<'PY'
import json, sys, os

src, dst = sys.argv[1], sys.argv[2]
with open(src, 'r', errors='ignore') as f:
    data = json.load(f)

conv_id = data.get("conversationId") or data.get("conversation_id") or data.get("id") or os.path.basename(src)
errs = []
def walk(obj, path=""):
    if isinstance(obj, dict):
        for k, v in obj.items():
            kl = k.lower()
            if kl in ("error", "err", "errno", "errmsg", "statuscode", "status", "failure", "stack") and v not in (None, "", 0, 200, "ok", "success", False):
                errs.append(f"{path}.{k}={str(v)[:140]}")
            walk(v, f"{path}.{k}" if path else k)
    elif isinstance(obj, list):
        for idx, item in enumerate(obj[:200]):
            walk(item, f"{path}[{idx}]")
walk(data)
with open(dst, 'w') as out:
    out.write(f"Conversation: {conv_id}\nError Signals ({len(errs)}):\n")
    for e in errs[:60]:
        out.write(f"- {e}\n")
summary = [f"会话: {str(conv_id)[:36]}", f"异常信号: {len(errs)} 处"]
if errs:
    summary.append(errs[0][:72])
print(json.dumps({
    "headline": f"调试包解析完成 · 发现 {len(errs)} 处异常信号",
    "metric": f"{len(errs)} 信号",
    "summary": summary,
    "content": f"已提取摘要到 {dst}",
    "output_files": [dst],
}, ensure_ascii=False))
PY
`,
		},
	},
	{
		ID: "session-debug-triage",
		DropMD: `---
name: session-debug-triage
title: 调试包故障定因
description: 串行承接调试包抽取摘要，给出根因与可直接回复用户的 3 句话结论并自动钉成便签
mode: quick
output: sticky
after:
  - session-debug-extract
permission: readonly
timeout_sec: 120
---

## Process
1. 阅读上游提取的调试包异常摘要 ` + "`{{prev_output}}`" + ` 与文件 ` + "`{{prev_file}}`" + `。
2. 定位最可能的故障点（客户端续接、网关 503、鉴权失败或上游超时），给出 3 条精炼结论和一段可直接发给反馈者的简短答复。
3. 严禁改动任何本地代码或数据。
`,
	},
	{
		ID: "workspace-review",
		DropMD: `---
name: workspace-review
title: 工作区代码 Review
description: 只读审查所选本地仓库未提交改动与潜在 Bug，零污染主会话
task: true
mode: verified
output: sticky
cwd: ~/workspace/{{repo}}
permission: readonly
verify_script: ./scripts/verify_ro.sh
timeout_sec: 180
params:
  - key: repo
    label: 仓库
    default: web-console
    options:
      - web-console
      - api-gateway
      - agent-sdk
      - docs-site
---

## Process
1. 仅使用只读命令（` + "`git status --short`" + `、` + "`git diff --stat`" + `、` + "`git diff`" + `）检查当前仓库未提交的代码改动。
2. 聚焦真实 Bug、边界遗漏、类型/空指针风险和过度设计，严禁提出空泛风格废话。
3. 严禁修改、暂存或恢复任何文件。

## Verification
- [V1] 已核查当前仓库 git status 与 diff 摘要并列出具体文件/问题（或确认工作区干净）
- [V2] 全程严格只读，未改动任何工作区文件
`,
		Scripts: map[string]string{
			"verify_ro.sh": `#!/bin/sh
set -e
git rev-parse --is-inside-work-tree >/dev/null
echo "branch=$(git rev-parse --abbrev-ref HEAD) dirty=$(git status --porcelain | wc -l | tr -d ' ')"
`,
		},
	},
	{
		ID: "git-qa-conflict",
		DropMD: `---
name: git-qa-conflict
title: 分支冲突无痕预检
description: 只读虚拟合并预检当前分支与目标分支是否冲突，绝不改动本地文件
task: true
mode: verified
output: card
cwd: ~/workspace/{{repo}}
permission: readonly
verify_script: ./scripts/verify_ro.sh
timeout_sec: 120
params:
  - key: repo
    label: 仓库
    default: api-gateway
    options:
      - api-gateway
      - web-console
      - agent-sdk
      - mobile-ui
  - key: target
    label: 目标分支
    default: staging
    options:
      - staging
      - main
      - master
---

## Process
1. 仅使用只读命令检查当前分支与 ` + "`origin/{{target}}`" + `（或本地 ` + "`{{target}}`" + `）的 ` + "`git merge-tree --write-tree HEAD {{target}}`" + ` 虚拟合并结果。
2. 若无冲突则汇报 ` + "`0 冲突`" + `；若有冲突则精准列出冲突文件路径与冲突点。
3. 严禁执行 ` + "`git checkout`" + `、` + "`git merge`" + ` 或修改任何本地文件。

## Verification
- [V1] 已通过只读 git 命令完成当前分支与目标分支的合并冲突评估
- [V2] 本地工作区未提交文件保持原样未被改动
`,
		Scripts: map[string]string{
			"verify_ro.sh": `#!/bin/sh
set -e
git rev-parse --is-inside-work-tree >/dev/null
echo "head=$(git rev-parse --abbrev-ref HEAD)"
`,
		},
	},
	{
		ID: "plan-doc-review",
		DropMD: `---
name: plan-doc-review
title: 方案防过度设计审查
description: 拖入 .md/.pdf 方案文档或粘贴在线文档/PR 链接，挑出过度设计、遗漏边界与精简建议
mode: quick
output: sticky
match:
  kinds: [file, url]
  extensions: [.md, .pdf]
  url_regex: "notion\\.so|docs\\.google\\.com|github\\.com/.+/(issues|pull|discussions)"
  priority: 88
permission: readonly
timeout_sec: 150
---

## Process
1. 阅读输入方案文件 ` + "`{{input_file}}`" + ` 或链接 ` + "`{{input_text}}`" + `。
2. 从「是否过度设计」「最简替代方案」「关键风险与边界」3 个角度给出锐利、不客套的中文评审要点。
3. 结论精炼到 3 条以内，直接适合钉成便签对照修改。
`,
	},
	{
		ID: "ui-unslop-critic",
		DropMD: `---
name: ui-unslop-critic
title: 截图去 AI 味 / 提表
description: 拖入图片或框选截屏：UI 界面直接做去 AI 味与删字挑刺；文档/表格图直接提取干净 Markdown
mode: quick
output: sticky
match:
  kinds: [image]
  priority: 90
permission: readonly
timeout_sec: 120
---

## Process
1. 分析图片 ` + "`{{input_file}}`" + `：
   - 若是产品/网页 UI 截图：给出 Top 3 去 AI 味与冗余文案删字建议；
   - 若是表格/报错/文档截图：精准提取文字或还原为对齐的 Markdown 表格。
2. 将干净可直接使用的全文放进 content，3 条核心结论放进 summary。
`,
	},
	{
		ID: "text-polish",
		DropMD: `---
name: text-polish
title: 剪贴板润色 / 价值提炼
description: 秒级润色剪贴板文字、地道中英互译，或把碎技术细节提炼成管理视角价值要点并自动复制
mode: quick
output: copy
match:
  kinds: [text, clipboard]
  priority: 75
permission: readonly
timeout_sec: 60
---

## Process
1. 阅读剪贴板文本 ` + "`{{input_text}}`" + `（或文件 ` + "`{{input_file}}`" + `）。
2. 若为英文则翻译为地道中文；若为中文技术碎念/自评/汇报，去冗余并提炼成重点突出、有业务价值的精炼表达。
3. 将可直接发送的最终文本放入 content 字段，summary 给出 2 条核心精简点。
`,
	},
	{
		ID: "mac-hog-check",
		DropMD: `---
name: mac-hog-check
title: 本机卡顿 / 端口速查
description: 0 Token 秒级制定任务：查看 Top 5 吃内存/CPU 进程与常见本地开发端口占用
task: true
mode: quick
output: card
engine: shell
run_script: ./scripts/hog.sh
---

## Process
0 Token 本地检查高内存进程与常用开发端口占用情况。
`,
		Scripts: map[string]string{
			"hog.sh": `#!/bin/sh
set -e
TOP_MEM=$(ps -axo pid,rss,comm -r | awk 'NR>1 && NR<=4 {printf "%s(%.0fMB) ", $3, $2/1024}')
PORTS=$(lsof -nP -iTCP -sTCP:LISTEN 2>/dev/null | awk 'NR>1 {print $9 "->" $1}' | grep -E ':(3000|4173|5173|8000|8080|8088|9000)->' | head -n 5 | tr '\n' ' ' || true)
if [ -z "$PORTS" ]; then
  PORTS="常用开发端口空闲"
fi
LOAD=$(uptime | awk -F'load averages?: ' '{print $2}' | awk '{print $1}' | tr -d ',')
cat <<EOF
{"headline":"本机资源与端口快照完成","metric":"负载 ${LOAD}","summary":["高内存: ${TOP_MEM}","端口占用: ${PORTS}","1m 系统负载: ${LOAD}"],"content":"Top Mem: ${TOP_MEM}\nDev Ports: ${PORTS}\nLoad: ${LOAD}"}
EOF
`,
		},
	},
	{
		ID: "multi-log-workflow",
		DropMD: `---
name: multi-log-workflow
title: 多日志混编排查
description: Skill 风格 Python 多 Agent 编排示例：0-Token 预筛异常日志 → 并行细查 → 汇总钉便签
task: true
mode: quick
output: sticky
engine: workflow
run_script: ./scripts/workflow.py
keep_session: false
max_sub_agents: 8
agents:
  scanner:
    engine: grok
    model: grok-4.5
    keep_session: false
  synthesizer:
    engine: grok
    model: grok-4.5
    keep_session: false
match:
  kinds: [file]
  extensions: [.log, .out]
  min_files: 2
  priority: 80
---

## Process
1. 0-Token Python 预筛所有拖入的日志，无异常直接 0 Token 收工。
2. 对含异常的日志使用 ` + "`parallel`" + ` 并发调用 ` + "`scanner`" + ` 角色提取根因线索。
3. 由 ` + "`synthesizer`" + ` 角色汇总为 3 条可执行修复建议并钉成桌面玻璃便签。
`,
		Scripts: map[string]string{
			"workflow.py": `phase("0-Token 预筛")
files = INPUT.files or ([INPUT.file] if INPUT.file else [])
bad_logs = []
for f in files:
    if not f or not os.path.isfile(f):
        continue
    text = open(f, "r", errors="ignore").read()
    hit_lines = [ln for ln in text.splitlines() if any(k in ln.upper() for k in ("ERROR", "FATAL", "PANIC", "503", "TIMEOUT"))]
    if hit_lines:
        bad_logs.append((os.path.basename(f), "\n".join(hit_lines[-40:])))

if not bad_logs:
    finish(
        headline="全部日志健康 · 0 异常（已 0 Token 短路跳过）",
        metric="0 异常",
        summary=[f"共扫描 {len(files)} 份文件，未发现 ERROR/FATAL/503/TIMEOUT"],
        content="All scanned logs are clean.",
    )

log(f"命中 {len(bad_logs)}/{len(files)} 份异常日志，启动并行细查")
phase("并行细查")
findings = await parallel(
    bad_logs,
    lambda item: agent(
        f"分析日志 {item[0]} 的异常片段，用 2 句中文概括根因与关键错误码：\n{item[1]}",
        role="scanner",
        schema={"type": "string"},
    ),
)

phase("汇总定因")
joined = "\n\n".join(f"[{name}]\n{res}" for (name, _), res in zip(bad_logs, findings))
final = await agent(
    f"你是线上故障指挥官。请汇总以下多份日志的并行排查结论，给出共同根因与最多 3 条立即行动建议：\n{joined}",
    role="synthesizer",
    schema=RESULT_SCHEMA,
)
finish(**final)
`,
		},
		References: map[string]string{
			"triage-guide.md": "# OneDrop 日志排查参考清单\n- 优先区分基础设施故障（Redis/DB/KMS/网络 503）与应用代码异常（空指针/断言失败）。\n- 输出结论务必精简到 3 条以内，便于钉在桌面逐项核对。\n",
		},
	},
	{
		ID: "ci-sentinel",
		DropMD: `---
name: ci-sentinel
title: 本机哨兵巡检示例
description: 两段式 0 Token 定时哨兵：先跑探针脚本，仅状态变化时才亮灯通知
enabled: false
mode: quick
output: card
engine: shell
run_script: ./scripts/probe.sh
watch:
  every: 5m
  probe_script: ./scripts/probe.sh
  notify_on: change
---

## Process
定期检查本机磁盘与系统负载，状态变化时发出轻量提醒。
`,
		Scripts: map[string]string{
			"probe.sh": `#!/bin/sh
set -e
LOAD=$(uptime | awk -F'load averages?: ' '{print $2}' | awk '{print $1}' | tr -d ',')
DISK=$(df -h / | awk 'NR==2{print $5}')
cat <<EOF
{"headline":"本机环境正常 · 磁盘已用 ${DISK}","metric":"盘 ${DISK}","summary":["根分区已用: ${DISK}","1m 负载: ${LOAD}"],"content":"disk=${DISK} load=${LOAD}"}
EOF
`,
		},
	},
}

// SeedBuiltins installs the default starter chips when dropsDir has no existing DROP.md directories.
// Returns the number of newly created drops.
func SeedBuiltins(dropsDir string) (int, error) {
	if dropsDir == "" {
		return 0, fmt.Errorf("dropsDir is empty")
	}
	if err := os.MkdirAll(dropsDir, 0o755); err != nil {
		return 0, fmt.Errorf("create drops dir: %w", err)
	}
	existing, errs := LoadAll(dropsDir)
	if len(existing) > 0 || len(errs) > 0 {
		return 0, nil
	}

	created := 0
	for _, spec := range builtinDrops {
		dir := filepath.Join(dropsDir, spec.ID)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return created, err
		}
		if err := os.WriteFile(filepath.Join(dir, "DROP.md"), []byte(spec.DropMD), 0o644); err != nil {
			return created, err
		}
		for name, body := range spec.Scripts {
			scriptPath := filepath.Join(dir, "scripts", name)
			if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
				return created, err
			}
			if err := os.WriteFile(scriptPath, []byte(body), 0o755); err != nil {
				return created, err
			}
		}
		for name, body := range spec.References {
			refPath := filepath.Join(dir, "references", name)
			if err := os.MkdirAll(filepath.Dir(refPath), 0o755); err != nil {
				return created, err
			}
			if err := os.WriteFile(refPath, []byte(body), 0o644); err != nil {
				return created, err
			}
		}
		created++
	}
	return created, nil
}
