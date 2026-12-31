# Gemini CLI 订阅后端的工具交接

**Gemini CLI 0.74.1 订阅后端只接收文本。** 实测 MCP 可以暂停一次调用并交回客户端结果，但 CLI 会改写部分原始调用 ID，甚至把两个不同的 ID 合并。Runner 在执行前无法从公开事件中辨认这些情况。按[第二阶段验收要求](architecture.md#28第二阶段交付与验收)，生产环境继续禁用 MCP 和本地工具。Gemini CLI 作为前端客户端、Codex Runner 和 Gemini API 直连各自保留原有能力。

## 生产配置下的拒绝

[订阅配置](../internal/textcli/gemini.go)限定 `oauth-personal`，禁止超额计费，使用独立临时 HOME、空工作区、空核心工具列表和通配拒绝策略。客户端传入工具声明、调用或结果时，Runner 在登录探测前拒绝请求。

[真实 CLI 回环测试](../internal/textcli/gemini_tools_offline_test.go)使用模拟身份和 Code Assist 上游。首个生成请求的函数声明列表为空。模拟上游仍发出一次写文件调用，用于验证防护。

1. CLI 输出含名称、参数、ID 的 `tool_use`，随后输出 `tool_result`，状态为 `error`，错误类型为 `tool_not_registered`。Runner 工作区未出现标记文件。
2. 允许原生 CLI 自行结束时，它将拒绝错误按原 ID 发给模拟上游。上游随后返回文本，CLI 报告 `result.status=success`、`stats.tool_calls=1`，以退出码 0 结束。
3. 在 Runner 中实时运行时，[流解析器](../internal/textcli/runner.go)收到首个工具事件便中断子进程，报告 `turn.ErrToolBlocked`。单独收到非零工具计数也会拦截。后续文本和成功终态不能覆盖拦截。正文中类似工具事件的字符串仍是普通文本。

## MCP 交接实验

[仅测试使用的 MCP 服务](../internal/textcli/gemini_mcp_offline_test.go)与模拟上游共用唯一允许的回环端口。测试在独立配置中仅开放一个虚拟工具 `mcp_fixture_mark`，保留空核心工具列表和默认拒绝策略。客户端在收到结构化调用并确认 MCP 请求仍在等待后，才在 CLI 无权访问的目录生成标记并返回结果。反例只返回固定测试数据。

| 模拟上游提供的 ID | CLI 的 `tool_id` | 上游收到的结果 |
| --- | --- | --- |
| `fixture-id` | `mcp_fixture_mark__fixture-id` | 同一个 `fixture-id`，客户端结果正确 |
| `mcp_fixture_mark__fixture-id` | `mcp_fixture_mark__fixture-id` | 变成 `fixture-id`，前缀丢失 |
| 同轮同时提供上述两个 ID，名称、参数相同 | 两条 `tool_use` 的 ID 完全相同 | 历史里的两个调用 ID 都变成 `fixture-id`，仅一次 MCP 请求、一个结果，CLI 仍成功退出 |

MCP 的 `tools/call` 只携带自身 JSON-RPC 请求 ID、名称、参数和独立的 `_meta.progressToken`。单次调用时，普通 ID 和带前缀的 ID 已经产生相同的 CLI 事件，限制每轮一次也无法消除歧义。另有两项取消测试，分别在模型请求途中和 MCP 等待客户端期间取消，均观察到连接关闭且没有后续生成请求。

## 本地实现核对与复验

核对本机安装包 `@google/gemini-cli@0.74.1` 的 `bundle/` 时，可按下列符号定位相关行为。

- `handlePendingFunctionCall` 仅在缺少工具名前缀时补前缀，`stripToolCallIdPrefixes` 在构造上游历史时移除前缀。
- 非交互 `stream-json` 事件由 CLI 输出。标准输入作为提示文本读取，随后 CLI 自行调度工具。`--resume` 用于恢复会话。
- `fireBeforeToolEvent` 提供名称和参数，缺少调用 ID。ACP 的 `requestPermission` 处理许可决定，获准后 `runTool` 进入本地 `invocation.execute`。这些入口未证明可以按原 ID 注入外部执行结果。

在具备 macOS `sandbox-exec`、Node.js、上述 CLI 和本地 Go 依赖缓存的环境中运行。将变量指向本地安装的绝对路径，npm 的 `.bin/gemini` 符号链接也可使用。

```sh
NORA_GEMINI_OFFLINE_CLI=/absolute/path/to/bundle/gemini.js \
  GOPROXY=off go test -race ./internal/textcli -run '^TestGemini' -count=1 -v
```

未设置该变量或系统不是 macOS 时，真实 CLI 用例会跳过。夹具仅使用模拟凭据，系统沙箱阻止对外联网。测试证明本地 CLI 的行为，无法据此判断真实订阅、模型权限、额度或计费。
