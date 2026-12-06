# Cycle 390 — agy 1.5.25 alignment

> **状态**: 证据基线已迁移至 1.5.25；**不是**全量 changelog 对齐。
> 本文记录实测到的契约差异、已落地的改动，以及仍未覆盖的缺口。

## 1. 基线指纹（一手）

| 项 | 值 |
|---|---|
| 二进制路径 | `/Users/gear/.openagy/bin/agy-1.5.17` |
| `--version` | `1.5.25` |
| 字节数 | 262,077,584 |
| SHA-256 | `da2e790b0ee453a3ad5f2325afacc88d9fc1ff3136e377113ab2edaf15c3edb5` |
| 提取目录 | `out/extracted-1.5.25/` |
| 前驱（`.old`） | 1.5.24，235,497,168 B，sha256 `2a556871...` |

**文件名不是版本。** 自动更新器反复重写 `agy-1.5.17` 这个槽位；本次它装入的是
1.5.25，1.5.24 被移到同目录的 `.old` 文件。`--version` 与内嵌 changelog 都报
1.5.25，两者一致。

**官方分发包仍未取得校验和**：`make fetch-upstream` 依旧 curl exit 56。因此本
cycle 只声明「安装了厂商构建的二进制」，不声明「校验和验证过的官方 tarball」。

## 2. 漂移分析结果

`python3 scripts/re/drift_analyzer.py --binary <1.5.25> --baseline-dir <1.5.24 extraction> --baseline-version 1.5.24`

| 维度 | 结果 |
|---|---|
| CLI flags | 29 → 29，**零差异** |
| Slash commands | 47 → 47，**零差异** |
| Tool schemas | 13 → 13，**零差异** |
| pclntab 符号 | 196,658 → 220,023（+23,575 / −210） |

符号增量里 **23,110 个是 `google3/third_party/golang/` 等标准库/工具链**（`compress/zlib`、
`debug/elf` 等），说明 1.5.25 的构建保留了更多调试符号，而不是契约变化。真实的
`google3` 侧增量集中在 IDE（`language_server_pb`、`otel`、`code_assist_client`）与
`oneharness` 的 hook 状态机 —— 这两块都不在 CLI 的表面契约上。

## 3. 已落地的契约变更

### 3.1 `AGY_CLI_GRAPHICS` 取代 `CLI_GRAPHICS`

1.5.25 changelog：

> Changed the terminal graphics override environment variable from `CLI_GRAPHICS`
> to `AGY_CLI_GRAPHICS` (`kitty`, `iterm2`, or `off`/`none`/`false`/`0`);
> `CLI_GRAPHICS` is no longer read.

- 二进制确认：`strings` 里存在 `AGY_CLI_GRAPHICS`，**不存在** `CLI_GRAPHICS`。
- 改动：`internal/ui/graphic/detect.go` 的 override 读取与相关注释。
- 保留 `ascii` 作为 `none` 的同义值（1.5.25 的清单没列它，但旧值仍只是「关」）。

### 3.2 hooks 在用户/工作区作用域下 **fail open**

1.5.25 内嵌的 `agy-customizations/docs/hooks.md` 新增 "Error Handling" 一节：

> Execution failures in user and workspace `hooks.json` hooks (non-zero exit code,
> missing binary, timeout, invalid JSON, or unrecognized `decision`) are logged and
> **fail open** so a broken hook does not block tool calls.
> To block a tool call from a `PreToolUse` hook, exit `0` and emit
> `{"decision": "deny", "reason": "..."}` on `stdout`.
> Organization-enforced `PreToolUse` hooks, sandbox host-execution refusals, and
> MCP/SDK policy hooks remain **enforced**.

- 改动前：无法识别的 `decision` 被升级为 `ask`（阻断），失败一律记入 `Problems`。
- 改动后：无法识别的 `decision` 记入 `Problems` 后**不参与决策**（`Fire` 直接
  `return`），与其他执行失败一致。
- 改动：`internal/core/policy/hooks/runtime.go` 的 `merge`，以及 `runtime_test.go`
  的 `TestFireFailsOpenOnAnUnknownDecision`。
- **组织强制（Organization-enforced）hook**：1.5.25 把这一类列为 fail-closed 的例外。
  克隆原本没有能表达「组织强制」的配置来源，本轮补上了机制：managed
  `admin_settings.json` 的 `hooks` 段（与 `pluginControls` 同一个组织通道）
  读出的每条 `Entry` 都标记 `Required`，运行时执行失败或给出无法识别的
  decision 一律 deny；用户/工作区 hook 仍然 fail open。注意：参考的 admin
  schema 无法从二进制还原，这条是克隆自己的约定（复用 hooks.json 的文档形状），
  已在代码里写明。commit `49a69d77`，测试见 `required_test.go`。

