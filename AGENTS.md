# AGENTS.md

This file provides guidance to AI coding agents (e.g. Claude Code) when working with code in this repository.

## Project Overview

桌面平台（Windows / macOS / Linux）的系统服务助手，以系统服务方式托管 sing-box 进程，供 Clash Sing App 通过本地 HTTP API 控制。Go module 名为 `clash_sing_service`（`go.mod`），依赖 [`github.com/kardianos/service`](https://github.com/kardianos/service) 做跨平台系统服务管理。弥补桌面平台没有 Android VPN Service 的能力——App 侧通过安装并调用本 helper，以 LocalSystem 等高权限运行 sing-box。

本仓库的代码注释与文档里写的 issue 编号（#17、#18、#19、#21、#22 等）指 [clash-sing/clash_sing_app](https://github.com/clash-sing/clash_sing_app/issues) 的 issue，不是本仓库的。

## 构建与发布

```bash
# 单平台快速构建（开发调试）
go build .

# 静态检查
go vet ./...

# 单元测试（s_windows_test.go 是 #17/#18/#19 回归；它和 deployment_windows_test.go、
# programdata_windows_test.go、service_windows_test.go、e2e_slownet_test.go 带 //go:build windows
# 标签，只能在 Windows 上跑；configcheck_test.go、configcheck_depth_test.go、singbox_config_test.go
# 以及 api_test.go、logcap_test.go 等不带平台标签，任意平台可跑）
go test ./...

# 跑单个测试（示例：#18③ 反向用例，在 s_windows_test.go 里，只在 Windows 上有测试可跑）
go test ./interval/ -run TestSingboxStopClearsStateOnSuccess -v

# 全平台交叉编译 + 打包（仅本地调试用，不发布；版本号取 build.sh 顶部 VERSION，默认 0.0.0）
# 产物：darwin/linux × amd64/arm64，windows × amd64/arm64/386
./build.sh

# 正式发版：在最新 main 主线提交上推 v 开头的 tag 触发 CI（.github/workflows/release.yml）
git tag vX.Y.Z
git push origin vX.Y.Z
```

> **测试的假 sing-box 机制**（`s_windows_test.go` 的 `TestMain`）：拦截首参 `run`，把测试二进制自身复用为假 sing-box（配置从标准输入读，与真实启动参数 `-c stdin` 一致；`TestMain` 把 `loadSingboxConfig` 换成原样读取，假配置的控制字段才不会被启动前检查拒绝）——假配置字段 `die`（秒退，模拟配置错误）、`hang`（挂起但不监听，模拟就绪失败）、`experimental.clash_api.external_controller`（监听该地址即模拟就绪成功）。`stopSingboxProcess` 与 `readyProbeTimeout` 是包级变量，测试里可替换/缩短（分别模拟停止失败与就绪超时）。新增生命周期相关测试沿用此机制即可，无需引入 mock 框架。

> **两种构建的产物名不同（反直觉，务必留意）**：
> - `go build .`（无 `-o`）的输出名 = **Go module 名**（导入路径最后一段）= `clash_sing_service(.exe)`，仅用于本地调试。`.gitignore` 已忽略 `*.exe` 与 `/clash_sing_service`，避免误提交。
> - `build.sh` 用 `-o clash_sing_helper(.exe)` 显式指定产出名 `clash_sing_helper(.exe)`，是正式发布名，与 `flutter_sing_box/assets/windows/clash_sing_helper.exe` 的 asset 契约对齐。
> - 两者是同一个程序，名字不同源于 module 名（`clash_sing_service`）与发布产物名（`clash_sing_helper`）相互独立——改 module 名只影响 `go build .` 的产物名，不影响 `build.sh` 发布名；反之亦然。

`build.sh` 关键点（**仅本地调试用**，不含任何发布逻辑）：
- 用 `-ldflags "-X 'clash_sing_service/interval.Version=${VERSION}'"` 把版本号注入 `interval.Version`（见 `interval/const.go`）。顶部 `VERSION` 默认 `0.0.0`、仅调试用，不要手改 `const.go`。

**PR 检查与正式发版走 CI**：
- **PR / `main` 检查**（`.github/workflows/ci.yml`）：并行在 `ubuntu-latest`（含跨平台 `go vet` 与 `-race` 单测）与 `windows-latest`（含全部 `//go:build windows` 测试）上运行 `go vet ./...` 与 `go test ./...`。
- **正式发版**（`.github/workflows/release.yml`，2026-10-26 起替代旧的 `./build.sh release`）：推 `v*` tag → ubuntu 单 job 交叉编译与 build.sh 相同的 7 平台 → 版本号从 **tag 名**注入（tag 是版本号唯一事实来源，`v1.2.3` → `1.2.3`）→ 打包为 `os-arch.tar.gz/.zip`（CI 是 Linux，直接用 `zip` 命令，不依赖 powershell）→ 生成 `checksums.txt` → `gh release create` 发布（Release 已存在则 `gh release upload --clobber` 覆盖，支持 job 重跑）。tag 必须是纯三段 `vX.Y.Z` 且打在 `main` 分支主线（`--first-parent`）提交上——workflow 会在安装 Go 前同时校验格式与 `main` 主线归属，不满足则直接失败（`version` 子命令的数值升级链依赖纯三段格式，不接受 `-rc1` 等后缀）。tag 须打在包含该 workflow 文件的 commit 之后。
- **Windows 打包用 PowerShell `Compress-Archive`（非 `zip`）**：`build.sh` 打包 Windows 产物时调用 `powershell.exe -NoProfile -Command "Compress-Archive -Path '<file>' -DestinationPath '<zip>' -Force -ErrorAction Stop"`，因为 Windows Git Bash 无 `zip` 命令。调用前还用 `env -u PSModulePath` 清掉继承的模块路径——父进程若是 pwsh，会继承含 PowerShell 7 模块路径的 PSModulePath，Windows PowerShell 5.1 会先解析到不兼容的 PS7 版 Microsoft.PowerShell.Archive 且失败后不回退，导致 Compress-Archive 不可用。`-Path` 传单文件即只存 basename（语义等同 `zip -j`，已验证 zip 内仅 `clash_sing_helper.exe`）；`-Force` 覆盖旧 zip，`-ErrorAction Stop` 确保打包失败时 `set -e` 能中止脚本（darwin/linux 仍用 `tar`）。

## 本地调试前置（不做必踩坑）

仓库根目录的 `helper.json` 是**全空模板**（仅供格式参考）。`go build .` 后直接运行任何子命令会在 `mustReadConfig` 处 panic——`CheckAndSet()` 要求 `execute` / `config` 必须是非空**绝对路径**。本地跑之前必须先把填好的 `helper.json` 放到**可执行文件同目录**（`getDir()` 基于 `os.Executable()` 定位，不是工作目录），`port` 留 0 由服务回写。

## Architecture — 双重身份

本程序既是 **CLI 工具**（被 App 调用安装/控制服务），又是**系统服务本体**（被系统服务管理器启动后长驻运行）。`main.go` 用第一个参数分发：

| 入参 | 身份 | 行为 |
|------|------|------|
| `install` / `uninstall` / `start` / `restart` / `stop` | CLI | 注册/卸载/启停/重启系统服务（install/uninstall/start/restart 需管理员权限；`restart` 同步停止（带超时兜底）再启动，供 helper 更新后使新版生效） |
| `status` / `version` / `info` | CLI | 只读查询，普通权限 |
| 无参（`run`） | **服务本体** | `srv.Run()` 阻塞，由服务管理器驱动 `Program.Start/Stop` |

> **CLI 行为有三处反直觉的实现，务必留意**：
> - **`version` 不原样打印 `interval.Version`**：它把语义版本按 `.` 拆分，每段两位补零，再前缀一个 `1`，得到**纯数字字符串**（`0.0.5` → `1000005`）。这个格式是 `example/upgrade/` 升级脚本做数值比较的基础——改版本号格式会直接破坏升级判定。
> - **`stop` 不调用服务管理器的 Stop，也不需要管理员权限**：它先 `status()` 判断在运行，再通过 HTTP GET `/shutdown` 让服务**自行关闭**（`interval.ShutdownByAPI()`，实际发的是 GET，服务端 handler 不区分方法），规避了 `srv.Stop()` 需要管理员权限的限制。只有 `install`/`uninstall`/`start` 走服务管理器、需要管理员权限。
> - **`install` 是幂等重装**：先无条件 `srv.Uninstall()`（错误被忽略）再 `Install()` + `Start()`——重复 install 等于卸载重装并立即启动。

### 运行时数据流（这是阅读单文件看不出的核心机制）

```
App ──HTTP──▶ helper 服务 (interval.API, 监听 127.0.0.1:0 随机端口)
                    │
                    ├─ exec.Cmd 启停 ──▶ sing-box.exe 子进程
                    │
                    └─ 端口回写 helper.json 的 port 字段
```

1. 服务启动时 `API.Start()` 监听 TCP `127.0.0.1:0`（**只监听回环地址、随机端口**），拿到实际端口后写回 `helper.json`。
2. CLI 侧的 `stop` / `status` 通过 `interval.IsRunningByAPI()` / `ShutdownByAPI()` 读 `helper.json` 里的 port，向 `http://127.0.0.1:<port>` 发请求探测/控制 —— 这是 CLI 与正在运行的服务通信的唯一通道。
3. 服务端 HTTP 路由：`/`（wellcome，CLI `status` 的探测即 GET 根路径判 200）、`/start` `/stop` `/restart` `/status` `/shutdown`（详见 `interval/api.go` 和 README）。`/shutdown` 会先停 sing-box 再停服务自身。
4. 启动前先检查配置（`interval/configcheck.go`）：内核以 LocalSystem / root 运行，而配置由 App 以普通用户权限写出、节点等内容来自订阅，所以只放行 App 会生成的部分（顶层段、入站类型、mixed 与 clash api 只监听回环地址、出站类型白名单），拒绝 `log.output`、`cache_file.path`、`external_ui`、入站 `tls`、写系统时钟的 `ntp`，以及任何位置的 `netns`、`protect_path` 等会让内核写文件、对外监听或改动系统状态的字段。检查通过的内容重新编码，经标准输入交给内核。
5. sing-box 子进程统一以 `<execute> run -c stdin -D <helper 所在目录>` 启动（见各平台 `newSingboxCMD`）——`-D` 指定 sing-box 工作目录，sing-box 配置里的相对路径资源（rule-set、geosite 等）以此为基准解析，因此这些资源须放在 helper 同目录。

### sing-box 子进程生命周期机制（issue #17 / #18 / #19，改动前必读）

`interval/singbox.go` 与 `interval/s_windows.go` 围绕三个 issue 建立了一套「进程状态必须真实」的约束，跨文件耦合、单看一边容易改坏：

- **watcher 独占 `cmd.Wait()`（#17①/#18②）**：`start()` 拉起子进程后由 goroutine `watch()` 独占 Wait；进程退出（含自行崩溃）后如实清空 `s.cmd` 并 `close(exited)` 通知就绪等待与停止路径——`/status` 不再谎报 running。**任何路径都不要再自己调 `cmd.Wait()`**，退出确认统一走 `exited` channel。
- **就绪门禁（#17②）**：`start()` 返回成功 = 内核真正就绪，而非「拉起即成功」。`start()` 用 `clashAPIAddr()` 从检查过的配置内容解析 `experimental.clash_api.external_controller`，传给 `waitReady()` 轮询拨号；配置无 clash api 时退化为存活 2 秒即就绪。秒退 / 探测超时（默认 10s，包级变量 `readyProbeTimeout`）都返回**带真实原因**的错误（含 `tailWriter` 保留的最近约 4KB 子进程输出，供 App 展示）并清理半启动进程。
- **停止语义（#18③）**：`stopSingboxCMD` 返回 nil ⇔ 子进程**已确认退出**；停止失败保留运行状态并上报错误（不谎报已停止）；`restart()` 在旧进程未确认退出前不抢跑新进程（避免抢占 TUN/端口）。`stopSingboxProcess` 是指向平台实现的包级变量，测试可替换。
- **Windows Job Object（#19 主修复）**：平台钩子 `postSingboxStart` 把子进程加入随 helper 进程存活的**单例 Job Object**（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`，`getJobObject` 懒初始化、句柄永不显式关闭）——helper 无论因何退出（崩溃、`taskkill /F`），内核自动终止 Job 内全部 sing-box 子进程，不残留后台占用 TUN/端口。
- **孤儿清理（#19 兜底）**：`Program.Start`（含服务崩溃自动重启）先跑 `CleanupOrphanSingbox`，按 `execute` 完整路径**精确匹配**并强杀残留 sing-box，覆盖旧版 helper 遗留、Job 绑定失败等机制失效场景；不会误杀用户自建的其它同名 sing-box。
- **平台钩子差异**：`postSingboxStart` / `CleanupOrphanSingbox` 仅 Windows 实装；Linux 为 no-op（依赖 systemd 默认 `KillMode=control-group` 在服务重启时回收 cgroup 内残留进程）；darwin 为 no-op stub——macOS/iOS 已定走 Apple 原生 NetworkExtension + libbox 方案、不使用本 helper，stub 仅为 build.sh 的 darwin 交叉编译目标通过。

### 源码结构

| 文件 | 职责 |
|------|------|
| `main.go` | CLI 子命令分发 |
| `program.go` | `Program` 实现 `service.Interface`；服务启动时清理孤儿 sing-box 与 helper / sing-box / libcronet 的 `.old` 副本、建 API、`SaveConfig` 落地端口 |
| `interval/config.go` | `helper.json` 读写 + 校验（`execute`/`config` 必须绝对路径）；HTTP 探测辅助 |
| `interval/api.go` | HTTP API server，回环地址随机端口监听 + 端口回写（`interval/api_test.go` 覆盖只监听回环地址） |
| `interval/configcheck.go` | 启动内核前的配置检查（`loadSingboxConfig` 是包级变量，Windows 测试替换成原样读取以使用假配置）；`configcheck_test.go`、`configcheck_depth_test.go`（深层嵌套时检查分配的内存与配置大小成线性，拒绝时错误给出完整路径）、`singbox_config_test.go` 不带平台标签 |
| `interval/singbox.go` | sing-box 子进程生命周期：watcher 独占 Wait、就绪门禁 `waitReady`、`tailWriter` 输出留痕、start/stop/restart/isRunning |
| `interval/logcap.go` | `CappedWriter` 日志封顶：O_APPEND 追加超过 10 MB 时重建文件只保留最近 2 MB，两个运行时日志共用（`interval/logcap_test.go` 覆盖重建/存量收缩/并发/多进程校准） |
| `interval/s_{windows,darwin,linux}.go` | 平台相关：`BuildServiceConfig`（服务注册参数）+ sing-box 进程启停实现 + `postSingboxStart`/`CleanupOrphanSingbox` 平台钩子（仅 Windows 实装） |
| `interval/deployment_windows.go` | ProgramData 部署：`deployment.json` 清单、复制/换名、可信 sing-box 路径校验（sha256 + 非 reparse point） |
| `interval/programdata_windows.go` | ProgramData 路径真实性/ACL 校验、`cleanup` 安全清理 |
| `interval/s_windows_test.go` | #17/#18/#19 回归测试；`TestMain` 复用测试二进制充当假 sing-box |
| `interval/const.go` | `Version` 变量（构建时注入） |

> ⚠️ 包目录名为 `interval/`，但它其实是内部实现包（包名 `interval`，import 路径 `clash_sing_service/interval`），**不是** Go 的 `internal/`。这是项目既有命名，改动会影响所有 import，保持即可。

## 平台相关注意点

- **Windows sing-box 进程停止**（`s_windows.go`）：启动用 `CREATE_NEW_CONSOLE | HideWindow`；停止优先向子进程发 `CTRL_BREAK_EVENT`（`AttachConsole` + `GenerateConsoleCtrlEvent`），5 秒超时降级为 `taskkill /F /T`。
- **Windows 服务配置**：`StartType=automatic`、`OnFailure=restart`、`RunAs=LocalSystem`、`Interactive=true`。
- **Windows 服务二进制部署**：提权 `install` 把三二进制复制到 `%ProgramData%\ClashSing\bin`（SYSTEM/Administrators 可写、Users RX），服务登记为 ProgramData helper + `service -dir <用户存储根>`；`helper.json`、日志、rule-sets 仍在用户目录。服务模式从自身目录派生并校验 `sing-box.exe`，不执行用户 `helper.json` 的 `execute`；`cleanup` 子命令供安装器卸载时安全清理（只删已知文件，跳过自身）。部署目录（ClashSing 与 bin）创建后 owner 必须为 SYSTEM/Administrators（helper 显式设置并严格校验）；ACL 对父目录与 bin 均先 `/reset` 再按 SID 授予。
- **macOS / Linux 服务配置**（与 Windows 不同，跨平台改动时注意）：macOS launchd 用 `RunAtLoad=true`、`UserService=false`；Linux systemd 用 `Restart=always`、`User=root`、`RunAs=root`。两者 `IsAccessDeniedError` 恒返回 `false`（仅 Windows 有意义），sing-box 进程停止统一用 `os.Interrupt` 信号，失败再 `Kill()`。
- **运行时日志**（写入可执行文件同目录，调试必看）：`.helper.log`（CLI / 服务自身日志——`program.go` 的 `initLogger` 把 stdout/stderr/log 全部重定向到此文件）、`.helper-sing-box.log`（sing-box 子进程的 stdout/stderr，由 `singbox.go` 捕获）。两者均由 `CappedWriter`（`interval/logcap.go`）封顶：超过 10 MB 重建为只保留最近 2 MB（依据实测重度使用日约 4~14 MB/天），存量超限文件（如历史遗留的几十 MB 日志）在打开时立即重建；上限是代码常量，暂不入 `helper.json`（将来 App 需要时可无损加字段——Go 解析未知字段双向兼容）。
- **Windows O_APPEND 句柄不能 Truncate**（`logcap.go` 踩过）：Go 在 Windows 给 `O_APPEND` 句柄的访问权只有 `FILE_APPEND_DATA`、不含 `FILE_WRITE_DATA`，`File.Truncate` 报 Access is denied 且静默失败；截断必须另开 `O_WRONLY|O_TRUNC` 句柄（打开即截断）。
- `IsAccessDeniedError` 用于 `status` 命令把"非管理员查询被拒"解释为 `stopped`，避免误报。

## 配置文件 helper.json

由 App 在调用 `install` 前生成在本程序同目录。字段：`helperName` / `helperDisplayName` / `helperDescription` / `execute`(sing-box 绝对路径) / `config`(sing-box 配置绝对路径) / `port`(运行时由服务回写，只读)。校验逻辑见 `interval/config.go` 的 `CheckAndSet()`。提权 `install` 成功后 helper 会把 `execute` 改写为 ProgramData 下的 `sing-box.exe`；服务模式忽略该字段并从自身目录派生。

## 自升级 (example/upgrade/)

`example/upgrade/` 是一套**与本 helper 配合的 Node.js 升级脚本**（`test.js`，依赖 `sudo-prompt`），演示 App 侧如何在不内置提权的情况下升级 helper 二进制：

1. 分别对当前 clash_sing_helper（`clash_sing_helper.exe`）和最新版（`latest/clash_sing_helper.exe`）调用 `version`，按上面提到的**纯数字格式做数值比较**，新版本号数值更大才继续。
2. 若当前服务 `status` 为 `running`，先 `uninstall`（停掉旧服务、解除二进制文件占用）。
3. 复制 `latest/clash_sing_helper` 覆盖当前 clash_sing_helper（Windows 用 `cmd /c copy /Y`，Unix 用 `cp -f`，Unix 还需先 `chmod +x`）。
4. 对新文件执行 `install`；最后用提权工具（`sudo-prompt`）跑整条拼接命令（Windows 用 `powershell -NoProfile`，Unix 用 `sh -c`）。

> 升级链即：`version` 数值比对 → 必要时 `uninstall` → 覆盖二进制 → `install`。因此**改 `version` 输出格式或 CLI 子命令名会同时破坏这条链**。

## 命名约定（勿再改）

工程曾由 `windows_helper_service` 改名为 `clash_sing_service`，以下已全部同步完成：代码层（module 名 / import 路径 / 产物名 / 文档）、工程目录名、代码库（已迁移至 GitHub `clash-sing/clash_sing_service`）、`build.sh` 发布流程（已从 `glab release create` 迁至 `gh release create`，README 链接同步改为 GitHub）。

> 命名决策：module 名 / 工程名 = `clash_sing_service`；发布产物名 = `clash_sing_helper.exe`（对齐 `flutter_sing_box/assets/windows/clash_sing_helper.exe`，省去手工改名）；运行时 Windows 服务名 = `clash_sing_service`（不变，由 App 填 `helper.json` 的 `helperName`，源码 `config.HelperName` 动态读取）。
