# Codex 工具回传后的空消息

2026-12-30 · 第一阶段 · macOS arm64 · Codex CLI 0.179.0 · 真实客户端、真实 App Server、本机网关和模拟上游。未调用真实订阅。

## 已知范围

[上一轮公网实验](luna-first-event.md#真实客户端对照)的 20 次本机命令都读到了正确的随机标记，18 次交付了正确最终回复。两次空消息都发生在 low 组。样本无法证明推理强度是原因，也不足以区分上游生成和 CLI 转换。网关此前会把 Runner 正常结束且没有任何文本或工具的响应记为成功，客户端也会收到成功终态。

本次修复覆盖终态、诊断和重试行为。实际生成出空消息的概率仍需在线复测。不要根据工具读取成功、HTTP 200 或已上报用量推断最终任务完成。

## 客户端契约

- 仅在 Codex Runner 正常结束且没有交付文本或工具调用时生效。保活和用量事件不算输出。缺少旧版诊断信息不影响判定，直连 API 的报文保持原样。
- Responses JSON 返回 HTTP 200，`status` 为 `incomplete`，`incomplete_details.reason` 为 `no_output`。SSE 和 WebSocket 以单个 `response.incomplete` 结束，包含同一响应对象。客户端应检查终态。该原因码是 NoraAPI 扩展。
- 管理日志记录 `transport=complete`、`outcome=incomplete`、`reason=empty_output`。保留上报用量，不生成首字或输出速率样本。早期版本已经写入的历史结果保留原值。Messages 和 Gemini 转换仍返回各自的失败事件，内部标记为失败和空输出。
- 诊断分类仅供管理员查看。只有完整配对的最终消息显式返回空字符串时才标记 `empty_message`，完成项缺少文本或返回 null 归入 `ambiguous`。旧版本无法区分这几种情况。未见助手消息时可记录 `no_message`。取消优先于空回复判断。
- 已确认的唯一完整最终消息缺少流式增量时沿用已有恢复机制。已发送片段后不拼接推测的尾部，不从推理中抽取内容，不自动重放请求，也不调整用户的推理强度。

## 为什么使用未完成终态

[双进程回环](../internal/codex/offline_test.go)让客户端执行一次本地文件读取。模拟上游核对原始调用、返回顺序和标记，随后发送一对正文为空的最终消息事件，最后正常结束。

使用通用 `response.failed` 和 `no_output` 的开发版本中，Codex 客户端再次提交了同一轮，模拟上游观察到第三次请求。改为未完成终态后，客户端报告一次 `turn.failed` 并退出。正常输出和空消息分别验证。以下结论仅适用于本次客户端版本，其他 SDK 和重试策略须单独验收。

| 用例 | 工具请求与回传 | 结果 |
|---|---|---|
| 固定 HTTP 流式、空消息 | 两次 POST，同一个上游缓存键 | 一次已完成工具请求、一次未完成回复，保留用量、无首字 |
| 固定 WebSocket、空消息 | 禁止回退 HTTP，两次上游请求，同一个缓存键 | 同上，未观察到重发 |
| 正常回复，默认连接与强制 WebSocket | 两次上游请求、精确校验本机结果 | 最终标记正确，续聊与跨会话对照通过 |

[终态回归](../internal/codex/final_message_offline_test.go)另覆盖十种上游序列。取消、断开及空回复计数测试在竞态检测下重复三轮。实测默认连接可协商为 WebSocket，验收 HTTP 时需单独固定协议并统计 POST 次数。

## 离线复测

在已有 Go 依赖缓存的仓库根目录执行。最后一组需 macOS、sandbox-exec 及 PATH 中的 Codex CLI 0.179.0，测试自行创建临时登录目录和模拟凭据。

```sh
GOPROXY=off go test -race -count=1 ./internal/backend ./internal/gateway ./internal/responses ./internal/codex ./internal/telemetry
NORA_OFFLINE_TEST=1 GOPROXY=off go test -race -count=1 -run '^(TestOfflineCLI|TestOfflineLunaToolFinalMessage|TestOfflineSocketCodex)$' ./internal/codex ./internal/gateway
```

下次正式环境验收沿用原有默认与 low 分组，分别统计本地读取成功、工具回传、完整最终标记匹配、空回复分类、重复派发、首工具 P95、用量上报覆盖。任何单独的最终轮缓存比例都不能代表整条工具链。