### 3.3 `remote-control` 的帮助文案

`agy --help` 在 1.5.25 只变了一行：

```
-  remote-control  Manage the remote-control background daemon (start, status, stop)
+  remote-control  Connect this machine to web/mobile Remote Control (start, status, stop)
```

- 改动：`internal/cli/parser.go` 的 `Short`，以及 golden
  `internal/cli/testdata/help_1.4.6.txt` 的对应行。
- 新捕获：`internal/cli/testdata/help_reference_1.5.25.txt`（10,160 B，18 sections，
  sha256 `9c9e377120bde79c56ed757ace2ad7429136ab4801577a27142a960be0e083ab`）。

### 3.4 模型档案 **回退** 1.5.24 的家族拆分

这是 1.5.25 最有意思的一处：它把 1.5.24 拆出来的三个家族收回去了。

| | 1.5.24 | 1.5.25 |
|---|---|---|
| 家族（带 checkpointer payload） | 14 → 13 | **11** |
| 别名 | 50 | 50 |
| 被移除的家族 | — | `MODEL_PLACEHOLDER_M427`、`_M668`、`_M737` |

重新折叠：

- `M427`、`M437`、`M438`、`M670`、`M736` → `M420`
- `M668`、`M681` → `M667`
- `M737` → `M465`

三个退役家族与它们折回去的家族 payload **完全相同**（512,000 / 32,768 / 50,000），
所以任何窗口都没有移动 —— 变的只是「某个 id 解析到哪个家族」。

- 改动：`internal/features/models/modelctx/profiles.go` 删除三行家族、
  重指八个别名、重写文件头的 delta 说明。
- 新 fixture：`testdata/model_profiles_1.5.25.json`（96,942 B）。
- 新测试：`profiles_1525_test.go` 两个用例（家族/别名 delta + flag delta）。
- 历史测试 `profiles_1524_test.go` 改为**对两份 fixture 断言**，不再依赖活表 ——
  否则 1.5.25 的回退会让「1.5.24 的 delta 记录」永久失败。

### 3.5 版本 pin 与 changelog

- `internal/core/version/version.go`：`Reference` 1.5.24 → **1.5.25**。
- `internal/cli/testdata/changelog_reference.txt`：301,737 B / 1,551 行 →
  **308,648 B / 1,584 行**，109 sections / 1,367 bullets。
- `changelog_data_test.go` 的五个常量与 `changelog_stubs_test.go` 的首 bullet、
  `changelog_upstream_test.go` 的版本列表同步更新。
- `internal/infra/referencedrift/reference.lock.json`：version 与三条 artifact 记录。

## 4. 本轮补上的缺口

以下 bullet 本轮已实现，并有实测依据（详见各 commit message 的第一手记录）：

