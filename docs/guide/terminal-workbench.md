# Pigasus terminal 原生工作台计划

## 定位与边界
- 不增加并列 subcommand；`pigasus` 保持单会话，`pigasus terminal` 演进为 agent-first 工作台。
- 单宿主、多独立 engine；切换只改变焦点，不取消或重建会话。Shell 使用 PTY，agent 不嵌套子进程 TUI。
- 主 TUI 原先的异步消息直接依赖 `*tea.Program`，无法多实例；已改为可注入的发送 seam，agent 标签直接宿主真实 TUI 的 `RootModel`，不再另写一套会话 UI。
- UI 不导入入口宿主；不改工作树已有的 convstore / remotecontrol 修改。

## 当前实现（已落地）

- 标签栏由 `terminalapp.Model` 绘制，`terminalpanel` 以 `HostChrome` 只渲染正文；`terminalpanel.RenderChrome` 是唯一一份标签栏实现，PTY 标签与 agent 标签共用。
- agent 标签的内容是 `internal/tui` 的真实 `RootModel`（`tui.NewEmbeddedModel` 构造），复用其界面与按键，不再是自绘的日志/回复文本；这不代表跨标签权限、生命周期或真实 provider 已完成全部验收。
- 进程内多实例：插件 watcher 改为引用计数持有（关闭一个标签不会清空其它标签仍在用的 watcher）。
- 入口仍是 `pigasus terminal --workbench`；`Alt+A` 新开 agent 标签，`Alt+N` 新开 shell 标签，`Alt+←/→`/`Alt+1..9` 切换，`Alt+W` 关闭。
- 已删除 `internal/ui/agentworkbench`（自绘标签行与最小 turn 模型），避免与上面的实现并存。

## Live 语音诊断

- `/wire on` 中的 `Tx Wire` / `Rx Wire` 来自模型 turn 与文本 chunk 计数，不是音频设备流量。当前 `Tx Wire` 不累计请求字节，`0 B` 不能作为麦克风或 speaker 故障的依据。
- `Voice Tx` / `Voice Rx` 才是当前 Live 会话发送/接收的音频块与字节；`txt` 是收到的语音转写片段。收到音频不等于扬声器已出声，仍需分别验证播放端与实际听感。
- Live 会话由 `voicebridge.Model` 持有；HUD、composer 输入与 thinker 回传读取同一个当前会话，不维护另一份可失同步的引用。

## P0：本轮原生纵向切片
通过 `terminal --workbench` 显式启用，保留现有默认行为。
- 复用已有 prompt、工具、权限、sandbox、subagent 组装，提供无 HTTP 监听的嵌入式会话。
- 原生 agent 标签和辅助 shell 标签；每标签独立草稿、记录、engine、运行上下文。
- 异步事件按标签与轮次路由，后台继续收取；状态显示完成、错误、等待交互。
- 权限 ASK 经过交互宿主；无宿主时拒绝。审批仅答复所属标签。
- 首版不声称拥有主 TUI 完整体验，不声称已经支持历史恢复 / 耐久化。

## P1：耐久化与 UI 收敛（待实现）

按以下顺序推进；每项独立验收，不把标签栏等同于完整多会话生命周期。

| 顺序 | 工作与归属 | 进入下一项的验收门槛 |
|---|---|---|
| P1.1 | App 层提取共享会话控制器，统一 engine、trajectory、interaction、通知与写入生命周期；入口负责依赖组装，UI 只发操作和收事件 | 单会话与双会话都经过同一控制器；会话和轮次身份显式传递；切换不触发重建；关闭不影响别的会话；无 UI → 入口宿主反向依赖 |
| P1.2 | 接入完整 convstore trajectory 和串行写入，支持新建、历史恢复与跨入口继续 | 含工具调用/结果、审批、取消与 checkpoint 的记录可恢复；退出重进不丢已确认记录；写入失败必须可见；拒绝以渲染文字拼接代替 trajectory |
| P1.3 | 按会话接入后台 task / subagent 事件与通知收件箱，区分可见 turn 完成和后台活动结束 | 切到 B 后 A 的任务继续；通知只投递 A；等待审批可定位；重复/迟到事件不重复 follow-up；关闭 A 只回收 A 的任务和子代理 |
| P1.4 | 主 TUI 的异步发送改为可注入、带会话身份的接口，逐步复用 composer、transcript、toolsteps、模型选择器 | 不再依赖全局当前会话归属；草稿、滚动、选择、审批独立；所有交互宣称有实际渲染断言，覆盖中文、窄窗口和粘贴 |

