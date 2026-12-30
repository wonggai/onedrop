---
name: onedrop-workflow
description: Create, author, orchestrate, or distill OneDrop nodes, quick actions, scheduled briefings, Smart Dispatch rules (`~/.onedrop/DISPATCH.md`), and multi-agent Python workflows under `~/.onedrop/drops/<id>/` (`DROP.md` + optional `scripts/workflow.py` / `scripts/*.sh` + `references/`), consulting `~/.onedrop/registry.yaml` first to avoid duplicates and support multi-node chaining (`after:` or `DISPATCH.md` `flows`). Use whenever the user asks to create/edit/chain a OneDrop node/rule/workflow, customize Smart Dispatch routing (`DISPATCH.md`), turn a conversation workflow into a OneDrop node, or says "做一个 OneDrop 节点", "新建 OneDrop 节点", "沉淀成 OneDrop 节点", "编排 OneDrop 流程", "编排智能调度", "配置 DISPATCH.md", "做一个 OneDrop 规则", "写个 OneDrop workflow", "生成 drop.md", "给 OneDrop 加个定时任务", "capture as onedrop", or "create a onedrop node".
---

# OneDrop 节点编排与 CLI 提醒接入指南

把用户的快捷指令或跑通的流程沉淀为 `~/.onedrop/drops/<id>/DROP.md`（按需配 `scripts/` 和 `references/`），或让外部项目/脚本通过 `onedrop` CLI 直接推送桌面提醒卡片与任务状态。保存或执行后 OneDrop 自动热加载并同步 `~/.onedrop/registry.yaml`，无需重启。

当用户想从刚才的会话、纠正或成功经验中学习时，优先按 `onedrop-learn` 执行。未安装该 Skill 时运行 `onedrop learn` 读取内嵌指引。当前 Agent 提炼后用 `onedrop learn --draft` 提交草稿，更新加 `--drop <id>`。先展示变更，明确确认后才能用 `onedrop learn --apply <提案ID>` 保存。普通新建任务仍可直接使用以下命令。

## 0. CLI 优先捷径（免装 Skill 也可随时按需调用）

只要本机已安装 `onedrop` CLI（可在「设置 → 目录与任务」点「安装到 PATH」或运行 `onedrop install-cli`），任何终端脚本或 AI Agent 均可直接调用：

```bash
# 1) 查重与查看现有节点（新建节点前必跑，避免重复建同质节点）
onedrop list --json
onedrop inspect <node-id>

# 2) 原生创建并自动校验节点（自动同步 registry.yaml 并通知桌面热加载）
onedrop create <kebab-id> --title "节点中文名" --desc "调度场景说明" \
  --output sticky --process "1. 执行步骤..."

# 或通过 --stdin 直接灌入完整自定义 DROP.md（写错自动回滚并报具体行号）
cat <<'EOF' | onedrop create <kebab-id> --stdin
---
name: my-node
title: 示例节点
description: 粘贴报错时定位根因
---

## Process
1. 提取报错栈并给出修复建议。
EOF

# 3) 原生校验、调整、运行与按需查阅规范
onedrop validate [<node-id> | --dispatch]
onedrop edit <node-id> --engine claude --model sonnet --output sticky --tier standard
onedrop run <node-id> ./error.log --headless
onedrop live <node-id> --reason open --json   # 零写入无痕试跑 live_blocks 动态块脚本
onedrop schema           # 查看 14 类卡片 JSON 契约（加 --full 查看完整 CARD_SPEC.md）
onedrop examples         # 查看外部提醒接入与节点创建常用示例
```

### 外部项目 / CI / Agent Hook 接入桌面提醒

其他项目不需要建 `DROP.md` 节点，直接调 CLI 就能复用 OneDrop 的 `38px` 实时运行胶囊与 12 类玻璃便签（若桌面端未启动会自动静默拉起）：

