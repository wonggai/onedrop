# OneDrop 常见问题排查（FAQ）

本文档记录 OneDrop 日常使用、各 AI 引擎接入及分发安装中的常见问题与解决办法，持续更新。

## 目录

- [一、Antigravity (`agy`) 引擎相关问题](#一antigravity-agy-引擎相关问题)
  - [Q1: 为什么已安装 Antigravity IDE，OneDrop 里仍提示未检测到 `agy`？](#q1-为什么已安装-antigravity-ideonedrop-里仍提示未检测到-agy)
  - [Q2: 为什么不建议把 `agy` 设为全局默认引擎或智能调度引擎？](#q2-为什么不建议把-agy-设为全局默认引擎或智能调度引擎)
  - [Q3: 运行 `agy` 节点报错 `agy 无头模式权限被拒 (...)` 或 `jetski: no output produced` 怎么办？](#q3-运行-agy-节点报错-agy-无头模式权限被拒--或-jetski-no-output-produced-怎么办)
  - [Q4: 配置了 `agy` 模型名后「测试连通」失败怎么办？](#q4-配置了-agy-模型名后测试连通失败怎么办)
  - [Q5: 用 `agy` 跑节点会把我的 Antigravity 会话列表塞满垃圾记录吗？](#q5-用-agy-跑节点会把我的-antigravity-会话列表塞满垃圾记录吗)
- [二、安装与 `onedrop` CLI 常见问题](#二安装与-onedrop-cli-常见问题)
  - [Q6: 他人收到安装包打开时提示「已损坏，无法打开」怎么办？](#q6-他人收到安装包打开时提示已损坏无法打开怎么办)
  - [Q7: 终端执行 `onedrop` 提示 `command not found` 怎么办？](#q7-终端执行-onedrop-提示-command-not-found-怎么办)

---

## 一、Antigravity (`agy`) 引擎相关问题

### Q1: 为什么已安装 Antigravity IDE，OneDrop 里仍提示未检测到 `agy`？

**原因**：OneDrop 通过本机命令行 `agy` 调用 Antigravity；仅安装桌面 IDE 但未将 `agy` CLI 注册到系统 `PATH` 时无法调用。

**解决**：
1. 在 Antigravity IDE 中打开命令面板（`⌘⇧P`），执行 **`Install 'agy' command in PATH`**（或在终端确认 `which agy` 能输出路径且已完成登录）。
2. 若 `agy` 装在自定义目录，确保路径已写入 `~/.zshrc` 或 `~/.zprofile`。
3. 回到 OneDrop「设置 → 引擎与调度」点击 **「测试连通」**（或终端运行 `onedrop ping --agent agy`）确认显示就绪。

---

### Q2: 为什么不建议把 `agy` 设为全局默认引擎或智能调度引擎？

**原因**：`agy` 每次无头调用都会消耗个人 Antigravity 对话额度。如果把「智能调度引擎（`decision_agent`）」或高频「定时哨兵（`watch:`）」绑定到 `agy`，后台每次路由判断与定时巡检都会消耗配额。

**建议**：
- 全局默认引擎与智能调度优先选 `claude`、`grok` 或 `codex`，纯确定性检查优先选 0 Token 的 `shell` 脚本。
- 仅在确实依赖 Antigravity 专属插件或内部 MCP 工具链的**单个节点**中，单独打开「调整节点」将该节点的执行引擎指定为 `AGY`（或在 `DROP.md` 中写 `engine: agy`）。

---

### Q3: 运行 `agy` 节点报错 `agy 无头模式权限被拒 (...)` 或 `jetski: no output produced` 怎么办？

**原因**：在默认的 `permission: readonly` 和 `controlled` 级别下，OneDrop 以 `agy -p --mode auto` 无头方式运行，严格遵守本机 `~/.gemini/antigravity-cli/settings.json` 的安全策略与工作目录沙箱。一旦节点尝试访问工作目录外的文件，或执行在 `--mode auto` 下需要人工点确认的命令 / MCP 工具，无头进程没有交互窗口可点“允许”，就会直接拒绝并返回被拦截的动作名称。

**解决（按推荐顺序三选一）**：
1. **跨目录读取被拒**：在节点的 `DROP.md` 中补充启动目录 `cwd: "{{vars.xxx}}"` 或额外白名单目录 `add_dirs: ["/需要读取的路径"]`（OneDrop 会自动转为 `--add-dir` 传给 `agy`）。
2. **首次命令/工具需交互授权**：直接点击失败卡片右下角的 **「终端接管」**（OneDrop 会自动拉起终端恢复或重放该次 `agy` 命令），在终端手动授权，或在 `~/.gemini/antigravity-cli/settings.json` 中放行对应只读工具。
3. **可信内部节点需要完全免确认执行**：在该节点的 `DROP.md` 中显式声明 `permission: full`（或在 `~/.onedrop/config.yaml` 中设置 `engines.agy.permission: full`），此时 OneDrop 会传 `--dangerously-skip-permissions` 跳过无头权限拦截。

---

### Q4: 配置了 `agy` 模型名后「测试连通」失败怎么办？

**原因**：不同账号环境或 CLI 版本下，`agy --model <名称>` 可用的模型标识不完全一致；填写了当前账号无权访问或拼写不匹配的模型名会直接失败。

**解决**：
- 在「设置」或「调整节点」中**将执行模型输入框留空**（直接沿用本机 `agy` CLI 的当前默认模型），再点击 **「测试连通」**（或运行 `onedrop ping --agent agy`）核验返回 `PASS`。
- 确认可用模型标识后，再按需填入具体模型名并点「测试连通」验证。

---

### Q5: 用 `agy` 跑节点会把我的 Antigravity 会话列表塞满垃圾记录吗？

**不会**。
- OneDrop 节点默认使用 **「临时会话」（`session: ephemeral`）**：节点运行完毕后，OneDrop 会自动执行 `agy conversations clean --yes <conversation_id>` 清理本次无头会话，完整的输入输出与步骤日志只保存在你本地的 `~/.onedrop/logs/`。
- 只有当你在节点设置里主动切为 **「持久会话」（`session: keep` / `continue`）** 时，才会保留外部会话以便多轮追问或用 `agy -r` 接管恢复。

---

## 二、安装与 `onedrop` CLI 常见问题

### Q6: 他人收到安装包打开时提示「已损坏，无法打开」怎么办？

**原因**：通过聊天工具或浏览器下载未公证的内部分发 `.dmg` / `.app` 时，macOS 会自动附加 `com.apple.quarantine` 隔离属性。

**解决**：
- 优先使用分享包自带的 `bash ./install.sh` 安装（脚本已内置自动清理隔离属性）。
- 若已手动拖入 `/Applications`，在终端执行一行命令即可解除：
  ```bash
  xattr -cr /Applications/OneDrop.app
  ```

---

### Q7: 终端执行 `onedrop` 提示 `command not found` 怎么办？

**解决**：
1. 打开 OneDrop **「设置 → 目录与扩展 → 命令行工具」** 点击 **「安装到 PATH」**（或直接运行 `/Applications/OneDrop.app/Contents/MacOS/OneDrop install-cli`）。
2. 如果状态提示已链接到 `~/.local/bin/onedrop`（需加入 `PATH`），在 `~/.zshrc` 末尾加一行并刷新终端即可：
   ```bash
   echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc
   ```
