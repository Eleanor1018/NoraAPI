# Antigravity 订阅 Runner 的工具边界

## Responses 客户端工具

默认文本配置保持关闭。单独开启后，Linux 上的 `agy 1.6.4` 通过原生 MCP 串行请求客户端执行已声明函数，每次按原调用 ID 回传。该能力限流式 `POST /v1/responses`。不接受并行调用、重名函数、强制选择、客户端指定的 MCP 服务器或命令。

### 启用与回退

已有单次交接实例升级或回滚时，先暂停新的工具任务，等在途回填结束，再排空所有开启该能力的 Antigravity 实例。保持排空，更新网关和这些 Runner，核对实际部署的构建版本。旧版与新版的 `antigravity_mcp` 心跳相同。混用时旧网关可能在客户端执行了第二个工具后拒绝回填，旧 Runner 则可能拒绝多函数声明。只恢复与网关协议匹配的实例，首台恢复后用两个无副作用的函数完成一次连续交接，再恢复其余实例。若验证失败，重新排空并成套回滚，勿自动重放已执行的工具。

1. Gateway、Runner 都升级后，确认对应 Google 订阅和模型清单。等现有会话回填完成，排空目标实例。静态后端设 `antigravity_mcp: true`。托管实例在管理 API 调用 `PUT /admin/api/workers/{id}/registration`，提交当前 `revision` 与 `"antigravity_mcp": true`。保留原实例凭据和模型，不旋转平台 Key。陈旧版本和非排空变更均拒绝。
2. 在该实例启用 `NORA_AGY_MCP_TOOLS=1` 并重启 Runner。两端能力属于注册身份的一部分，必须匹配才能通过心跳和接收请求。核实在线、健康、账号和授权清单再解除排空。回退时先排空，使用最新版本号关闭授权，再关闭实例开关。降级网关前先撤销新字段。
3. 客户端发送稳定的 `Thread-Id`、`stream: true` 和 1 至 16 个不同名称的普通 `function` 声明。工具选择留空或使用 `auto`。参数定义顶层为对象。客户端收到完整的 `function_call` 后，校验工具名称和参数，在本机审批和执行。
4. 保持模型、线程、工具列表和历史不变。在 `input` 末尾追加该调用和匹配的 `function_call_output`。每次只交回一项非空文本，至多 8,192 字节。若再次收到调用，保留之前的调用与结果并继续追加。任务最多 8 次交接，总时限 10 分钟，每次调用从 Runner 发出起最多等待 15 秒。

例如一次查询文件再跑测试的任务依次发出三个请求。

| 请求 | 保留的 input | 新增项 | 对应的输出 |
| --- | --- | --- | --- |
| 1 | 无 | 用户指令 | 调用 A，查询文件 |
| 2 | 请求 1 的全部输入 | 调用 A 和 A 的结果 | 调用 B，运行测试 |
| 3 | 请求 2 的全部输入 | 调用 B 和 B 的结果 | 最终答案 |

每一步在原进程上等待，不向上游重放此前的客户端历史。CLI 收到结果后可以继续推理。若下一次工具请求先到，Runner 等待 CLI 标准输出对上一条回执的确认，最长 2 秒。确认不符、取消或超时都停止交接，客户端不会收到下一次调用。网关按作用域和有序调用 ID 的摘要选回原注册实例，Runner 对每次新增交接验证此前完整请求摘要。客户端不得在交接途中插入用户消息或改写之前的结果。任务结束后不接受继续向已完成的工具历史追加消息。这里不提供多个工具并发执行或原子批处理。CLI 可能在暴露批量中的第二个调用前已交出第一个，客户端仍需对每次执行自行审批。

工具结果超过 8,192 字节、为空或与原调用不符时，Runner 在交付前拒绝。本次挂起可在剩余期限内更正，拒绝不会重置计时器。正常交付后禁止再次提交。若发出调用时客户端已断开，网关不会发布可回填记录，仍会保留最多 15 秒的占位，避免把无关请求派给可能在等待的进程。

只需生成文本时请省略工具声明。声明工具后，中间回答可能成为下一次调用的前言。适配器只在终态确认后一次发出最终正文。即使没有实际调用，正文也会等待终态。客户端首字和工具发出时间分开计量，只有一个增量时无可见流式 TPS。CLI 的累计用量仅在最终请求计一次，前序请求缺失的用量不填零。

### 如何验证调用

- 每个工具任务使用临时 HOME、独立 CLI 进程和仅监听回环地址的 [MCP HTTP 端点](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)。仅为本任务生成随机认证头，拒绝浏览器 Origin、额外服务器和未声明的工具。代理只提供声明及回传，不在远端执行用户函数。
- 受限钩子通过私有管道接收 `PreToolUse`。检查会话、步骤、声明名和参数，保留原生调用 ID。MCP `tools/call` 还要独立匹配会话与参数。JSON-RPC 请求号仅用于回复 CLI，不能当作客户端调用 ID。普通回答不会被解析成工具请求。
- 网关按作用域和顺序累计的调用 ID 摘要绑定原注册实例。回填核对原始历史、参数、登录身份和单次使用状态。CLI 的工具完成事件、步骤、回执和回答终态都必须吻合。工具阶段的模型前言不会混入回填历史。取消、超时或失败回收进程，等待期间其他任务不能复用该槽位。
- 真实 CLI 与模拟上游在 Linux 1.6.4 断网容器、macOS 1.6.7 受限环境中分别验证了原生 ID 和随机回执。生产版本仍锁定 1.6.4。复测入口为 `TestAntigravityOfflineCLIMCP`，与下文回环使用相同环境。[线上结果](coding-mcp.md)与原先的[编程基线](coding-comparison.md)分开记录。

## 默认文本模式的既有对照

以下记录没有加载 MCP 桥接器，验证普通标准输入为何无法承载原生回执。

### 回环结果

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

### 错误和复测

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
    -test.run '^TestAntigravityOffline' -test.v
)
```

未配置 CLI 路径时会跳过[真实 CLI 回环](../internal/textcli/antigravity_offline_test.go)。另有[流解析](../internal/textcli/antigravity_stream_test.go)和[复用进程](../internal/textcli/antigravity_process_test.go)的独立回归测试。
