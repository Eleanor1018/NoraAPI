# Antigravity 订阅 Runner 的工具边界

**继续只接收文本。** 本机的 Antigravity CLI 可以作为客户端调用支持工具的 Codex 路由。本页验证的是另一条路径，即 NoraAPI 把 `agy` 放在远端 Runner 上。这里要求客户端自己审批和执行工具，Runner 必须能把结果按原调用 ID 交还同一轮。当前适配器未证明这条路径可用。

## 回环结果

2026-12-31 在断网的 Linux amd64 容器运行[部署固定版本 1.6.4](antigravity.md)，并在 macOS arm64 分别运行 1.6.5 和 1.6.6。每版 9 组全部通过，每组只收到一次模型请求。三版均使用空白临时 HOME、模拟登录文件、模拟 Gemini 凭据和回环上游。Linux 仅保留回环网卡，macOS 沙箱仅放行测试端口。未使用真实订阅或额度。

| 验证项 | 三版的观测结果 |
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

在 Linux 上使用已校验且包含 `/usr/local/bin/agy` 的独立测试镜像。只挂载编译好的测试文件。以下命令适用于 amd64，执行前设置 `AGY_TEST_IMAGE`。

```sh
(
  set -eu
  dir=$(mktemp -d)
  trap 'rm -f "$dir/probe" && rmdir "$dir"' EXIT
  GOPROXY=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o "$dir/probe" ./internal/textcli
  chmod 755 "$dir/probe"
  docker run --rm --network none --user 1000:1000 --read-only \
    --tmpfs /tmp:mode=1777,size=512m --cap-drop ALL --security-opt no-new-privileges \
    --log-driver none -v "$dir/probe:/offline:ro" --entrypoint /offline \
    -e NORA_ANTIGRAVITY_OFFLINE_CLI=/usr/local/bin/agy "${AGY_TEST_IMAGE:?}" \
    -test.run '^TestAntigravityOfflineCLI$' -test.v
)
```

未配置 CLI 路径时会跳过[真实 CLI 回环](../internal/textcli/antigravity_offline_test.go)。另有[流解析](../internal/textcli/antigravity_stream_test.go)和[复用进程](../internal/textcli/antigravity_process_test.go)的独立回归测试。
