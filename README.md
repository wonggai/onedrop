# OneDrop

**中文** · [English](README.en.md) · [在线预览](https://wonggai.github.io/onedrop/)

**macOS 桌面边缘的原生 AI 动作层与玻璃便签伴侣 — 一切节点与调度向 AI 开放。**

*A native pure-Go + Metal (`< 20 MB`, zero WebView, zero database) macOS edge drop-zone, optical logic board, and desktop glass sticky-note companion where every workflow node and dispatch rule is plain files authored and orchestrated by your own AI agents.*

---

## 核心特性

- **常驻边缘、零打扰待命**：平时以一枚 `66×66` 原生圆章贴靠屏幕边缘（`CGO_ENABLED=0` 单二进制 `< 20 MB`，空闲 `~0%` CPU）；鼠标移入翻出剪贴板投喂与单侧快捷星弧，拖入文件/链接即伸长为 `38px` 执行胶囊，双击或按 `⌥D` 呼出主面板。
- **100% 明文文件向 AI 开放**：无封闭数据库，节点、注册表与智能调度全部是 `~/.onedrop/` 下的明文文件。安装配套 [`onedrop-workflow`](skills/onedrop-workflow/SKILL.md) Skill 后，直接在 Claude Code、Codex、Grok 或 Antigravity 里用一句话就能把刚跑通的操作沉淀为永久桌面节点，保存即热加载。
- **复用本机全系 Agent CLI + 0-Token 本地脚本**：每个节点可独立指定 `engine`（`shell` / `claude` / `codex` / `grok` / `agy` / `workflow`）与 `model`，自动继承终端已有的 MCP 与 Skills；默认无痕执行（日志仅保留在本地 `~/.onedrop/logs/`）。
- **`< 1ms` 快路由 + `DISPATCH.md` 动态编排 + `Tab` 接力建议**：
  - 确定性 `match:` 规则在 `< 1ms` 内直达节点，支持多分支并行与 `after:` / `DISPATCH.md` 多阶段串行；
  - 节点运行时自动感知 `~/.onedrop/registry.yaml`，跑完后由你的 Agent 自主决定是否在卡片底部给出下一步关联节点建议，按 `Tab + ↵`（或 `⌘+↵` 并发）即可带入上下文继续排查。
- **结构化桌面玻璃便签与两段式 `$0` 哨兵**：结果直接以结构化积木（指标、表格、勾选清单、Diff、代码片段）钉在桌面；定时与目录监听哨兵先跑本地 `probe_script`（$0），仅在状态变化或异常时才唤醒 AI。

---

## 快速编译与启动

环境要求：macOS（Apple Silicon / Intel）、Go 1.27.4+，本机已安装任一常用 Agent CLI（`claude`、`codex`、`grok` 或 `agy`）。

```bash
# 直接运行（首次启动会自动在 ~/.onedrop/drops/ 生成示例节点）
CGO_ENABLED=0 go run .

# 打包原生 macOS OneDrop.app（输出至 dist/）
CGO_ENABLED=0 go tool mygo build .

# 运行格式化、静态检查、竞态单测与 < 20MB 体积门禁
./scripts/gate.sh
```

---

## 用 AI 或 `onedrop` CLI 管理节点与外部提醒

### 1. 一键安装 `onedrop` CLI

打开 **设置 → 目录与任务 → 命令行工具 → 安装到 PATH**（或直接执行 `/Applications/OneDrop.app/Contents/MacOS/OneDrop install-cli`）。

### 2. 外部项目 / 脚本 / Hook 快速接入桌面提醒

无需编写节点，任何项目或构建脚本都可直接调用 OneDrop 的桌面 `38px` 实时运行胶囊与 12 类玻璃便签（桌面端未运行时会自动静默拉起）：

```bash
# 推送或原地更新同 key 便签（pass 默认迷你态，warn/fail 默认标准展开态）
onedrop notify --key deploy-web --title "前端构建" --headline "打包完成" --metric "2.4s" --ttl 15s

# 零侵入包裹任意命令：运行期桌面圆球变为 38px 计时胶囊，仅失败时弹出红卡并附带末尾报错
onedrop wrap --key test --title "全量单测" --only-fail -- ./scripts/gate.sh

# 阻塞式桌面审批 (--wait)：等待用户在桌面便签勾选并点击按钮，向 stdout 输出 JSON 决策
onedrop notify --wait --key release-gate --title "放量确认" --status warn \
  --headline "灰度无报错，是否继续全量？" \
  --check "[x] P99 延迟正常" --action "approve!:确认全量" --action "abort~:取消"
```

### 3. 免装 Skill 按需创建节点 vs 全局配套 Skill

- **免装 Skill（零常驻上下文负担）**：在任意 AI Agent 会话中直接让它运行 `onedrop skill`（按需打印内嵌规范）与 `onedrop create <id> ...` / `onedrop validate`，无需预先安装任何全局 Skill 即可创建、修改和校验节点。
- **可选安装全局配套 Skill（适合高频一句话沉淀）**：运行 `onedrop skill install`（或在 **设置 → 目录与任务 → 配套 Skill** 点击安装），之后在任意 AI 会话里直接说「把刚才这套排查沉淀成 OneDrop 节点」即可自动触发。

> 遇到 Antigravity (`agy`) 无头权限、配额、模型连通或 macOS 安装隔离属性等问题，请查阅 [FAQ.md](FAQ.md)。

### 4. 从刚才的操作学习

运行 `onedrop skill install` 会同时安装 [onedrop-learn](skills/onedrop-learn/SKILL.md)。在支持按名称调用 Skill 的客户端中输入 `/onedrop-learn`，或说「让 OneDrop 学会刚才的排查」。当前 Agent 在会话内提炼流程，用 `onedrop learn --draft` 预览完整 DROP.md，无需把会话再交给另一个模型。

也可以在终端交给已配置的决策引擎提炼。仅提供已脱敏的内容，命令不会主动扫描外部会话。

```bash
onedrop learn "排查超时时先核对调用链，再按耗时排序"
onedrop learn --stdin < summary.txt
onedrop learn --drop log-analysis "补充对首次异常时间的核对"
onedrop learn --apply <提案ID>
```

不带参数运行 `onedrop learn` 可查看会话提炼指引。新节点只读，不添加固定触发器。更新仅修改正文，显示差异并保留 YAML 配置。草稿暂存于 `~/.onedrop/learn/`，确认后才发布并热加载，更新前的版本保存在同目录的 `<提案ID>.bak`。原文或草稿变化时需重新预览。

---

## `~/.onedrop/` 目录契约

```text
~/.onedrop/
├── config.yaml            # 全局默认引擎/模型与跨机变量 vars（在 DROP.md 中用 "{{vars.xxx}}" 引用）
├── registry.yaml          # 自动热同步的节点注册表（供 AI 查重与下一步建议自动感知）
├── DISPATCH.md            # 可选：外置智能调度总纲（manual_only / confirm_only / flows / 自然语言规则）
├── drops/
│   └── <node-id>/
│       ├── DROP.md        # 节点配置（YAML 头）+ 意图说明（## Process）
│       ├── scripts/       # 可选：0-Token 脚本（run.sh / probe.sh / verify.sh）或 Python 多 Agent 编排（workflow.py）
│       └── references/    # 可选：按需读取的参考文档（不常驻消耗 Token）
└── logs/                  # 仅保存在本地的运行记录
```

---

## 代码结构

```text
.
├── main.go                        # 应用入口与配套 Skill 安装器
├── internal/
│   ├── drop/                      # DROP.md / DISPATCH.md 解析、<1ms 路由、DAG 拓扑与注册表同步
│   ├── runner/                    # 多引擎 CLI 无头适配器、workflow Python SDK 与结果校验
│   ├── sentinel/                  # 定时 cron/at 与文件变更两段式哨兵
│   └── ui/                        # MyGo 原生 Metal 液态玻璃边缘微条、主面板与桌面便签
├── skills/onedrop-workflow/       # 面向外部 AI Agent 的节点开发 Skill 与 validate_drop.py 校验器
└── scripts/gate.sh                # 工程质量与体积门禁
```

## 许可证

本项目采用 **[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)**（`SPDX-License-Identifier: LicenseRef-MITNC-1.0`）发布。

> 这是一份**源码可用协议（Source-Available，非 OSI 认证的开源协议）**：向除排除方（Anthropic, PBC 及其关联方、爬虫与训练管线）以外的所有人与组织授予类似 MIT 的自由使用、修改与分发权限；独立第三方用户仍可在自有场景下搭配自选工具使用本项目（详见协议第 2(c) 条）。