P0 已有运行中关闭确认和取消时保留部分输出；P1 的目标是把这些行为收敛到共享、可恢复的生命周期，而不是重复实现第二套。

## P2：默认工作台
- 对齐现有 shell IPC/MCP、复制、菜单、鼠标和快捷键能力。
- 增加重命名、活动导航、审批聚合、多工作区。
- 耐久化、恢复与回收验收通过后，`terminal` 默认进入工作台，并保留纯 shell 兼容路径。
- 默认切换前还需：真实已授权 provider 的双会话端到端验证；hooks 与权限/沙箱门禁对齐；shell IPC/MCP 兼容检查；明确升级说明和旧入口兼容测试。未通过前继续要求 `--workbench`。

## 不变量与验收
- 标签身份不复用；迟到事件不复活关闭标签，也不污染下一轮。
- 焦点切换不触发 cancel / Close / reset。
- 不放松权限、trust、sandbox、凭据要求；不伪造真实模型响应。
- A/B 并发、后台完成、独立草稿与审批必须有实际渲染断言。
- Esc 仅取消当前 agent；shell Esc 透传；关闭 / 退出释放资源。
- 取消不代表引擎已退出：新轮次等待旧事件流关闭后才能使用同一个 engine；等待期间其他标签仍可操作。关闭标签或宿主则终止该等待。
- 关闭标签从资源所有权列表移除；迟到创建结果必须释放，迟到输出与审批不得复活会话。
- 验证中文、窄窗口和终端控制序列净化。
- 运行受影响包测试、race、架构检查与构建；区分 mock 自动化和真实 provider 验证。

## 状态
P0 原生预览已实现。工作台退出时会在 `OPENAGY_CONFIG_HOME/workbench/`（默认 `~/.openagy/workbench/`）按 workspace 保存标签顺序、焦点、agent conversation ID，以及每个 shell 最近 64 KiB 的输出；下次启动会重建 agent TUI、重启 shell 并重放保存的输出。PTY 进程与 shell 内存状态不会跨进程恢复。P1/P2 的完整生命周期与默认入口验收仍未完成。

## P0 使用与限制

```sh
pigasus terminal --workbench
pigasus terminal --workbench --model <已配置模型> -C <工作目录>
```

| 操作 | 快捷键 |
|---|---|
| 打开 terminal 菜单 | F10 或点击顶部 Menu；Alt+M 留给 agent 的消息发送操作 |
| 新建原生 agent / 辅助 shell | Alt+A / Alt+N |
| 切换标签 | Alt+1..9、Alt+左右、Alt+[ / Alt+] |
| 关闭 / 退出 | Alt+W / Alt+Q；运行中 agent 需要确认 |
| 取消当前 agent / shell Esc | Esc；shell 中原样透传 |
| 回看输出 / 审批和问题详情 | PgUp / PgDn；请求详情独立于记录滚动 |
| 权限 / 问题 | 使用主 TUI 的审批和选项/自填表单；Esc 取消当前交互 |

实现边界：
- 启动时恢复上次保存的标签和 agent conversation；shell 从持久化输出快照重建画面，但 shell 进程、滚动位置和未写入历史文件的交互状态不会恢复。
- 目前所有标签共用启动工作区及模型；agent 正文复用主 TUI，而不是此前的精简会话 UI。
- shell IPC/MCP、鼠标操作及完整复制/菜单体验未对齐。普通 `terminal` 和 `terminal mcp` 保持原有通路。
- 后台 turn 会持续运行；shell task、schedule 的通知按创建时捕获的 task registry 投递，subagent 消息投递所属 root 的 inbox。受控 engine 回归覆盖通知触发 follow-up 后的双标签实际渲染；这不代表真实 provider 或完整耐久化生命周期已经验收。
- 检测到 hooks 条目或加载问题时，预览入口拒绝启动，提示使用普通主 TUI；不允许为了预览静默跳过用户或组织 hooks。
- 使用现有 provider dispatch，不对未配置模型静默退回 mock；真实凭据和 provider 端到端运行尚未验证。
- session factory 只进行一次 MCP 全局初始化，避免新建标签替换已有连接池。多工作区 MCP 隔离属于后续工作。

## Composer 选区与复制

