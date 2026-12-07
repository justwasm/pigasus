# Reverse-Engineering SOP: Extraction, Distribution & Baseline Alignment

> **标准化逆向工程提取作业规程 (SOP)**
> 本文规范了 OpenAGY (`pigasus`) 针对 Google Antigravity 上游三大核心组件的一手资产提取、网络在线包抓取、跨平台分发与可重现性 (Reproducibility) 验证流程。

---

## 1. 上游三大核心组件概览与官方在线分发端点

为了摆脱对宿主机本地安装环境的强依赖并确保**全局可重现性 (Reproducibility)**，工程支持直接从 Google 官方分发端点在线抓取最新二进制安装包：

| 目标组件 | 官方在线更新/抓取端点 | 默认提取目标目录 | 承载的关键一手契约 |
|---|---|---|---|
| **`agy` (CLI)** | `https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/{os}_{arch}.json`<br>（下载 GCS `cli_{os}_{arch}.tar.gz` 并比对 SHA-512） | `out/extracted-<version>/` | pclntab 符号、Prompt 模板、内置 Skill、Web 控制台前端资源、Cortex / RemoteAgent Protobuf 描述符 |
| **`language_server` (App/Hub)** | App 自带 `app-update.yml` 声明的 Hub 更新源：`https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-{arm64\|x64}-mac.yml`；请求头 `x-app-version: 0.0.0` 获取完整 URL、大小与 SHA-512。独立 IDE 更新源不是 App 的分发源。 | `out/ide-language-server-<version>/`<br>(活动软链接 `out/ide-language-server`) | pclntab 符号、App 内嵌资源、LanguageServerService Protobuf 描述符集 (`.protoset`)、Electron 运行时 JS、App 身份及更新配置 |
| **`localharness` (SDK)** | PyPI 官方发布 JSON API：`https://pypi.org/pypi/google-antigravity/json`<br>（直接获取多平台 wheel 下载 URL 并比对 SHA-256） | `out/localharness-<version>/`<br>(软链接 `out/localharness`) | 本地测试/执行 Harness 符号、GenAI 与 Localharness 交互 Protobuf 协议 (`*.proto`) |

---

## 2. 干净提交准则 (Anti-Bloat Standards)

所有逆向提取工作**严格遵循 1.5.13 资产规范**：

### ✅ 允许跟踪的核心契约
1. `seeds/` (`seeds.txt`, `funcs.txt`): 函数符号映射与 pclntab 入口表；
2. `embed/` / `embed-fs/`: `//go:embed` 解包的系统提示词、内置技能、插件配置；
3. `protos/`: 二进制 `FileDescriptorSet` (`.protoset`) 及渲染出的 Protobuf 结构文本；
4. `web-assets/` / `ide-js/`: 解压自 ZIP 或 `app.asar` 的纯前端与运行时脚本（排除了 `node_modules`）；
5. `identity.txt` / `stamp.txt`: SHA-256 指纹、文件字节数、编译 CL 时间戳。

### ❌ 严禁提交的临时产物
1. Ghidra 项目数据库 (`proj/`, `proj-*/`, `*.gpr`, `*.rep`)；
2. 批量反编译生成的数千个 `decompile-*.md` 或 `.c` 伪代码文本；
3. Python 字节码缓存 (`__pycache__/`, `*.pyc`)；
4. 抓取的原始大包与本地缓存文件（统一落入受 `.gitignore` 保护的 `.cache/upstream/` 与 `/bin/`）。

---

## 3. 一键工具链与 Makefile Targets

工程提供了标准化的 Makefile Target 与自动化工具：

| Makefile 目标 | 对应底层脚本 | 作用说明 |
|---|---|---|
| `make fetch-upstream` | `scripts/re/fetch_binaries.py --target all` | 从官方更新服务并发抓取三大组件的最新二进制，缓存至 `.cache/upstream/` |
| `make fetch-changelog` | `scripts/re/fetch_changelog.py` | 从官方 GitHub `CHANGELOG.md` 抓取最新（或 `--version` 指定）版本变更条目至 `internal/cli/testdata/changelog_upstream_<version>.md` |
| `make extract-agy` | `scripts/re/extract_agy.py` | 提取 `agy` CLI 资产至 `out/extracted-<version>` |
| `make extract-ls` | `scripts/re/extract_ls.py` | 提取 IDE language_server 资产至 `out/ide-language-server-<version>` |
| `make extract-localharness` | `scripts/re/extract_localharness.py` | 从 PyPI 快速下载 wheel 并提取符号及重构 `.proto` 至 `out/localharness-<version>` |
| `make extract-all` | `scripts/re/extract_all.py` | 串行执行全量提取任务 |
| `make check-reproducibility` | `scripts/re/verify_reproducibility.py` | **验证 100% 可重现性**：独立二次提取并进行字节级一致性断言 |

---

## 4. 跨平台抓取与独立工具 (`scripts/re/fetch_binaries.py`)

macOS App 下载和提取使用架构专属 Hub manifest；当前 Windows App 下载未实现，Linux 使用独立 Hub language_server 分发路径：

```bash
# 抓取 Linux x86_64 版的 agy CLI
python3 scripts/re/fetch_binaries.py --target agy --os linux --arch amd64

# 抓取 Linux aarch64 版的 localharness wheel
python3 scripts/re/fetch_binaries.py --target localharness --os linux --arch arm64

# 抓取指定版本 (例如 1.5.13 / 0.1.23)
python3 scripts/re/fetch_binaries.py --target all --version 1.5.13
```

所有抓取产物按对应官方元数据校验（CLI SHA-512、App SHA-512/大小、PyPI SHA-256），缓存于 `.cache/upstream/`。macOS App 使用架构专属 Hub manifest；指定版本不匹配时失败，不能将独立 IDE 包冒标为 Hub App 版本。