```bash
# 轻提醒：同 --key 原地刷新不堆叠；pass 默认迷你态，warn/fail 默认展开标准态
onedrop notify --key build-web --title "前端构建" --headline "打包完成 (4.2MB)" --metric "3.1s" --ttl 15s

# 零改造包裹长耗时命令：运行期桌面圆球伸长为 38px 计时胶囊，仅失败时弹红色告警卡
onedrop wrap --key unit-test --title "竞态单测" --only-fail -- go test -race ./...

# 多阶段长任务：实时刷新桌面胶囊步骤，结束自动收起胶囊并落卡
onedrop task start --key deploy --title "灰度发版" --step "构建镜像"
onedrop task step  --key deploy "滚动实例 6/12"
onedrop task done  --key deploy --status pass --headline "12 实例全部健康" --kv "版本=v2.4.1"

# 阻塞式人机确认 (--wait)：等待用户在桌面便签勾选清单并点按钮，向 stdout 返回 JSON
onedrop notify --wait --key prod-gate --title "放量确认" --status warn \
  --headline "灰度 5 分钟无异常，是否全量？" \
  --check "[x] 错误率 < 0.01%" --check "已核对回滚脚本" \
  --action "approve!:确认全量" --action "abort~:中止"
```

## 0.1 节点注册表与多节点编排（防重复核心）

**每次新建或编排节点前，务必先跑 `onedrop list --json` 或读取 `~/.onedrop/registry.yaml`**：
- 文件由 OneDrop 自动维护，列出全部已安装节点的 `id`、`title`、`description`、`trigger`、`engine`、`after`、`output` 和 `path`。
- **防止重复创建**：如果注册表里已有功能、触发条件高度相似的节点，直接告知用户复用或原地修改该 `DROP.md`，不要重复建同质节点。
- **单节点独立 + 多节点自由编排**：
  - 独立快捷指令：不写 `after:`，既可拖文件触发也可点 `▶` 单独运行。
  - 永久串联编排：在下游节点的 frontmatter 里写 `after: [<已有节点id>]`，每次上游跑完固定喂给下游（实线光路）。
  - 条件接力编排（`relays:`）：当上游节点只在特定异常/分支条件下才需要转交某个公共协助节点（例如发版撞冲突时转交公共 `qa-conflict-resolver`，解决后再自动回到发版节点续跑），在上游节点写 `relays: [{drop: <协助节点id>, when: 合并冲突, return: true}]`。聚焦视图会渲染虚线条件光路与回流环，协助节点仍保持独立公共节点，且自动接力严格限制在 `relays:` 白名单内。
  - 按场景/意图动态编排（`~/.onedrop/DISPATCH.md`）：各节点保持独立不写死 `after:`，在 `~/.onedrop/DISPATCH.md` 用可选 YAML 头（`manual_only`、`confirm_only`、`flows` 多阶段 `stages: [[a], [b]]`）+ 自然语言 `## Dispatch Rules` 编排智能调度策略（用户未配置时自动走内置通用默认规则，保存即热生效）。
  - 跑完后智能下一步建议（零配置默认开启）：运行时自动向节点注入本机其他已启用节点的精简目录，节点若在结果中发现明确匹配其他节点职责的线索（如文档中提到的埋点名、日志中的关联报错），会自动在卡片底部浮出 `suggestions` 胶囊（支持 `Tab` 聚焦预览、`Enter` 单跑、`⌘+Enter` 并发执行并自动透传上下文）；仅在纯格式转换等无需后续推荐的工具节点中才需写 `suggest_next: false`。
  - 卸载节点：删除 `~/.onedrop/drops/<id>/` 目录（或在 UI 中「调整节点 → 一键卸载」/`onedrop rm <id>`），OneDrop 会自动从 `registry.yaml` 注销。（注：无参运行 `onedrop uninstall` 为交互式卸载整套 OneDrop 应用与 CLI/数据，与 `onedrop rm <id>` 卸载单节点不同）。

## 核心原则（给用户省心）

1. **少问多推荐**：不要连问一堆选项。根据用户要做的事，自己选好最合适的引擎、会话方式和展示位置，直接生成可用规则。
2. **配置只写用得到的**：不要把几十个默认字段全铺进 `DROP.md`。通常保留 6–12 行关键配置即可，多余的全省掉。
3. **每项配置带一句大白话注释**：写进 `DROP.md` 的每个配置项后面加一句简短 `#` 注释，让用户一眼看懂它是干嘛的、想改可以填什么。
4. **回复短、说人话、去 AI 味**：不要写长篇大论，不要用“赋能、闭环、全链路、零摩擦、矩阵”这类套话。

