# Antigravity 订阅 Runner 的工具边界

**继续只接收文本。** 本机的 Antigravity CLI 可以作为客户端调用支持工具的 Codex 路由。本页验证的是另一条路径，即 NoraAPI 把 `agy` 放在远端 Runner 上。这里要求客户端自己审批和执行工具，Runner 必须能把结果按原调用 ID 交还同一轮。当前适配器未证明这条路径可用。

## 回环结果

2026-12-31 在 macOS arm64 分别运行本机 `agy 1.6.5` 和 `1.6.6`，两版各 9 组。每组只收到一次模型请求。系统沙箱仅放行测试服务器的回环端口，使用空白临时 HOME、模拟登录文件和模拟 Gemini 凭据。仅在测试进程中切换到本地 Gemini 端点。生产仍固定 [1.6.4](antigravity.md)，本次未取得该版二进制，也未验证真实订阅、额度或 Linux 环境。

| 验证项 | 两版的观测结果 |
| --- | --- |
| 文本与仿工具文字 | 普通回答和形似 `functionCall` 的文字都按文本返回。没有生成工具调用。 |
| 声明和执行前拒绝 | 自定义 agent 配置 `tools: []` 后，模型请求仍含 `manage_task`。该工具被 `PreToolUse` 拒绝。CLI 的 `init.tools` 列出更多工具，不能当作模型声明。 |
| 未声明的工具 | `client_read`、`read_file` 和 `run_command` 均被 CLI 判为未知。Runner 空工作区未出现命令标记文件。 |
| 重复调用 ID | 回环上游发出两个同 ID 的调用。通过临时管道观察到两次钩子输入，`toolCall` 都含相同的 `id`、`name` 和 `args`。标准输出没有原调用 ID。 |
| 回传探测 | 另附一条含同一 ID 的 `tool_result` 输入，CLI 明确提示忽略不支持的事件。上游没有收到续接。此输入仅用于负向测试。 |
| 终态 | 6 组工具请求均有拒绝证据，随后 `result.status=SUCCESS`、进程退出码为 0。其中一组还有非空回答。 |
| 取消 | 模拟上游打开响应流后取消进程，连接关闭，没有成功终态。各组均回收临时工作区。 |

这些结果限于当前 `stream-json` 配置。钩子能看见参数和 ID，仍缺少受支持的客户端工具声明、暂停和成功回传路径。不能用拒绝原因传递结果，也不能把新的用户消息当作工具回执。未启用外部 MCP 服务。

## 错误和复测

- 工具声明、调用历史和结果在登录检查前按无效输入拒绝。错序、重放和完整配对的历史同样拒绝。
- 已核对会话的工具步骤或带有 `tool_info` 的步骤触发 `turn.ErrToolBlocked`，即使步骤本身是 `ERROR`。停止继续发送，丢弃复用进程。流中可能已经有早先的可见文字，整轮仍按失败处理。
- 无法核对会话、未知步骤和普通上游错误不归入工具拦截。诊断不保存调用 ID、参数、原始事件或身份。

在 macOS 指定已安装的待测二进制。运行前确认本地已缓存 Go 依赖。

```sh
GOPROXY=off NORA_ANTIGRAVITY_OFFLINE_CLI="$(command -v agy)" \
  go test -race -count=1 -run 'TestAgy|TestAntigravity' ./internal/textcli
```

未配置该变量时会跳过[真实 CLI 回环](../internal/textcli/antigravity_offline_test.go)。另有[流解析](../internal/textcli/antigravity_stream_test.go)和[复用进程](../internal/textcli/antigravity_process_test.go)的独立回归测试。
