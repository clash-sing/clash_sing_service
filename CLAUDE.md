# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

桌面平台（Windows / macOS / Linux）的系统服务助手，以系统服务方式托管 sing-box 进程，供 Clash Sing App 通过本地 HTTP API 控制。Go module 名为 `clash_sing_service`（`go.mod`），依赖 [`github.com/kardianos/service`](https://github.com/kardianos/service) 做跨平台系统服务管理。弥补桌面平台没有 Android VPN Service 的能力——App 侧通过安装并调用本 helper，以 LocalSystem 等高权限运行 sing-box。

## 构建与发布

```bash
# 单平台快速构建（开发调试）
go build .

# 静态检查（本仓库没有任何 *_test.go 测试，go vet 是主要的代码验证手段）
go vet ./...

# 全平台交叉编译 + 打包（默认不发布）
# 产物：darwin/linux × amd64/arm64，windows × amd64/arm64/386
./build.sh            # 编译 + 打包
./build.sh release    # 编译 + 打包 + GitHub Release
```

> **两种构建的产物名不同（反直觉，务必留意）**：
> - `go build .`（无 `-o`）的输出名 = **Go module 名**（导入路径最后一段）= `clash_sing_service(.exe)`，仅用于本地调试。Windows 上被 `.gitignore` 的 `*.exe` 规则忽略；**darwin/linux 上裸名 `clash_sing_service` 不在忽略规则内**（`.gitignore` 只忽略 `.build/`、`dist/`、`*.exe` 等），勿误提交。
> - `build.sh` 用 `-o clash_sing_helper(.exe)` 显式指定产出名 `clash_sing_helper(.exe)`，是正式发布名，与 `flutter_sing_box/assets/windows/clash_sing_helper.exe` 的 asset 契约对齐。
> - 两者是同一个程序，名字不同源于 module 名（`clash_sing_service`）与发布产物名（`clash_sing_helper`）相互独立——改 module 名只影响 `go build .` 的产物名，不影响 `build.sh` 发布名；反之亦然。

`build.sh` 关键点：
- 用 `-ldflags "-X 'clash_sing_service/interval.Version=${VERSION}'"` 把版本号注入 `interval.Version`（见 `interval/const.go`）。改版本只需改 `build.sh` 顶部的 `VERSION`，不要手改 `const.go`。
- 发布由 `./build.sh release` **显式触发**（默认 `./build.sh` 只构建不发布）；走 **GitHub**（`gh release create`，仓库 `clash-sing/clash_sing_service`）。前置：本机需安装 `gh` CLI（`winget install --id GitHub.cli` 或 `scoop install gh`）并执行 `gh auth login`——release 段开头有 `command -v gh` 护栏，未装会清晰报错退出。**⚠️ 当前本机尚未安装 `gh`（2026-08-08 验证编译时确认），首次发布前需先补齐。**
- **Windows 打包用 PowerShell `Compress-Archive`（非 `zip`）**：`build.sh` 打包 Windows 产物时调用 `powershell.exe -NoProfile -Command "Compress-Archive -Path '<file>' -DestinationPath '<zip>' -Force -ErrorAction Stop"`，因为 Windows Git Bash 无 `zip` 命令。`-Path` 传单文件即只存 basename（语义等同 `zip -j`，已验证 zip 内仅 `clash_sing_helper.exe`）；`-Force` 覆盖旧 zip，`-ErrorAction Stop` 确保打包失败时 `set -e` 能中止脚本（darwin/linux 仍用 `tar`）。

## 本地调试前置（不做必踩坑）

仓库根目录的 `helper.json` 是**全空模板**（仅供格式参考）。`go build .` 后直接运行任何子命令会在 `mustReadConfig` 处 panic——`CheckAndSet()` 要求 `execute` / `config` 必须是非空**绝对路径**。本地跑之前必须先把填好的 `helper.json` 放到**可执行文件同目录**（`getDir()` 基于 `os.Executable()` 定位，不是工作目录），`port` 留 0 由服务回写。

## Architecture — 双重身份

本程序既是 **CLI 工具**（被 App 调用安装/控制服务），又是**系统服务本体**（被系统服务管理器启动后长驻运行）。`main.go` 用第一个参数分发：

| 入参 | 身份 | 行为 |
|------|------|------|
| `install` / `uninstall` / `start` / `stop` | CLI | 注册/卸载/启停系统服务（install/uninstall/start 需管理员权限） |
| `status` / `version` / `info` | CLI | 只读查询，普通权限 |
| 无参（`run`） | **服务本体** | `srv.Run()` 阻塞，由服务管理器驱动 `Program.Start/Stop` |

> **CLI 行为有三处反直觉的实现，务必留意**：
> - **`version` 不原样打印 `interval.Version`**：它把语义版本按 `.` 拆分，每段两位补零，再前缀一个 `1`，得到**纯数字字符串**（`0.0.5` → `1000005`）。这个格式是 `example/upgrade/` 升级脚本做数值比较的基础——改版本号格式会直接破坏升级判定。
> - **`stop` 不调用服务管理器的 Stop，也不需要管理员权限**：它先 `status()` 判断在运行，再通过 HTTP `POST /shutdown` 让服务**自行关闭**（`interval.ShutdownByAPI()`），规避了 `srv.Stop()` 需要管理员权限的限制。只有 `install`/`uninstall`/`start` 走服务管理器、需要管理员权限。
> - **`install` 是幂等重装**：先无条件 `srv.Uninstall()`（错误被忽略）再 `Install()` + `Start()`——重复 install 等于卸载重装并立即启动。

### 运行时数据流（这是阅读单文件看不出的核心机制）

```
App ──HTTP──▶ helper 服务 (interval.API, 监听 :0 随机端口)
                    │
                    ├─ exec.Cmd 启停 ──▶ sing-box.exe 子进程
                    │
                    └─ 端口回写 helper.json 的 port 字段
```

1. 服务启动时 `API.Start()` 监听 TCP `:0`（**随机端口**），拿到实际端口后写回 `helper.json`。
2. CLI 侧的 `stop` / `status` 通过 `interval.IsRunningByAPI()` / `ShutdownByAPI()` 读 `helper.json` 里的 port，向 `http://127.0.0.1:<port>` 发请求探测/控制 —— 这是 CLI 与正在运行的服务通信的唯一通道。
3. 服务端 HTTP 路由：`/start` `/stop` `/restart` `/status` `/shutdown`（详见 `interval/api.go` 和 README）。`/shutdown` 会先停 sing-box 再停服务自身。
4. sing-box 子进程统一以 `<execute> run -c <config> -D <helper 所在目录>` 启动（见各平台 `newSingboxCMD`）——`-D` 指定 sing-box 工作目录，sing-box 配置里的相对路径资源（rule-set、geosite 等）以此为基准解析，因此这些资源须放在 helper 同目录。

### 源码结构

| 文件 | 职责 |
|------|------|
| `main.go` | CLI 子命令分发 |
| `program.go` | `Program` 实现 `service.Interface`；服务启动时建 API、`SaveConfig` 落地端口 |
| `interval/config.go` | `helper.json` 读写 + 校验（`execute`/`config` 必须绝对路径）；HTTP 探测辅助 |
| `interval/api.go` | HTTP API server，随机端口监听 + 端口回写 |
| `interval/singbox.go` | sing-box 子进程生命周期（start/stop/restart/isRunning） |
| `interval/s_{windows,darwin,linux}.go` | 平台相关：`BuildServiceConfig`（服务注册参数）+ sing-box 进程启停实现 |
| `interval/const.go` | `Version` 变量（构建时注入） |

> ⚠️ 包目录名为 `interval/`，但它其实是内部实现包（包名 `interval`，import 路径 `clash_sing_service/interval`），**不是** Go 的 `internal/`。这是项目既有命名，改动会影响所有 import，保持即可。

## 平台相关注意点

- **Windows sing-box 进程停止**（`s_windows.go`）：启动用 `CREATE_NEW_CONSOLE | HideWindow`；停止优先向子进程发 `CTRL_BREAK_EVENT`（`AttachConsole` + `GenerateConsoleCtrlEvent`），5 秒超时降级为 `taskkill /F /T`。
- **Windows 服务配置**：`StartType=automatic`、`OnFailure=restart`、`RunAs=LocalSystem`、`Interactive=true`。
- **macOS / Linux 服务配置**（与 Windows 不同，跨平台改动时注意）：macOS launchd 用 `RunAtLoad=true`、`UserService=false`；Linux systemd 用 `Restart=always`、`User=root`、`RunAs=root`。两者 `IsAccessDeniedError` 恒返回 `false`（仅 Windows 有意义），sing-box 进程停止统一用 `os.Interrupt` 信号，失败再 `Kill()`。
- **运行时日志**（写入可执行文件同目录，调试必看）：`.helper.log`（CLI / 服务自身日志——`program.go` 的 `initLogger` 把 stdout/stderr/log 全部重定向到此文件）、`.helper-sing-box.log`（sing-box 子进程的 stdout/stderr，由 `singbox.go` 捕获）。
- `IsAccessDeniedError` 用于 `status` 命令把"非管理员查询被拒"解释为 `stopped`，避免误报。

## 配置文件 helper.json

由 App 在调用 `install` 前生成在本程序同目录。字段：`helperName` / `helperDisplayName` / `helperDescription` / `execute`(sing-box 绝对路径) / `config`(sing-box 配置绝对路径) / `port`(运行时由服务回写，只读)。校验逻辑见 `interval/config.go` 的 `CheckAndSet()`。

## 自升级 (example/upgrade/)

`example/upgrade/` 是一套**与本 helper 配合的 Node.js 升级脚本**（`test.js`，依赖 `sudo-prompt`），演示 App 侧如何在不内置提权的情况下升级 helper 二进制：

1. 分别对当前 clash_sing_helper（`clash_sing_helper.exe`）和最新版（`latest/clash_sing_helper.exe`）调用 `version`，按上面提到的**纯数字格式做数值比较**，新版本号数值更大才继续。
2. 若当前服务 `status` 为 `running`，先 `uninstall`（停掉旧服务、解除二进制文件占用）。
3. 复制 `latest/clash_sing_helper` 覆盖当前 clash_sing_helper（Windows 用 `cmd /c copy /Y`，Unix 用 `cp -f`，Unix 还需先 `chmod +x`）。
4. 对新文件执行 `install`；最后用提权工具（`sudo-prompt`）跑整条拼接命令（Windows 用 `powershell -NoProfile`，Unix 用 `sh -c`）。

> 升级链即：`version` 数值比对 → 必要时 `uninstall` → 覆盖二进制 → `install`。因此**改 `version` 输出格式或 CLI 子命令名会同时破坏这条链**。

## 命名约定（勿再改）

工程曾由 `windows_helper_service` 改名为 `clash_sing_service`，以下已全部同步完成：代码层（module 名 / import 路径 / 产物名 / 文档）、工程目录名、代码库（已迁移至 GitHub `clash-sing/clash_sing_service`，非原 GitLab `fff_helper_service`）、`build.sh` 发布流程（已从 `glab release create` 迁至 `gh release create`，README 链接同步改为 GitHub）、GitNexus 索引（按新 module 名重建）。

> 命名决策：module 名 / 工程名 = `clash_sing_service`；发布产物名 = `clash_sing_helper.exe`（对齐 `flutter_sing_box/assets/windows/clash_sing_helper.exe`，省去手工改名）；运行时 Windows 服务名 = `clash_sing_service`（不变，由 App 填 `helper.json` 的 `helperName`，源码 `config.HelperName` 动态读取）。

<!-- gitnexus:start -->
# GitNexus — Code Intelligence

This project is indexed by GitNexus as **clash_sing_service** (227 symbols, 484 relationships, 20 execution flows). Use the GitNexus MCP tools to understand code, assess impact, and navigate safely.

> Index stale? Run `node .gitnexus/run.cjs analyze` from the project root — it auto-selects an available runner. No `.gitnexus/run.cjs` yet? `npx gitnexus analyze` (npm 11 crash → `npm i -g gitnexus`; #1939).

## Always Do

- **MUST run impact analysis before editing any symbol.** Before modifying a function, class, or method, run `impact({target: "symbolName", direction: "upstream"})` and report the blast radius (direct callers, affected processes, risk level) to the user.
- **MUST run `detect_changes()` before committing** to verify your changes only affect expected symbols and execution flows. For regression review, compare against the default branch: `detect_changes({scope: "compare", base_ref: "main"})`.
- **MUST warn the user** if impact analysis returns HIGH or CRITICAL risk before proceeding with edits.
- When exploring unfamiliar code, use `query({search_query: "concept"})` to find execution flows instead of grepping. It returns process-grouped results ranked by relevance.
- When you need full context on a specific symbol — callers, callees, which execution flows it participates in — use `context({name: "symbolName"})`.
- For security review, `explain({target: "fileOrSymbol"})` lists taint findings (source→sink flows; needs `analyze --pdg`).

## Never Do

- NEVER edit a function, class, or method without first running `impact` on it.
- NEVER ignore HIGH or CRITICAL risk warnings from impact analysis.
- NEVER rename symbols with find-and-replace — use `rename` which understands the call graph.
- NEVER commit changes without running `detect_changes()` to check affected scope.

## Resources

| Resource | Use for |
|----------|---------|
| `gitnexus://repo/clash_sing_service/context` | Codebase overview, check index freshness |
| `gitnexus://repo/clash_sing_service/clusters` | All functional areas |
| `gitnexus://repo/clash_sing_service/processes` | All execution flows |
| `gitnexus://repo/clash_sing_service/process/{name}` | Step-by-step execution trace |

## CLI

| Task | Read this skill file |
|------|---------------------|
| Understand architecture / "How does X work?" | `.claude/skills/gitnexus/gitnexus-exploring/SKILL.md` |
| Blast radius / "What breaks if I change X?" | `.claude/skills/gitnexus/gitnexus-impact-analysis/SKILL.md` |
| Trace bugs / "Why is X failing?" | `.claude/skills/gitnexus/gitnexus-debugging/SKILL.md` |
| Rename / extract / split / refactor | `.claude/skills/gitnexus/gitnexus-refactoring/SKILL.md` |
| Tools, resources, schema reference | `.claude/skills/gitnexus/gitnexus-guide/SKILL.md` |
| Index, status, clean, wiki CLI commands | `.claude/skills/gitnexus/gitnexus-cli/SKILL.md` |

<!-- gitnexus:end -->
