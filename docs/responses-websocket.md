# Responses WebSocket

客户端可以用平台 Key 连接 `wss://<网关>/v1/responses`，通过 `Authorization: Bearer <平台 Key>` 完成握手。需要会话亲和时，在握手中附上稳定的 `Thread-Id`，作用域与 HTTP 相同。反向代理请参考 [Nginx 示例](../deploy/edge/nginx.conf.example)，将 `map` 放在 `http` 层并转发升级头。已鉴权的普通 GET 返回 426，原有 POST 仍支持 JSON 和 SSE。

每轮发送一条 UTF-8 JSON 文本消息。`model` 填当前平台 Key 可见的模型名。

```json
{"type":"response.create","model":"gpt-5.4","input":"你好"}
```

每个增量事件独占一条消息。收到 `response.completed`、`response.failed`、`response.incomplete`、`response.cancelled` 或该轮的 `error` 后，再发下一轮。每轮重新鉴权、检查模型权限和限额、获取并归还租约。空闲连接不占用实例。断开连接会取消在途请求，网关不会自动重放。

## 使用限制

- 每轮须附完整的 `input`，包括工具调用及其对应的执行结果。网关不保管对话历史。使用 `previous_response_id` 会收到 `previous_response_not_found`，由客户端决定是否发送完整历史。
- 只支持前台流式生成。`generate:false`、`stream:false`、持久化对话和后台任务均不支持。单连接同时只处理一轮，重叠请求会收到 `409 response_in_progress`，原请求继续。
- 连接最长 10 分钟。单条入站消息上限 8 MiB，单个 SSE 事件数据上限 1 MiB。二进制消息会关闭连接。
- 上游复用 HTTP 调度路径。直连 API 需要支持 Responses SSE，缺少有效终态或传输中断会收到 `502 stream_interrupted`。后端工具能力仍由所选模型和路由决定。

## 本地验证

```sh
go test -race -run '^TestSocket|^TestConsoleAndGateway' ./internal/gateway
```

macOS 装有 Codex CLI 0.179.0 时，可另跑 `NORA_OFFLINE_TEST=1 go test -race -count=1 -run '^TestOfflineSocketCodex$' ./internal/gateway`。该测试限制网络到本机测试网关，使用临时主目录和模拟 Runner，禁止 HTTP 回退，并验证一次客户端工具调用和对应的结果回传。