---

## 1. 先选最轻的执行方式

| 需求 | `engine` | 需要建的文件 |
|---|---|---|
| 纯脚本就能搞定（统计、格式化、查端口/磁盘） | `shell`（不花 Token） | `DROP.md` + `scripts/run.sh` |
| 单次调用一个 AI（拖文件、点一下跑、每天早报） | `grok` / `claude` / `codex` / `agy`（或省略用全局默认） | `DROP.md`（需要强校验再加 `scripts/verify.sh`） |
| 先本地筛选再并发调多个 AI，或不同步骤换不同模型 | `workflow`（有 `scripts/workflow.py` 会自动识别） | `DROP.md` + `scripts/workflow.py`（长规范放 `references/`） |

> 默认**不要选 `agy`**（除非用户明确说要用 `agy`），避免误耗额度。

---

## 2. 目录结构

```text
~/.onedrop/drops/<kebab-id>/
├── DROP.md              # 必填：配置 + 任务说明
├── scripts/
│   ├── workflow.py      # 可选：Python 多 Agent 编排（直接写顶层 await，只用标准库）
│   ├── run.sh           # 可选：engine: shell 时执行的脚本（chmod +x）
│   ├── probe.sh         # 可选：定时任务的本地预检脚本（有变化才调 AI，省钱）
│   └── verify.sh        # 可选：强验收脚本（非 0 退出直接判失败）
└── references/          # 可选：长参考清单，运行时只传路径，按需读取不浪费 Token
```

不要把规则写进 `~/.agents/skills/` 或 `~/.claude/skills/`，一律放 `~/.onedrop/drops/<id>/`。

---

## 3. 配置速查（按需取用，不用的别写）

### 常用默认推荐

- **定时早报 / 周报 / 持续跟进**：`output: sticky` + `sticky.size: wide` + `session: continue` + `watch.missed: run_once`
- **单次临时分析 / 拖文件排查**：`session: ephemeral`（默认，不污染外部会话记录）
- **多文件批量排查**（扩展名和单文件规则重叠时）：在 `match:` 里加 `min_files: 2`，拖单文件不重复触发

### 字段说明（给 `DROP.md` 写注释时直接参考这些大白话）

