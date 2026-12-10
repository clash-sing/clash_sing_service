# clash_sing_service

桌面平台（Windows / macOS / Linux）的系统服务助手，以系统服务方式托管 [sing-box](https://github.com/SagerNet/sing-box) 内核进程，并通过仅监听本地回环地址的 HTTP API 供 [Clash Sing](https://github.com/clash-sing/clash_sing_app) 与 [flutter_sing_box](https://github.com/clash-sing/flutter_sing_box) 控制。

## 安全机制

本服务在桌面端以高权限（Windows `LocalSystem` / Unix `root`）运行 sing-box，已内置以下防护（完整威胁模型与漏洞上报见 [SECURITY.md](SECURITY.md)）：

- **回环隔离**：控制接口仅监听 `127.0.0.1:0`（随机端口），不暴露到局域网或公网。
- **启动前配置检查**：对 sing-box 配置执行白名单检查，拒绝写文件、对外监听或修改系统状态的高危字段，并通过标准输入（`run -c stdin`）传给内核。
- **Windows 安全部署**：提权 `install` 将二进制部署到 `%ProgramData%\ClashSing\bin`，强制属主为 `SYSTEM` / `Administrators` 并收紧 ACL；服务运行时通过 SHA256 与路径真实性（拒绝 reparse point）校验 `sing-box.exe`。

## 前置配置：`helper.json`

在运行 CLI 前，需在可执行文件同目录准备 `helper.json`（仓库根目录提供空模板）：

```json
{
  "helperName": "clash_sing_service",
  "helperDisplayName": "Clash Sing Service",
  "helperDescription": "Clash Sing helper service",
  "execute": "C:\\path\\to\\sing-box.exe",
  "config": "C:\\path\\to\\using_config.json",
  "port": 0
}
```

| 字段 | 描述 | 说明 |
| --- | --- | --- |
| `helperName` | 系统服务名称 | 必填 |
| `helperDisplayName` | 系统服务展示名称 | 必填 |
| `helperDescription` | 系统服务描述 | 必填 |
| `execute` | sing-box 可执行文件路径 | 必填，绝对路径（Windows 提权安装后改写为 ProgramData 路径） |
| `config` | sing-box 配置文件路径 | 必填，绝对路径 |
| `port` | 本地 HTTP 控制接口端口 | 只读，服务启动后自动回写 |

## CLI 子命令

| 命令 | 需要管理员权限 | 说明 |
| --- | --- | --- |
| `clash_sing_helper[.exe] install` | 是 | 安装（幂等重装）并启动系统服务；Windows 下同时部署二进制到 `%ProgramData%\ClashSing\bin` |
| `clash_sing_helper[.exe] uninstall` | 是 | 停止并卸载系统服务 |
| `clash_sing_helper[.exe] start` | 是 | 启动系统服务 |
| `clash_sing_helper[.exe] restart` | 是 | 同步停止（带超时兜底）并重启系统服务，用于更新 helper 后生效 |
| `clash_sing_helper[.exe] stop` | 否 | 通过本地 HTTP API `/shutdown` 通知服务自行停止 |
| `clash_sing_helper[.exe] status` | 否 | 查询服务状态，输出 `running` / `stopped` / `notInstalled` / `unknown` / `error` |
| `clash_sing_helper[.exe] version` | 否 | 输出用于数值升级比较的版本号（如 `0.3.0` → `1000300`） |
| `clash_sing_helper[.exe] info` | 否 | 打印当前版本号与 `helper.json` 配置信息 |
| `clash_sing_helper[.exe] cleanup` | 是 | 安全清理 Windows `%ProgramData%\ClashSing\bin` 下的已知部署文件（供卸载器调用） |
| `clash_sing_helper[.exe] service -dir <目录>` | 仅 SCM 调用 | 服务模式入口，由 Windows 服务管理器指定用户配置目录拉起 |

## 本地 HTTP API

服务启动后仅在 `127.0.0.1:<PORT>` 监听（`<PORT>` 从 `helper.json` 的 `port` 字段读取）：

| 路径 | 方法 | 说明 | 示例 |
| --- | --- | --- | --- |
| `/` | GET | 服务存活探测，返回 `"wellcome"` | `http://127.0.0.1:<PORT>/` |
| `/start` | GET / POST | 校验配置并启动 sing-box 进程 | `http://127.0.0.1:<PORT>/start` |
| `/stop` | GET / POST | 停止 sing-box 进程 | `http://127.0.0.1:<PORT>/stop` |
| `/restart` | GET / POST | 重启 sing-box 进程 | `http://127.0.0.1:<PORT>/restart` |
| `/status` | GET / POST | 返回 sing-box 运行状态（`"running"` / `"stopped"`） | `http://127.0.0.1:<PORT>/status` |
| `/shutdown` | GET / POST | 停止 sing-box 并退出 helper 服务自身 | `http://127.0.0.1:<PORT>/shutdown` |

## 从源码构建与测试

需要 Go（版本要求见 [go.mod](go.mod)）：

```bash
# 本地构建当前平台二进制
go build -o clash_sing_helper .

# 静态检查与单元测试
go vet ./...
go test ./...

# 全平台交叉编译打包（本地调试用）
./build.sh
```

> 注：Windows 相关的生命周期、ProgramData 部署与 ACL 测试带有 `//go:build windows` 构建标签，仅在 Windows 环境运行。

## 开源协议

本项目基于 [GNU General Public License v3.0 (GPL-3.0)](LICENSE) 开源。
