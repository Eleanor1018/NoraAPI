# 订阅 Runner 多模型验收

一个 Runner 对应一个专用登录。平台 Key 可分别限制到不同模型。配置与心跳字段见[控制面](control-plane.md#账号与订阅)。订阅模式下，管理端用 `"models":[{"model":"alpha"},{"model":"beta"}]`，Runner 用 `NORA_MODELS=alpha,beta`。两端均不再填写旧的单模型字段。

## 离线记录

2026-12-29，macOS arm64，Go 1.27.3。以下账号均为临时测试身份。所有模型调用只到进程内模拟服务或回环地址。

| 账号或环境 | 模型 | 已通过的检查 |
| --- | --- | --- |
| Codex 模拟订阅 | `first`、`second`、`missing` | 分页查询时只报告授权项。截断的列表保持未知。身份和额度独立核验 |
| Codex 本机 CLI、模拟上游 | `gpt-5.4` | 单模型客户端、工具返回、会话复用回归 |
| Claude Code 模拟订阅 | `model` | 身份切换、远端拒绝后停派、重启复核、实际事件格式的限额处理。登录检查不提供模型目录 |
| Gemini CLI 模拟订阅 | `gemini-pro`、`missing` | 新身份文件和模型目录一起核对。其他目录项不出现在心跳中 |
| Antigravity 模拟订阅 | `gemini-test`、`gemini-other` | 只派给已列出的模型。登录文件消失后回收进程，补回文件后仍须核验 |
| Antigravity 本机 CLI、模拟上游 | `gemini-4-neon-high` | 文本流、计数校准、工具拦截。详见 [Linux 边界](antigravity.md#linux-可行性) |
| 同一模拟订阅、两个项目 | `alpha`、`beta` | HTTP 注册及 SQLite 重启、回连、同名会话隔离、本机标记往返、跨协议拒绝、单并发、排队吊销、取消、流式错误后无重放 |

## 复测

在已缓存依赖的仓库根目录运行。测试无需真实登录、Runner Token 或平台 Key。

```sh
GOPROXY=off go test -race -count=1 ./cmd/runner ./internal/account ./internal/codex ./internal/textcli ./internal/worker ./internal/tunnel ./internal/scheduler ./internal/gateway
npm --prefix web run build
BROWSER_CHANNEL=chrome npm --prefix web run test:e2e -- antigravity-runner-account.spec.ts
```

[双项目测试](../internal/gateway/runner_devices_test.go)使用两个独立临时目录和同名线程。两个客户端分别读取本地随机标记并回传工具结果。切换模型后会话作用域改变。第二个项目占用实例时吊销排队中的第一把 Key，再取消在途请求。排队请求返回 401，第二个项目可再次执行。日志中不应出现标记、原始线程名、会话摘要或令牌。

## 待真实验收

四家订阅均需在各自授权环境逐个模型核对登录、对话、用量归属、失效与恢复。两台物理设备需分别用独立项目、独立 Key 和相同线程名，核对本机工具结果、续聊、主动取消和单独吊销。真实验收时按账号代号、系统和 CLI 版本、模型、时间、脱敏请求 ID、预期与实测结果记录，不保存账号信息、输入正文或工具输出。