- 鼠标按下、拖动和释放只调整 composer 选区，不写剪切板；与正文选区释放即复制的行为不同。
- composer 有选区时，`Ctrl+C` 按下优先于 Vim 和退出处理，复制而不修改输入；普通模式和 workbench 共用这一规则。按键释放不能被宿主改成按下，也不能再次复制。
- 在 composer 有选区时按 `Ctrl+C`，普通模式与 workbench 都在底部左侧短暂显示 `Copied N characters`，随后恢复原状态行；`N` 按 Unicode 码点计数，鼠标选中和按键释放不显示复制提示。
- Apple Terminal 的本地实测中，两种模式的 ⌘C 均没有对应 PTY 输入，Ctrl+C 则触发复制；本轮不再为这个问题额外扩展 Super/Meta+C 的根模型拦截。composer 原有的 Super 快捷键保留，但不代表物理 ⌘C 会被终端转发。
- workbench 保留子模型的键盘协议设置，不单独强制 `ReportAllKeysAsEscapeCodes` / `ReportAssociatedText`；两种模式使用相同的键盘协议请求。
- 测试分别覆盖原始 SGR 鼠标输入、CSI-u `Ctrl+C` 解码、真实 composer 的反白选区、平台剪切板写入 seam，以及外层 renderer 实际输出的 OSC 52。注入 CSI-u 字节的通过不等于物理 ⌘C 已由用户的终端转发。
- Linux 等平台也以实际送达的 `Ctrl+C` 为应用内选区复制路径，不按 OS 名称猜测 Super/Meta 的语义；桌面剪切板工具是否可用、OSC 52 是否被终端接受，仍需在目标环境单独验证。
- 如果外层终端将 ⌘C 保留为自身的 Copy 操作，没有向 PTY 发送按键，进程内快捷键处理无法检测到这次按下。此时需要确认具体终端及其快捷键转发设置，不能通过选中即复制假装修复。
- 复测时使用刚构建的 `./bin/pigasus terminal --workbench`；`make build` 不会更新 `PATH` 中另一个已安装的 pigasus。可用 `command -v pigasus` 和 `go version -m <binary>` 检查实际运行版本。
- 尚未定位的物理按键问题可用 `TEA_TRACE="$PWD/workbench-copy.trace" ./bin/pigasus terminal --workbench` 采集终端原始输入/输出。只在空会话输入无敏感信息的短文、选中、按 ⌘C 后退出；trace 包含输入和屏幕内容，不应直接分享已有私密会话的全量记录。

## OSC 7501 状态 indicator

工作台自己的顶部标签栏显示会话状态，不依赖外层 macOS Terminal 等终端实现 OSC 7501：

| 状态 | 标签后缀 |
|---|---|
| working | `◌` |
| blocked（审批、问题或认证） | `!` |
| done | `•` |
| error | `×`（右侧另外的 `×` 是关闭按钮） |
| idle / clear | 无状态后缀 |

PTY 标签从子进程实际输出的 OSC 7501 报告更新；普通 shell 命令不会自动获得 agent 状态。
支持查询 `OSC 7501 ; ?`（BEL 或 ST 结尾）通过已有非阻塞 PTY 写队列回复 `OSC 7501 ; ? ST`，不必强制开启客户端报告。
原生 agent 标签通过 `ProgramStatus()` 直接读取真实 RootModel 状态，后台标签不需要渲染正文即可更新；当前 agent 的报告也传给外层 Bubble Tea renderer。
`AGY_CLI_OSC7501=off` 关闭 agent 的状态报告；不改变 shell 子进程自己选择输出的报告。

## 验证记录

`internal/ui/terminalapp`、`internal/ui/views/terminalpanel`、`internal/tui`、`internal/features/plugins/core` 与 `cmd/pigasus` 的包测试、架构检查与构建均在隔离工作树中运行，只叠加本次改动，不回退共享工作树。浏览器/真实 provider 的双会话端到端验证仍属 P2 门槛，尚未完成。

### 本轮回归

- 修饰键确认必须保持修饰信息；Ctrl/Alt/Shift/Super 组合不可被当作普通 y/n。
- 审批和问题中的长文本按终端列宽换行，可用 PgUp/PgDn 阅读完整详情；翻页不答复请求，不改变记录滚动。
- 双 native engine 集成使用受控 backend，验证后台继续、完成标记及记录隔离；不调用真实 provider。

没有真实 provider 调用验收；不要把受控 backend 的通过解释为账号、配额、网络和外部工具集成均已验证。
