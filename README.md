# clash_sing_service

## 前置

### helper.json

```json
{
  "helperName": "",
  "helperDisplayName": "",
  "helperDescription": "",
  "execute": "",
  "config": "",
  "port": 0
}
```

| 字段              | 描述              | 说明          |
| ----------------- | ----------------- | ------------- |
| helperName        | 服务名称          | 必填          |
| helperDisplayName | 服务展示名称      | 必填          |
| helperDescription | 服务描述          | 必填          |
| execute           | singbox可执行文件 | 必填/绝对路径 |
| config            | singbox配置文件   | 必填/绝对路径 |
| port              | 服务端口          | 只读          |

## 安装(需要管理员权限执行)

```
clash_sing_helper[.exe] install
```

## 版本(不需要管理员权限)

```
clash_sing_helper[.exe] version
```

## 卸载(需要管理员权限执行)

```
clash_sing_helper[.exe] uninstall
```

## 启动(需要管理员权限执行)

```
clash_sing_helper[.exe] start
```

## 停止(不需要管理员权限)

```
clash_sing_helper[.exe] stop
```

## 查询服务状态(不需要管理员权限)

```
clash_sing_helper[.exe] status
```

### 返回值:

- running: 服务运行中
- stopped: 服务已停止
- notInstalled: 服务未安装
- unknown: 未知
- error: 错误

## helper_service 提供的方法

- start

  - method: GET/POST
  - path: /start
  - 说明: 调用此方法，启动 sing-box 服务
  - 示例: http:127.0.0.1:PROT/start
- stop

  - method: GET/POST
  - path: /stop
  - 说明: 调用此方法，终止 sing-box 进程
  - 示例: http:127.0.0.1:PROT/stop
- restart

  - method: GET/POST
  - path: /restart
  - 说明: 调用此方法，重新启动 sing-box 服务
  - 示例: http:127.0.0.1:PROT/restart
- status

  - method: GET/POST
  - path: /status
  - 说明: 调用此方法，返回 sing-box 服务状态(running/stopped)
  - 示例: http:127.0.0.1:PROT/status
