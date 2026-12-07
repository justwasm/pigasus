# Trace 辅助诊断：画面之外的 TUI 对齐

`tuialign` 的主断言仍是场景行为和渲染单元格；trace 是按需启用的诊断证据，
不新增 DSL、不改变默认报告，也不做整份日志的字节相等比较。

## 什么时候值得采集

- 画面显示了选区，但复制没发生：按键是否送达？应用是否输出 OSC 52？
- 鼠标、粘贴或增强键盘协议在普通模式与 workbench 之间不同。
- 颜色、光标或鼠标模式的差异可能来自终端控制序列，而不是可见文字。

`capture-pane -e -p` 留下的是 tmux 的屏幕状态及样式，不是原始 I/O；OSC 52 等
不形成可见单元格的控制序列需要另一层证据。当前 pigasus 使用的 Bubble Tea
支持 `TEA_TRACE`，把输入及 renderer 输出记为带转义的日志。它不是操作系统级
键盘记录器，也不是独立于应用的完整 PTY 抓包；日志格式属于依赖实现细节。

## 最短路径：真实终端复现

在仓库根目录执行（macOS / Linux 的 POSIX shell）：

```sh
make build
umask 077
mkdir -p scratch/tuialign-traces
trace_dir=$(mktemp -d "$PWD/scratch/tuialign-traces/run.XXXXXX")
TEA_TRACE="$trace_dir/plain.trace" "$PWD/bin/pigasus"
TEA_TRACE="$trace_dir/workbench.trace" "$PWD/bin/pigasus" terminal --workbench
printf 'Private traces: %s\n' "$trace_dir"
```

每次只使用空会话和无敏感信息的短文，例如 `hello-copy-test`。分别记录：
输入短文、拖出选区、释放鼠标、按一次待测快捷键、退出。不要混用多个复制键，
否则无法知道究竟是哪一次触发了剪切板。记录 OS、终端及版本、二进制路径和版本、
窗口尺寸、`TERM` / `TERM_PROGRAM`、是否经过 tmux / SSH，以及每步操作的时间。

这是验证**物理按键是否送达**的路径。若直接终端和 tmux 内结果不同，分别采集，
不要把 tmux 内注入的按键当作桌面终端转发了物理快捷键的证明。

## 配合现有 tuialign：只给 pigasus 加启动包装

只有需要复跑 `.align` 场景时才用这一段。不直接设置一个全局 `TEA_TRACE`：
那可能让多个进程共写文件，而且不能假设官方 agy 支持该变量。
现有 `PIGASUS_BIN` 已可指向一个转发全部参数的可执行包装脚本，无需修改 harness。

在仓库根目录的同一个 shell 中执行：

```sh
make build
umask 077
mkdir -p scratch/tuialign-traces
trace_dir=$(mktemp -d "$PWD/scratch/tuialign-traces/run.XXXXXX")
ln -s "$PWD/bin/pigasus" "$trace_dir/pigasus-bin"
cat > "$trace_dir/pigasus-traced" <<'EOF'
#!/bin/sh
umask 077
trace_dir=$(CDPATH= cd -P "$(dirname "$0")" && pwd) || exit 1
export TEA_TRACE="$trace_dir/pigasus.$$.trace"
exec "$trace_dir/pigasus-bin" "$@"
EOF
chmod 700 "$trace_dir/pigasus-traced"
PIGASUS_BIN="$trace_dir/pigasus-traced" ./scripts/tui-align.sh run \
  devutils/tuialign/scenarios/16_empty_prompt_and_whitespace.align
printf 'Private traces: %s\n' "$trace_dir"
```

包装只影响 pigasus，保留 tuialign 原有参数、mock 后端和参考侧启动方式；
每个进程用不同文件名，trace 保存在测试临时工作区之外。不要同时设置
`FORCE_BUILD=1`，因为顶层脚本会把 `PIGASUS_BIN` 路径作为构建输出。

此场景用 `send-keys`，所以证明的是 **tmux → 应用** 的输入路径，而不是物理
⌘C、Super 或桌面剪切板快捷键能穿过用户终端。场景输出的步骤标签与 trace
时间可人工对照；需要精确定位时缩短到一个操作，不另造自动时间线系统。

参考侧记为「未采集」，不能称为「无协议输出」或「不支持该协议」。若确实需要
双侧原始 I/O，另行选择并验证独立 PTY 记录方式；不要凭变量名假定 agy 会产生日志。

## 如何读证据

使用普通文本编辑器，或只打印转义后的相关行，不把日志当原始终端输出重放：

```sh
# %q 日志中的 ESC 通常显示为字面的 \x1b。
# 行可能含大量屏幕内容；先在本地检查，分享前截取并脱敏。
grep -n -E 'input:|output:' "$trace_dir"/*.trace
```

| 证据 | 可以得出的结论 | 不能得出的结论 |
|---|---|---|
| 输入 `\x03` | 应用输入层收到 Ctrl+C 字节 | 用户按了哪个物理键、谁映射了它 |
| 输入 CSI-u（例如 `\x1b[99;5u`） | 收到增强键盘编码，需要按协议解码修饰键 | 所有终端都支持或会转发这个组合 |
| SGR 鼠标输入 | 收到坐标及鼠标事件 | 选区一定正确，仍需渲染反白断言 |
| 输出 `\x1b]52;...` | 应用输出了 OSC 52 剪切板请求 | 终端接受了请求，或系统剪切板已更新 |
| 可见 `Copied N characters` | 渲染了复制反馈 | 桌面剪切板写入成功 |
| 对照操作时间，日志没有对应按键输入 | 在该采集窗口未看到按键送达 | 已证明具体是哪个系统组件拦截 |

比较具体协议事件是否存在、参数是否一致、先后顺序是否合理即可。
不要比较日志全文：时间戳、renderer 差分、输入分块和终端能力响应可能不同。
复制的闭环仍需单独检查剪切板内容，不能只看 toast 或 OSC 52。

## 跨平台与保密边界

- Linux 的 Ctrl+Shift+C、macOS 的 ⌘C 可能由终端自身处理；应用只处理实际收到的事件，
  不按 OS 猜测转发能力。Linux 桌面剪切板工具、SSH、tmux 的 OSC 52 策略各自验证。
- 上述命令依赖 POSIX shell；不是 Windows 原生控制台的验证记录。跨编译也不证明
  实际桌面剪切板、窗口 resize 或终端协议可用。
- `TEA_TRACE` 是追加写入；目录不可写或变量未传入时可能没有文件，先确认文件非空，
  不把「没有采集成功」解释成「没有输入」。
- trace 可包含提示词、账户信息、屏幕内容和 base64 剪切板载荷；`umask 077` 只限制
  新建文件权限，不是脱敏。不要提交原始 trace，也不要自动嵌入 HTML / CI 报告。
  保存必要的脱敏片段与复现步骤后，按需删除本地采集目录。

## 历史依据与集成门槛

2026-12 的 Apple Terminal 复制排查实际用过这项技术：普通模式和 workbench
都没有收到对应的物理 ⌘C 输入，但 Ctrl+C 送达并触发复制；因此没有把增加应用内
Super/Meta 分支当作终端转发修复。当前仓库历史搜索还命中了旧 RE 文档里的
二进制字符串 `TEA_TRACE`，这只是字符串提取结果，不是早期 tuialign 已用它做对齐的证据。

先用本手册和启动包装。如果反复需要自动采集，再考虑一个可选 trace 目录参数，
只解决独立文件、失败时保留路径及敏感信息边界；默认流程和可见单元格断言不变。
