# Claude Code 订阅 Runner 的单次工具交接

**实验功能，默认关闭。** 客户端用 Anthropic Messages 向 NoraAPI 声明一个函数，在自己的设备上审批和执行。远端 Runner 运行 Claude Code，等待客户端回填结果。本页只覆盖这种部署方式。Claude Code 作为前端调用 Codex、直连 Messages API 仍各自使用原有协议。

## 开启条件

- 在 Gateway 静态配置的目标 `backends[]` 条目设置 `"claude_sdk": true`。保持 `kind=runner`、`provider=claude`、`protocol=responses`、`auth_mode=subscription`，沿用独立实例凭据与获准的模型。仅在对应的订阅 Runner 设置 `NORA_CLAUDE_SDK_TOOLS=1`。双方在身份核对时检查能力是否一致。
- 限定 Claude Code **2.1.309**。Runner 先在专用登录目录的独占锁下核验账号，并核对 CLI 版本。模型名必须与进程报告的上游模型完全一致。测试中的模拟凭据和回环地址只能由测试启动器注入。
- 请求只走 `POST /v1/messages`。两次都使用相同的平台 Key、模型和稳定的 `Thread-Id` 或 `X-Claude-Code-Session-Id`。使用独立会话，不在等待期间插入其他任务。工具回填依赖原进程，丢失会话或中途切换实例时不能重建未完成的调用。

## 两次请求

首轮使用纯文本历史，声明一个普通函数。函数名匹配 `^[A-Za-z][A-Za-z0-9_-]{0,47}$` 且不含 `__`。输入 schema 必须是对象类型。省略 `tool_choice`，由模型决定是否调用。示例中的模型名需要换成当前 Key 可用的公开模型。

```json
{
  "model": "claude-example",
  "max_tokens": 256,
  "messages": [{"role":"user","content":"请用 read_marker 读取本机的测试标记。"}],
  "tools": [{
    "name":"read_marker",
    "description":"读取已获准的测试标记。",
    "input_schema":{"type":"object","properties":{}}
  }]
}
```

如果收到普通文本，本轮结束。如果收到 `tool_use`，客户端先核对名称和参数，再按本机策略审批。拒绝执行时不要提交成功结果。获准后，**在 15 秒内**用相同参数和完整历史再次请求，保留完全一致的 `tools`，仅向 `messages` 追加收到的助手调用和对应的用户结果。以下片段中的 ID 和输入使用本轮真实值，结果限 1 到 8192 字节的 UTF-8 文本。

```json
[
  {"role":"assistant","content":[{"type":"tool_use","id":"toolu_example","name":"read_marker","input":{}}]},
  {"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_example","content":"客户端读取的标记"}]}
]
```

每个进程最多交接一次。参数对象允许键顺序与等价字符转义变化，拒绝重复键。保留数组顺序、数值原始表示和所有字段值。Runner 在回传前重新核对账号、请求作用域、输入前缀、声明、名称、原 ID 和参数。超时、取消或进程退出时丢弃等待状态，不自动重放。并行调用、连续调用、带先行文本的调用、外部 MCP 和本地内置工具均不在范围内。

## 执行边界

1. [Claude 配置](../internal/textcli/claude.go)保留安全模式、空设置来源、空内置工具列表、严格 MCP 配置、禁用命令、禁止会话持久化及 `dontAsk`。实验通道另加 `--permission-prompts none`，仅放行 `mcp__nora__<函数名>`。这个名称只连接进程标准输入输出上的[内存 SDK 协议](../internal/textcli/claude_sdk_control.go)。Runner 不启动工具服务，不接受可执行命令或连接地址。
2. [适配器](../internal/textcli/claude_sdk.go)要求初始化报告只有一个已连接的 SDK 服务和一个声明过的函数。匹配流式参数、完整助手块与 MCP `tools/call` 的 `_meta["claudecode/toolUseId"]`。即使控制请求先到，也要等 `message_stop` 才能交接。工具名、调用 ID、参数分别核对，绝不解析普通回答里的工具示例。
3. 客户端结果只回复被暂停的原控制请求和 MCP RPC。核对 CLI 的 `user.tool_result` 回执与原 ID、原文完全一致，再接收后续文本。结束需要完整消息、成功终态、EOF 和正常退出。实际回环中，CLI 有时会在发给模型的结果块末尾加一个换行，并另附系统提醒。测试分别核对回执原文和上游首块完整标记。
4. 普通文本通道遇到意外工具、拒绝记录或工具清单变化时会拦截。实测未声明的 `Write` 会被 CLI 拒绝，它仍可自行向上游回填错误并最终输出成功、退出码 0。仅看退出码会漏报这个情况。

## 离线证据与复测

在 macOS 上安装已测版本并备好本地 Go 依赖，显式指定官方 CLI 可执行文件。未指定时只执行常规单元测试。

```sh
GOPROXY=off NORA_CLAUDE_OFFLINE_CLI="$(command -v claude)" \
  go test -race -count=1 -run 'TestClaude|TestBindClientResult' ./internal/textcli
```

[真实 CLI 回环](../internal/textcli/claude_sdk_offline_test.go)仅允许访问本次测试的回环端口。测试在空的临时 HOME 下限制写入、禁用系统凭据读取，使用模拟 OAuth、按量密钥和身份状态。验证了纯文本、工具暂停、只在客户端生成标记、原 ID 回填、取消、未知工具、重复 ID、并行调用、原生拒绝、异常退出及按量凭据拒绝。

[两次 Runner 请求](../internal/textcli/claude_handoff_offline_test.go)各核验一次身份。首轮结束后客户端生成随机文件标记，第二轮上游收到相同 ID 和标记。重放未再调用上游，换账号时未交回结果，关闭等待中的 Runner 后可以重新获取专用目录锁。[协议单测](../internal/textcli/claude_sdk_test.go)另覆盖错序、截断、篡改、拒绝和回执不符。

已将含特殊字符的 Messages 参数交接加入[完整网关回归](../internal/textcli/claude_handoff_offline_test.go)，覆盖 JSON 转义后按原 ID 回填。另用临时测试把[网关场景](../internal/gateway/claude_handoff_test.go)和上述真实 CLI 回环串联。分别用 `Thread-Id` 配合 JSON、`X-Claude-Code-Session-Id` 配合 SSE。每组依次收到工具调用 200、其他 Key 回填 400、原 Key 回填 200、重复回填 400。模拟上游每组仅收到两次请求，SSE 有完整结束帧。请求日志未包含本次检查的标记、调用 ID、提示、模拟密钥或身份。常规测试分别验证网关与 CLI 两段。

**证据范围**限于该版真实 CLI 和模拟服务。未使用真实账号，未验证订阅权益、模型权限、计费、公网链路或其他操作系统。SDK 消息格式变化须先重新验证。