```yaml
---
name: daily-briefing             # 目录名，小写字母和短横线
title: 每日工作早报               # 节点和便签标题（4-10字）
description: 工作日早上汇总重点    # 一句话说明
task: true                       # 是否支持无输入一键运行（点 ▶ 直接跑）
output: sticky                   # 结果去哪：sticky(贴桌面) | card(面板) | copy(自动复制) | file(导出文件)

engine: grok                     # 用哪个工具：shell | grok | claude | codex | agy | workflow
model: grok-4.5                  # 指定模型，留空继承 config.yaml 中 engines.<engine>.model（本机 MCP/Skill 默认已开启）
cwd: "{{vars.workspace}}"        # 标准执行空间（注意以 {{ 开头需加引号），支持引用 ~/.onedrop/config.yaml 的 vars
session: continue                # 会话怎么管：ephemeral(不留记录) | keep(每次新开但保留) | continue(接着上次继续聊)
session_reset: weekly            # 多久重开一次新会话：never(不重置) | daily(每天) | weekly(每周) | 数字(如 10 轮)
permission: readonly             # 权限：留空继承 config.yaml 的 engines.<engine>.permission，否则 readonly | controlled | full
history: all                     # 本地日志策略：all(默认保留历史多条) | latest(不保存历史，永远只保留最新 1 条)
max_sub_agents: 8                # workflow 单次最多调几次子 Agent，防跑飞

# workflow 按角色指定不同工具和模型（单 Agent 规则不用写这段）
agents:
  scanner:
    engine: grok
    model: grok-4.5
    session: ephemeral           # 扫描器不留会话记录
  synthesizer:
    engine: claude
    model: sonnet
    session: continue            # 汇总器接着上次上下文聊

# 拖文件/链接/文字触发（不需要拖拽触发就别写这段）
match:
  kinds: [file]                  # 接受类型：file | image | url | text | clipboard
  extensions: [.log, .out]       # 匹配的后缀
  filename_glob: ""              # 文件名通配符，多个用 | 隔开
  url_regex: ""                  # 链接正则
  text_regex: ""                 # 文本正则
  min_files: 0                   # 至少拖几个文件才触发（批量规则写 2）
  priority: 70                   # 优先级，数字越大越靠前

# 定时 / 盯目录触发（后台静默跑，不弹主界面）
watch:
  at: "weekdays 09:00"           # 固定时间：如 "09:00"、"09:00,18:00"、"weekdays 09:30"、"fri 17:30"
  cron: ""                       # 标准 5 段 cron，如 "30 9 * * 1-5"（和 at 二选一即可）
  every: ""                      # 固定间隔，如 "5m"、"1h"
  missed: run_once               # 电脑合盖错过时间：skip(跳过，默认) | run_once(开盖补跑一次)
  dir: ""                        # 盯住某个文件夹，如 "~/Downloads"
  probe_script: ""               # 先跑本地脚本，满足条件再调 AI
  notify_on: change              # 探针什么时候唤醒 AI：change(有变化) | alert(报错/非0) | always(每次)

# 桌面贴板与原生结果卡样式（output: sticky 时按需写，不写也能直接用）
sticky:
  size: wide                     # 贴板大小：mini(轻提醒) | compact(小) | wide(中大) | board(大屏)
  result_display: medium         # 落桌面默认形态：medium(中等预览，点卡展开) | expanded(直接展开) | silent(不弹)
  position: top-right            # 贴在哪：top-right | bottom-right | top-left | bottom-left | right-center | remember
  default_tab: summary           # 默认先看哪页：summary(汇总) | detail(详细会话)
  replace: true                  # true=更新同一张贴板不刷屏；false=每次新贴一张
  pin_on_fail: true              # 跑失败时也贴出来提醒

# 结构化结果卡片预设与组件白名单（14 种原生 Metal 组件）
card: auto                       # auto | dashboard | reply | briefing | diff(全宽单栏展示代码 Diff，不拆左右窄栏) | alert | mini | quote(证券实时行情与分时/日K走势卡)
card_blocks: [diff, callout, checklist, kv, actions] # 优先展示的积木顺序（代码/冲突审核类节点务必把 diff 放第一位；行情类用 [quote, kv]；actions 会自动固定在卡片底部常驻区免滚动）
confirm_policy: agent            # 联动确认策略：留空(写节点默认需确认) | agent(由 Agent 按高/低危动态设置 confirm:true/false) | always(强制确认) | never(免确认)
auto_relay: true                 # 为 true（或声明了 relays:）时，允许 auto:true,confirm:false 建议自动接力下游，并在低危完成或点确认后自动续跑上游调用方
relays:                          # 可选：显式条件接力拓扑 + 自动接力白名单（面板渲染虚线光路与条件回流胶囊）
  - drop: qa-conflict-resolver   # 目标公共协助节点 ID
    when: 合并冲突                # 虚线光路上的简短触发条件标签（2~6 字）
    return: true                 # true(默认)=协助节点完成/确认后自动回流续跑本节点；false=单向转交不回流
actions:                         # 白名单互动按钮（自动固定在卡片底部常驻区；本节点 scripts/ 自动在 PATH 中）
  clean_checked:
    title: 清理已勾选项
    kind: shell                  # shell | rerun | run_drop(自动把当前卡片内容与勾选项传给下游) | copy | copy_checked | copy_unchecked | open
    command: clean.sh {{checked_items}}
    tone: primary                # primary | ghost | danger
    resume_caller: true          # 可选：shell 执行成功(exit 0)后自动关闭当前便签并续跑挂起的上游调用节点（或用 then_drop: <id> 指定固定下游）

# 可选：动态局部刷新块（只刷新卡片上这几个区块，0 磁盘日志写入、卡片不可见立即停定时器）
live_blocks:
  - id: stock-live               # 唯一槽位 ID（小写字母/数字/短横线）
    blocks: [quote, kv]          # 要局部覆盖的组件类型（最多覆盖这几类，其他静态/AI 区块原封不动）
    source: ./scripts/run.sh     # 必须是本节点目录内的确定性脚本，严禁调用 AI/LLM
    trigger: [open, interval, manual]  # open(打开/切参数时) | interval(可见时轮询) | manual(点右上角 ↻)
    interval: 15s                # 轮询间隔 >= 5s（仅卡片可见时生效，关闭或切走立刻取消进程）
    cooldown: 3s                 # 打开防抖冷却，默认 3s
    timeout_sec: 5               # 超时秒数 1..30（默认 5s）；超时/失败自动保旧显示"离线 · ↻"
    update_header: true          # true=同步刷新顶部 metric/headline/更新时间；false(默认)=只改卡片内局部块
    place: replace               # replace(默认替换同类型块) | top(置顶) | bottom(置底)
---

## Process
写清楚要做什么、不能做什么（如只读不改代码）。
```