| # | 1.5.25 bullet | 状态 | 依据 / commit |
|---|---|---|---|
| 1 | Kitty 图形在 tmux 3.3+ `allow-passthrough` 下的透传 | **已实现** | `WrapTmuxPassthrough` + `Capabilities.NeedsTmuxPassthrough`（仅 `AGY_CLI_GRAPHICS=kitty` 强制时包装）；`1d4897f6`。tmux 3.3 真机外层终端渲染未截图，只固定了触发条件与转义编码 |
| 5 | `agy acp` 的 `autoReview` 元数据 | **能力标志已实现** | `initialize` 的 `_meta.antigravity.autoReview: true`，与参考逐字节一致；`0968fcb8` |
| 9 | SSH 终端能力探测扩容（15 个终端、批量背景色探测、macOS `/dev/tty`） | **真彩色部分已实现** | TERM_PROGRAM / LC_TERMINAL / VTE_VERSION / KONSOLE_VERSION / TERMUX_VERSION / WARP_HONOR_PS1 / PTYXIS_VERSION / GUAKE_TAB_UUID；`0a8356e6`、`e89d5aea`。批量背景色探测与 `/dev/tty` 修复**仍未做**（克隆没有启动探测可批量化） |
| 10 | `agy plugin validate` 检查 `mcp_<plugin>_<server>_` 前缀的 64 字符与字符集限制 | **已实现** | 38 个 fixture 与参考逐条一致（严重度、文件、措辞）；`2116d75d` |
| 11 | `/swarm` 拒绝未加引号的 `@mention`、对未知成员告警 | **规则与看板已实现** | `swarmboard.CheckMentions` + `Board.MentionIssues`；`02b1ca07`。克隆没有 swarm 执行器，端到端路由仍不存在 |
| 21 | 面板文本输入光标在浅色主题下用反色而非浅灰 | **已核实无需改动** | 所有面板光标已是 `\x1b[7m\x1b[37m` 反色块；本轮只做核对，没有 diff |
| 22 | `/rewind` 预览的多字节 UTF-8、宽字符宽度、裸转义 | **已实现** | `firstRow` 改用 `ansi.Strip` + `ansi.Truncate`（按显示格计数）；`02b1ca07` |
| 26 | `PreToolUse` 覆盖参数不得把大于 2^53 的整数取整、且要处理 JSON `null` | **已实现** | `mergeHookArgs` 对 `null` 不再 panic；大整数保留由测试固定；`1d4897f6` |
| — | 组织强制 hook 保持 fail-closed（原先「有意降级」） | **已实现机制** | `admin_settings.json` 的 `hooks` 段 → `Entry.Required` → 运行时失败即 deny；`49a69d77`。组织 schema 是克隆自己的约定，参考的 admin schema 无法从二进制还原 |
| 7 | `/theme` 浏览选项时整个 CLI 实时预览，`Esc` 还原进入前的 scheme | **已实现** | submenu 的 Up/Down 走 `ApplyTheme` seam，Esc 还原；旧测试钉的 1.5.18「只改预览卡片」行为按 1.5.25 changelog 第 7 行作废；`cd8771ce` |
| — | 复制散文段落/长 URL 在软换行处被插硬换行 | **已实现** | `ConversationSelectionText`：连续非空散文行拼接、块起始行（列表、标题、表格、引用、围栏、工具行字形）不拼、空行保留；分隔符由跨界的 token 决定——URL/绝对路径原样相接，其余补回被换行吃掉的单个空格；`c0d2c4a9`、`349801bd` |
| — | 复制全文对话带上 Markdown 左边距 | **已实现** | 同一函数去掉 2 格 `ConversationMargin`，代码块相对缩进保留；`c0d2c4a9` |
| — | Markdown URL 在连字符处被拆行（本可整行放下时） | **已实现** | 渲染前把可放下的 URL 的 `-` 换成 U+2011，渲染后还原；围栏与行内代码、链接目标不动；`643458d2` |
| — | `GEMINI_API_KEY` 会话 403 ToS 打印原始 payload | **已实现** | `apierror.TermsViolationMessage`：服务端 `error.message` + 下一行 appeal 链接；`Message()` 改为解码首个 JSON 值，尾部附加文本不再让整包回退；`81f940e3` |
| — | rolling 5-hour 限额被当瞬时错误重试 | **已实现** | `quotaKeywords` 加 `5-hour usage limit` / `5 hour usage limit`，`FiveHourLimitMessage` = `5-hour usage limit reached`；`81f940e3`。浏览器视图的 `Select another model` 动作不在 CLI 范围 |
| — | OS 系统代理（未设 `HTTP_PROXY`）回退 | **macOS/Windows 已实现** | `internal/core/netproxy`：env 优先 → `scutil --proxy` / 注册表 → `NO_PROXY` 与回环旁路；接入 agyproxy 与 auth 的 HTTP 客户端；`285ac4b4`。Windows 只做了交叉编译，本机无法运行 |
| — | `plugin validate` 的 `mcpServers` 计数漂移 | **已修** | spec 插件下只数 `mcp.json` 里**可加载**的 server，不再回退 `mcp_config.json`；与 `TestMCPPrefixCountsOnlyTheLoadableServers` 一致；`d60aec93` |

## 5. 仍然 **未** 覆盖的缺口

以下 bullet 仍然只做了逐条阅读，**没有**实现或没有做端到端验证。不要把它们当成已完成。

| # | 1.5.25 bullet | 状态 |
|---|---|---|
| 1 | tmux 透传的**外层终端实测** | 只固定了触发与编码；没有 tmux 3.3 + `allow-passthrough on` 的真机渲染截图 |
| 2 | `/projects` 在 `--remote-agent` 下的 `Setup Script` 步骤 | **未实现**。proto 里有 `RunCommandToolConfig.shell_setup_script`（字段 10），但克隆没有远端项目环境模型，也没有该项目更新的请求体；凭空造 wire 属于虚设能力，故不做 |
| 5 | `agy acp` 的 **per-call** `autoReview` 与升级触发原因 | **未实现（实测不支持当前做法）**。用仓库自带 CloudCode mock 驱动 1.5.25 跑了 `auto`/`accept-edits`/`default` 三种模式：自动批准的工具调用**不带任何 `_meta`**，也从未发过 `session/request_permission`。给它加标记会与实测矛盾 |
| 9 | 启动批量背景色探测、macOS `/dev/tty` 探测修复、被吞掉的启动按键 | 未实现 |
| 18 | `Seasonal Themes` 关闭时 `/theme` 仍列出 seasonal scheme | **无法证明**。克隆根本没有注册 seasonal scheme，所以「因缺席而一致」。1.5.25 二进制里只有 `types.IsSeasonalColorScheme` 这个函数名，scheme 清单没有以可还原的字符串出现（`strings` 只找到 chroma 的 `autumn` 样式，与 CLI 调色板无关） |
| 12 | 消费者/Vertex 付费账户的多模态媒体处理与分辨率元数据 | 未实现。克隆的消息通道已按 MIME 原样转发（`MediaPart` → `actor.ImagePart` → `inlineData`），没有丢非图片媒体的过滤；缺的是 `mediaResolution` 元数据与工具响应媒体，均无 wire 证据 |
| 13–33 | Remote Control 浏览器视图的其余修复 | **不在 CLI 范围**（`rcfrontend/`，本轮未动） |

