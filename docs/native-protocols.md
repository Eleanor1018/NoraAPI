# 订阅 Runner 的原生协议入口

Runner 仍以 `protocol=responses` 注册。网关根据厂商和认证方式开放额外的客户端入口，沿用原席位、项目、Key 和模型权限。每次生成只借用一个实例，失败后不重放，也不转入按量渠道。

| 后端 | 客户端入口 | 本机工具 |
| --- | --- | --- |
| Claude Code 订阅 | Responses、Anthropic Messages | 默认仅文本。Messages 可单独启用[实验性单函数交接](claude-tools.md) |
| Gemini CLI 订阅 | Responses、Gemini generateContent | 仅文本 |
| Antigravity 订阅 | Responses、Gemini generateContent | 默认文本。流式 Responses 可启用[串行工具交接](antigravity-tools.md) |
| Claude Code 或 Gemini CLI 的 API Key 模式 | Responses | 仅文本 |
| Codex 订阅 | Responses、Messages、generateContent | 每轮最多一个客户端调用 |
| 直连 API | 仅渠道配置的协议，包括 DeepSeek 兼容的 Chat Completions | 按上游协议透传 |

## 文本请求

客户端用平台 Key 发送 `Authorization: Bearer …`，也可以单独使用 Messages 的 `X-Api-Key` 或 Gemini 的 `X-Goog-Api-Key`。请求中的模型名必须已获授权。以下示例使用占位模型名。

**Claude**　向 `POST /v1/messages` 发送以下请求。省略 `stream` 或设置为 `false` 时返回 JSON。订阅 Runner 不提供 `count_tokens`，探测返回 404，且不触发推理。

```json
{
  "model": "claude-example",
  "max_tokens": 256,
  "stream": true,
  "system": "用中文回答。",
  "messages": [
    {"role":"user","content":"给一个水果的例子。"},
    {"role":"assistant","content":"苹果。"},
    {"role":"user","content":[{"type":"text","text":"再举一个。"}]}
  ]
}
```

**Gemini 与 Antigravity**　用 `GET /v1beta/models` 查看有权访问且支持该协议的模型。向 `POST /v1beta/models/gemini-example:streamGenerateContent?alt=sse` 发送以下请求。非流式使用 `:generateContent`。两个生成操作也支持 `/v1/models/` 前缀。模型名仅放在路径中。

```json
{
  "systemInstruction": {"parts":[{"text":"用中文回答。"}]},
  "contents": [
    {"role":"user","parts":[{"text":"给一个水果的例子。"}]},
    {"role":"model","parts":[{"text":"苹果。"}]},
    {"role":"user","parts":[{"text":"再举一个。"}]}
  ]
}
```

每次发送完整历史，以用户消息结束。同一消息的多个文本块用换行连接。Gemini 省略角色时按用户处理，支持对应的 snake_case 字段名。可指定单个候选、`text/plain` 和 `TEXT` 输出。正整数 `max_tokens` 和 `maxOutputTokens` 只作兼容性校验，实际输出上限由 CLI 决定。

## 失败与工具边界

- 这三类订阅默认的文本通道只接收[明确支持的字段](../internal/bridge/text.go)。工具声明、工具历史、图片、思考块、采样控制、结构化输出等在调用 Runner 前返回原生 400。客户端自动附加这些字段时也会被拒绝。模型或协议无权使用时返回 404。
- 每个文本增量即时刷新，只有 Runner 确认结束才发送 `message_stop` 或 `STOP`。流中失败返回原生错误事件。断开会取消生成并归还租约。用量来自 Runner 的归一化快照，日志保留缺失值。Messages 将缓存读取单列，尚未收到计数时协议中的输入和输出数为零。
- [Claude](../internal/textcli/claude.go) 禁用内置工具及外部 MCP 配置，[Gemini](../internal/textcli/gemini.go) 使用拒绝工具的策略，[Antigravity](../internal/textcli/antigravity.go) 使用纯文本 agent 和调用前拦截。普通文本通道中的意外工具事件按失败处理。网关和实例都明确授权时，[Claude SDK](claude-tools.md) 可在 Messages 交接一次工具，[Antigravity MCP](antigravity-tools.md) 可在流式 Responses 串行交接最多八次工具。Gemini generateContent 订阅入口仍只接收文本，见 [Gemini CLI 的 ID 冲突](gemini-tools.md)。
- Codex 的原生桥接只在终态确认后交付本轮声明过的函数。调用 ID 不能与历史重复。工具审批和执行留在客户端。直连 API 保留原生请求和响应格式。

## 离线复测

```sh
go test -race -count=1 -run 'Test(Native|AnthropicText|GeminiText|DeepSeek|AntigravityTextOnly)' ./internal/backend ./internal/bridge ./internal/gateway
```

[网关回环](../internal/gateway/native_text_test.go)覆盖协议准入、输入拒绝、JSON、SSE、错误和日志。[Unix 进程测试](../internal/gateway/native_text_unix_test.go)使用临时模拟 CLI 检查历史、文件引用转义和用量。[DeepSeek 回环](../internal/gateway/deepseek_test.go)让客户端读取临时文件，第二轮核对调用 ID、推理字段、随机标记、首帧刷新和缓存计数。真实账号、客户端默认配置、模型权限和计费仍需单独验收。