> 如果需要严格验收（如改代码、上线检查），加 `mode: verified`、`verify_script: ./scripts/verify.sh`，并在正文末尾补 `## Verification` 与 `- [V1] ...` 条目。
> **通用解耦规范（强制）**：
> 1. **严禁写死个人路径或账号**：用户目录、工号等统一放进 `~/.onedrop/config.yaml` 的 `vars:`（`DROP.md` 用 `"{{vars.xxx}}"`，脚本读 `ONEDROP_VAR_XXX` 或 `onedrop_sdk.get_var("xxx")`）；引擎默认模型与权限统一放 `engines:`。
> 2. **只声明业务目标与安全边界，不绑死底层具体工具传输名**：`## Process` 写清要查什么、数据与只读边界是什么，让外部 CLI 自主利用本机 MCP、Skill 和 CLI 完成任务，不要硬编码死锁单一 MCP 工具名。
> 3. **禁止手拼卡片 JSON**：`engine: shell` 的 Python 脚本统一 `from onedrop_sdk import emit, get_var, get_registry, suggest, metric, metrics_block, callout, table, kv, snippet, checklist, action, actions_block` 输出卡片（按需通过 `suggestions=[suggest("target-drop", "继续排查...", input="...", hint="...")]` 输出下一步建议）。
> 4. **动态卡片块 (`live_blocks`) 与定时哨兵 (`watch`) 的边界**：需要跨时段后台巡检、留存运行历史或调 AI 分析时用 `watch:`；需要便签/面板在用户看着它时无痕秒级刷新局部数据（行情、Pod 状态、构建进度）时用 `live_blocks:`。`live_blocks` 脚本通过 `ONEDROP_LIVE=1`、`ONEDROP_LIVE_BLOCK_ID`、`ONEDROP_LIVE_REASON`（`open`/`interval`/`manual`）、`ONEDROP_PARAM_*`、`ONEDROP_INPUT_TEXT` 获取单张卡片的独立快照上下文；输出完整 `{"blocks": [...]}`、单块 JSON，或在无需重绘时（如 A 股非交易时段 `interval` 轮询）直接输出 `{"noop": true}` 省电省流量；本地调试可运行 `onedrop live <id> --reason open`（全程零磁盘日志写入）。

---

## 4. `scripts/workflow.py` 写法（纯标准库 + 顶层 `await`）

`os`、`json`、`asyncio` 已预注入，直接写顶层 `await`，不要自己写 `asyncio.run`。

可用接口：
- `INPUT`：`.files`、`.file`、`.text`、`.prev_output`、`.out_dir`、`.work_dir`、`.drop_dir`、`.references`（每项含 `.name` / `.path`）、`.params`、`.vars`、`.registry`（其他已启用节点摘要）
- `RESULT_SCHEMA`：标准输出结构（`headline`、`metric`、`summary`、`content`、`output_files`、`links`、`blocks`、`suggestions`）
- `phase("阶段名")` / `log("日志")`
- `await agent(prompt, *, role=None, schema=None, engine=None, model=None, session=None, session_reset=None, permission="readonly", timeout_sec=120)`
- `await shell(cmd, *, cwd=None, timeout_sec=30)`（返回 `{"exit_code": int, "output": str}`）
- `await parallel(items, fn)` / `await pipeline(items, fn)`
- `finish(headline="", metric="", summary=None, content="", output_files=None, links=None, blocks=None, suggestions=None)`（必须调用以结束并交付结果）

典型模板（先本地 0 Token 筛选 → 并发细查 → 汇总输出）：

