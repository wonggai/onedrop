# Contributing to OneDrop

感谢你关注并参与 OneDrop 开发！提交代码或 Pull Request 前，请先了解以下工程约束与开发流程。

## 架构边界与工程不变式

- **核心形态**：纯 Go + Metal（`MyGo` 原生液态玻璃）macOS 桌面边缘 AI 动作层与便签伴侣，无 WebView、无数据库。
- **硬指标**：`CGO_ENABLED=0` 单二进制体积 **`< 20 MB`**，空闲 **`~0%` CPU**。
- **包结构**：保持 4 个高内聚内部包职责清晰：
  - `internal/drop`：`DROP.md` / `DISPATCH.md` 解析、`< 1ms` 路由、DAG 拓扑与 `registry.yaml` 同步
  - `internal/runner`：多引擎 CLI 无头适配器、Python `workflow` SDK 与结果校验
  - `internal/sentinel`：定时（`cron`/`at`/`every`）与目录监听两段式哨兵
  - `internal/ui`：原生液态玻璃边缘圆章、快捷星弧、主面板与桌面玻璃便签

## 平台通用性原则

- **严禁场景特化补丁**：所有平台机制必须跨引擎（`claude`、`codex`、`grok`、`agy`、`shell`、`workflow`）、跨模型、跨 MCP 与跨机器通用，不在平台代码中写单业务正则或特定 MCP 代理 hack。
- **与终端行为一致的无头执行**：外部 CLI 默认继承用户本机 MCP 与 Skills（`mcp: inherit`）；无头 `-p` 调用不得阻塞在审批弹窗上。`permission: readonly` 通过收窄文件写入工具保障安全，而非拦截只读 MCP / Skill。
- **单一 Schema 真源与容错解析**：
  - `QuickSchemaJSON` 与 `VerifiedSchemaJSON` 必须覆盖 `CardBlock`、`NextSuggestion` 及嵌套字段（由 `internal/runner` 反射契约测试锁定）。
  - `EvaluateResult` 解耦信封字段与 `blocks` / `suggestions`（`[]json.RawMessage`），逐条容错解析，禁止将原始 `{...}` JSON 直接作为桌面卡片标题或摘要。
- **节点与调度规范**：
  - `DROP.md` 保持最小可移植 Frontmatter，仅写非默认字段；机器相关参数（工作区路径、默认模型等）放入 `~/.onedrop/config.yaml` 的 `vars:` / `engines:`，禁止硬编码 `/Users/...` 个人路径。
  - `## Process` 写目标、约束与输出预期，不过度绑定单一底层传输工具名。
  - `engine: shell` 脚本优先使用 `onedrop_sdk` 构造结构化卡片。
  - 新增或修改节点与 `DISPATCH.md` 时，须通过校验器检查：

    ```bash
    python3 skills/onedrop-workflow/scripts/validate_drop.py <drop-dir>
    ```

## 提交前必过门禁

所有 PR 在本地必须同时通过以下检查：

```bash
go tool mygo vet .
./scripts/gate.sh
```

`./scripts/gate.sh` 会依次校验：`gofmt`、禁止 `TODO`/`FIXME`/`HACK` 残留、`CGO_ENABLED=0 go vet`、`go test -count=1 -race ./...`，以及 `CGO_ENABLED=0 go build` 体积 `< 20 MB`。

## 许可证说明

本项目采用 **[MIT + NO CLAUDE License (MITNC-1.0)](LICENSE)**（`LicenseRef-MITNC-1.0`，源码可用协议）。提交贡献即表示你同意你的贡献按相同协议随本项目发布。
