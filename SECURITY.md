# 安全政策 (Security Policy)

## 漏洞报告

由于 `clash_sing_service` 以系统服务高权限（Windows `LocalSystem` / Unix `root`）托管 `sing-box` 进程，安全问题可能带来本地提权或系统级影响。

如果您发现任何安全漏洞，**请勿直接提交公开 Issue**，建议通过以下方式私下报告：

- 使用本仓库 GitHub 页面 **Security → Advisories → Report a vulnerability**（Private vulnerability reporting）提交详情。

请尽量附上复现步骤、受影响版本与平台信息，我们会尽快评估并修复。

## 安全模型与已实现的防护

- **控制接口回环隔离**：HTTP 控制接口仅绑定 `127.0.0.1:0`（随机端口），拒绝局域网与其他主机的访问。
- **配置白名单校验**：启动内核前由 `interval/configcheck.go` 对配置做严格 JSON 解析与白名单校验，拒绝会写文件、对外监听或修改系统状态的字段（如 `log.output`、`cache_file.path`、`external_ui`、入站 `tls`、写系统时钟的 `ntp`，以及任意位置的 `netns`、`protect_path`），校验通过后经标准输入（`run -c stdin`）传给内核，避免检查后文件被替换（TOCTOU）。
- **Windows 可信部署**：提权 `install` 将可执行文件复制到 `%ProgramData%\ClashSing\bin`，强制校验目录属主为 `SYSTEM` / `Administrators` 并收紧 ACL（仅 `SYSTEM` / `Administrators` 可写，普通用户只读执行）；服务模式忽略用户 `helper.json` 中的 `execute`，改为从部署目录派生并校验 `sing-box.exe` 的 SHA256 与路径真实性（拒绝 reparse point）。

## 已知设计边界

在提交漏洞报告前，可先参考以下已知边界：

1. **本机进程控制接口鉴权**：仅监听 `127.0.0.1` 用于阻挡来自其他主机的访问；本机上的其他进程与用户目前仍可调用本地控制接口（如启停内核或关闭服务）。后续鉴权方案需与上层插件协同调整。
2. **配置内读文件与 TLS spoof 字段**：配置白名单目前未逐一拦截节点、DNS、路由内部读取文件的字段（如规则集、hosts、证书路径等），并放行出站 TLS 的 `spoof` / `spoof_method` 与路由规则的 `tls_spoof` / `tls_spoof_method`。