```python
phase("本地预筛")
files = INPUT.files or ([INPUT.file] if INPUT.file else [])
hits = []
for f in files:
    if f and os.path.isfile(f):
        errs = [ln for ln in open(f, errors="ignore") if "ERROR" in ln or "FATAL" in ln]
        if errs:
            hits.append((os.path.basename(f), "\n".join(errs[-40:])))

if not hits:
    finish(headline="全部正常（已本地跳过）", metric="0 异常", summary=[f"检查 {len(files)} 份文件，无异常"])

phase("并发排查")
notes = await parallel(
    hits,
    lambda item: agent(f"两句话概括 {item[0]} 的报错原因：\n{item[1]}", role="scanner", schema={"type": "string"}),
)

phase("汇总")
joined = "\n\n".join(f"[{name}]\n{res}" for (name, _), res in zip(hits, notes))
final = await agent(f"合并下面排查结果，给共同原因和最多 3 条处理建议：\n{joined}", role="synthesizer", schema=RESULT_SCHEMA)
finish(**final)
```

---

## 5. 写完必跑校验 & 简明交付

写完目录后，必须先运行原生校验命令（或同目录 `validate_drop.py`）确认没写错：

```bash
onedrop validate <kebab-id>
# 若修改了 ~/.onedrop/DISPATCH.md：
onedrop validate --dispatch
```

通过后再回复用户，**控制在 5 行左右、说人话**：
- 规则放在哪（路径）
- 怎么触发（比如“工作日 9:00 自动在后台跑，合盖错过开盖补一次”）
- 用了什么模型和会话策略（比如“用 grok-4.5，接着上次继续聊，每周自动重开一次”）
- 结果怎么呈现（比如“跑完直接贴在右上角，默认看汇总，可切「详细会话」看过程”）
- 想微调改 `DROP.md` 哪一两行即可

---

## 6. 自主排障地图（用户反馈 OneDrop 任意问题时按此排查）

当用户让你排查「新建节点失败、节点报错、动态卡片离线、调度选错或配置没生效」等任意 OneDrop 问题时，**按下列步骤 1 分钟内定位**：

1. **先跑一键全量诊断**：
   ```bash
   onedrop doctor --ping        # 一次看清守护进程、PATH、config.yaml、引擎连通、校验错误和最近失败日志路径
   ```
2. **文件坐标对照（所有真相都在这里，纯文本可直接读）**：
   - 全局配置与引擎映射：`~/.onedrop/config.yaml`（`decision_agent` 控制智能调度、新建节点与 AI 改写；`default_agent` 为节点缺省引擎；`vars` 放用户目录与账号变量）
   - 节点目录与注册表：`~/.onedrop/drops/<id>/DROP.md`（+ `scripts/`、`references/`）、`~/.onedrop/registry.yaml`
   - 智能调度策略：`~/.onedrop/DISPATCH.md`（与纠错记忆 `~/.onedrop/dispatch_feedback.yaml`）
   - 全量运行与建节点日志：`~/.onedrop/logs/`（Markdown 内含实际执行命令、入参、过程步骤与原始 stdout/stderr）
3. **按症状对号入座**：
   - **新建节点 / AI 改写失败**：查 `~/.onedrop/logs/` 中最近的 `*-forge-drop-*` / `*-refine-drop-*`；确认 `decision_agent` 可连通（`onedrop ping --agent <decision_agent>`）。如果你本身就是用户的 AI Agent，**直接用 `onedrop skill` + `onedrop create <id> --stdin` + `onedrop validate <id>` 建节点**，比 UI 单轮调用更稳。
   - **节点运行报错 / 权限被拒**：读失败日志 `.md` 里的命令与报错，在终端用 `onedrop run <id> [输入] --headless` 复现；若 `agy` 无头报权限被拒，检查 `cwd`/`add_dirs`、`~/.gemini/antigravity-cli/settings.json` 或切 `permission: full`。
   - **动态卡片 `live_blocks` 离线或没刷新**：运行 `onedrop live <id> --reason open --json` 无痕试跑（不写日志），核对脚本权限、`timeout_sec` 与 `{"noop": true}` 逻辑。
   - **改了 `DROP.md` 不生效 / 不显示**：运行 `onedrop validate [<id> | --dispatch]` 修复 YAML 引号（如 `"{{vars.xxx}}"`）或脚本 `+x` 权限。