---

## 5. 可重现性验证机制 (Reproducibility Verification)

运行以下命令可自动验证当前提取流程的确定性与一致性：

```bash
make check-reproducibility
```

该测试将：
1. **`agy` 校验**：在独立沙箱临时目录中重新解构 `agy`，比对文件与 `out/extracted-1.5.22` 的 SHA-256，断言 0 差异；
2. **`language_server` 校验**：读取活动软链接 `out/ide-language-server`（当前 `2.38.0`），核验安装 App 版本一致后独立重新提取，比较 `seeds`、`embed-fs`、`protos`、`ide-js`、`app-metadata`。空目录或只有被忽略元数据的目录不能通过。描述符提取器位于 `scripts/re/extract_ls_protoset.py`，不再依赖会被淘汰的 `out/` 脚本；必需描述符缺失或提取失败直接报错，不更新活动链接。
3. **`localharness` 校验**：进行两次独立解包并比对 Run A 与 Run B，同时与 `out/localharness-0.1.24` 黄金基线逐字节比对，断言 8 个 `.proto` 文件与函数符号表完全重现。

### App 描述符的两种用途

- `protos/language_server.protoset`：`extract_ls_protoset.py` 恢复的原始 Go binary 描述符，保留内部 `.proto2.*` options，仅作协议证据。
- `protos/frontend.protoset`：`extract_ls_frontend.py` 从 binary 内嵌 web bundle 恢复并重建依赖；运行时 `lsproto/descriptor/language_server.protoset` 使用这一份，不能直接复制 raw set。
- App 2.38.0 frontend 缺失 4 个被引用类型；提取器明确记录这一已知集合并拒绝新增未知缺口，不以空输出或 clone frontend 兜底。

---

## 6. 上游版本漂移感知与巡检 SOP (`scripts/re/drift_check.sh`)

当上游发布新版本（或本地升级 Antigravity 二进制）时，必须执行自动化版本漂移巡检与契约差异比对：

```bash
# 运行标准漂移巡检并自动更新契约报告
make drift-check
# 或直接指定候选二进制与输出
./scripts/re/drift_check.sh --binary /path/to/new-agy --report-json out/drift.json
```

### 巡检与比对流水线包括：
1. **AST 与符号差异自动化分析**：
   - 通过 `rea-go-seeds` 与 Go AST 提取新版本 pclntab 函数符号与源码声明；
   - 细粒度比对 `cortex`、`remote_agent_proxy`、`tools_pb`、`subagent_swarm` 等核心子系统符号增删；
2. **Schema & Flag 漂移报警**：
   - **CLI Flags**：自动比对上游命令行 Flag 与 `internal/cli/parser.go` / `internal/core/cliflags`；
   - **Slash Commands**：比对上游斜杠命令目录与 `internal/ui/slashcommands/commands.go`；
   - **Tool Schemas 深度比对**：比对模型工具定义（`internal/app/tools/surface/model_tools_1.5.14.json` 及 `Swarm` 工具），检测新增工具、新增必填参数（CRITICAL 破坏性变更）、新增可选参数（WARNING）以及字段类型/枚举变更；
3. **自动同步契约文档**：
   - 自动格式化 Markdown 报告并幂等更新 [`docs/guide/reference-drift.md`](reference-drift.md)；
4. **金丝雀模拟与 CI 防御**：
   - 支持 `--simulate-canary` 注入模拟破坏性变更用于 SOP 测试；
   - 支持 `--fail-on-drift` 在发现未对齐的 CRITICAL 漂移时以非零状态码退出，作为 CI 门禁。

---

## 7. 上游 Changelog 获取与逐条功能对齐 SOP

`agy changelog` **不是内嵌常量**：它从官方 GitHub 仓库抓取 `CHANGELOG.md`，缓存到 `~/.gemini/antigravity-cli/cache/CHANGELOG.md`，再按自己的格式重渲染。**输出取决于缓存状态**（2026-11-28 于 1.5.19 实测）：缓存已热时打印完整 feed，含二进制自身的 `1.5.19:` 节（277,620 B / 1,430 行）；全新 `$HOME` 冷抓取时会丢掉最新一节，停在 `1.5.18:`（275,201 B / 1,416 行）。把热缓存文件拷进 throwaway `$HOME` 可逐字节复现热态输出，故差异来自缓存而非网络。因此抓取基线必须**预热缓存**，否则会误把冷态路径当成「恒定滞后一版」的规则（本仓库早前正是如此记录，已在 `docs/guide/reference-drift.md` 更正）。当前版本自身的完整发布说明另行发布在官方 GitHub 仓库的 `CHANGELOG.md` 中，故每次版本对齐必须同时维护两份 Changelog 契约：

1. **二进制内置 Feed（`internal/cli/testdata/changelog_reference.txt`）**：
   - 预热缓存后运行 `agy changelog > internal/cli/testdata/changelog_reference.txt`（缓存未预热会少掉最新一节）；
   - 同步更新 `internal/cli/changelog_data_test.go` 中的 5 个校验常量（字节数、行数、节数、bullet 数、SHA-256）及 `internal/infra/referencedrift/reference.lock.json`。
2. **官方发布说明（`internal/cli/testdata/changelog_upstream_<version>.md`）**：
   - 运行 `make fetch-changelog`（或 `python3 scripts/re/fetch_changelog.py --version <version>`），从 `https://raw.githubusercontent.com/google-antigravity/antigravity-cli/main/CHANGELOG.md` 抽取目标版本小节；
   - 将该文件中的每一条 bullet 作为**逐条功能对齐清单**，结合 `seeds/funcs.txt` 符号 diff 与 `embed/` / `protos/` / `web-assets/` 差异逐项实现并补充回归测试。