另外两项仍然悬空、本轮没有推进：

- **1.5.25 的 live wire 捕获**：`model_tools_*.json` 仍停在 1.5.23 的捕获。工具
  声明本身在 drift 里零差异，但「1.5.25 实机发出的 request body」没有重新抓。
- **`/theme` 选择器的视觉一致性**：1.5.24 时记录为 37.8% 像素匹配的视觉漂移，
  1.5.25 没有重新评估。

## 6. 证据树只保留最新版

`out/extracted-1.5.23` 与 `out/extracted-1.5.24` 已删除，只留
`out/extracted-1.5.25`（约 82 MB / 1,020 个文件；两者共删除 2,037 个跟踪文件）。
被删的两棵树没有提供任何新证据：同一份 embed bundle、lexer 与资源出现了三次。
引用同步改为「解析最新树」：`scripts/re/parity_fuzz.py` 与
`scripts/re/verify_reproducibility.py` 调用 `newest_extraction()`，
`cmd/tui-inventory` 的默认路径指向 1.5.25。详见 `5459d96f` 与
`docs/guide/reference-drift.md` 的保留规则。

## 7. 验证

本轮实测通过的闸门：

```
go build ./...                                   # 通过
make arch                                        # 通过（R1–R6）
./scripts/verify.sh test                         # 架构 / 对齐套件全绿；整包阶段见下
go test ./internal/core/policy/hooks/            # 通过
go test ./internal/features/plugins/...          # 通过
go test ./internal/ui/graphic/ ./internal/ui/render/color/   # 通过
go test ./internal/ui/views/{swarmboard,rewindpanel}/        # 通过
go test ./internal/app/agentserver/              # 通过（单独跑）
go test ./rcterminal/                            # 通过
git diff --check                                 # 通过
```

**整包并行阶段的三个失败都不属于本轮改动，已逐一定位：**

1. `rcterminal.TestRealPTY_MidtermANSIRenderAndResumeOffset`——首轮整包失败，
   之后在独立 worktree（base commit `7f87c95a`）复现不了：单独跑、六份并行、
   20 个 CPU 占用进程、4 秒慢 `$SHELL` 包装器全部通过。失败时的屏幕显示
   `~/.bash_profile:37` 的 `java_home -v 23` 打印的两块 “Unable to locate a Java
   Runtime”（本机未装 JDK）。已改为先等登录 shell 安静（`waitQuiet`，500ms 静默、
   20s 上限）再输入（`26f3e47f`）；修后整包含此用例已通过（19.8s）。
   这是缓解，不是已证明的根因修复。
2. `internal/app/agentserver.TestAHPServer_Reconnection`——整包中一次 404
   （`ws://[::]:65422/ahp`）。该包单独运行、以及 base commit 上单独运行都通过；
   而 `agentlink` 的 mux 用 `HandleFunc("/")` 兜底，不可能自己返回 404，
   说明那次响应来自本进程外，属环境抖动，未复现，不猜根因。
3. `-shuffle=on` 下 `TestACPAgent_CancelAndClose_StopsTasks` 稳定失败——
   **已在 base commit `7f87c95a` 的独立 worktree 用同一 seed
   `1796491987190026000` 复现**，属既存的测试顺序依赖，与本轮无关。

结论：不要声称 `./scripts/verify.sh test` 整包已绿。可复现的失败只有第 3 条，
且它在本轮之前就存在；第 1 条已缓解；第 2 条未复现。

`./scripts/verify.sh test` 里 `features/compat/agy` 与 `infra/referencedrift` 的
`TestDriftCheckScript_*` / `TestReferenceLock_NoUnacknowledgedDrift` 在**迁移前**
就已经因为自动更新器把 `~/.openagy/bin/agy` 换成 1.5.25 而失败（lock 当时仍 pin
1.5.24）。本次迁移把 lock 推进到 1.5.25 后，这两组用例的语义从「环境漂移」变成
「按新 pin 重新评估」，结论见下一节。
