# NoraAPI

[![CI](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml/badge.svg)](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml)

NoraAPI 让本地编程助手通过平台 API Key 和 Base URL 访问所属席位的 CLI 实例。用户继续在本机处理文件、工具权限和对话。常驻 Runner 负责在独立环境内调用官方 CLI。

[架构 RFC](docs/architecture.md) · [部署与运维](deploy/README.md) · [管理 API](docs/control-plane.md) · [管理台组件来源](web/THIRD_PARTY.md)

![NoraAPI 控制台，使用本机模拟 Worker](docs/images/console.png)

[移动端](docs/images/mobile.png) · [登录](docs/images/login.png) · [席位](docs/images/seats.png)

## 本地演示

需要 Go 1.25+ 和 Node.js 24。以下命令启动真实网关和两个回环模拟 Worker，使用一次性演示密钥，无需订阅。

```sh
npm ci --prefix web
npm run build --prefix web
go run ./cmd/demo
```

打开 [本地管理台](http://127.0.0.1:8181/admin/)，输入终端输出的 Operator 值。将终端输出的 Client 值设为 NORA_DEMO_CLIENT 后测试 SSE。两个实例共用一个并发名额。可以排空其中一个实例，再发请求观察调度结果。

```sh
curl -N http://127.0.0.1:8181/v1/responses \
  -H "Authorization: Bearer $NORA_DEMO_CLIENT" \
  -H 'Content-Type: application/json' \
  -d '{"model":"demo","input":"hello","stream":true}'
```

真实 CLI 的配置见[部署说明](deploy/README.md)。

## 请求路径

```mermaid
flowchart LR
  C[本地 Codex] <-->|Responses · SSE| G[Gateway]
  G --> S[Scheduler]
  S -->|席位 A| A[Pod · Runner + CLI]
  S -->|席位 A| B[Pod · Runner + CLI]
  S -->|席位 B| D[Pod · Runner + CLI]
  A & B & D --> U[官方服务]
  O[管理台] -->|独立运维令牌| G
```

| 边界 | 首版实现 |
| --- | --- |
| 客户端 | `GET /v1/models`、`POST /v1/responses`，JSON 或 SSE。Codex 尝试 WebSocket 时返回 426，引导回退到 HTTP |
| 调度 | 先匹配平台 Key 所属席位和模型，再选择健康、未排空、空闲的实例。有界 FIFO 队列跳过暂不可执行的请求。席位共享并发上限，各实例同时处理一条请求 |
| 会话 | 同一席位、模型和原生线程的请求串行，优先返回原实例。缺少原生标识时独立处理。首版要求每次携带完整历史，网关不存聊天内容 |
| 执行 | 每轮使用独立临时目录和 Codex App Server 隔离线程。通过受支持的 CLI 登录核对 ChatGPT 账号，登录状态留在 Worker。进程组随取消终止，不自动重放已派发请求 |
| 工具 | 将客户端声明的函数及命名空间映射为隔离动态工具。收到结构化调用时中断远端，将原调用 ID 交还客户端，本机执行后通过下一次请求返回结果 |
| 管理 | React、Tailwind、Shadcn Admin。总览、实例、席位、筛选、排空、恢复和额度暂停状态 |

**当前边界**　首个适配器为 Codex。依赖实验性 CLI 协议。支持文本和每轮一个客户端工具调用，托管搜索不可用，自定义工具输入以字符串封装，未提供完整语法约束。尚未支持所有 Responses 参数、服务端会话引用、原生 WebSocket、其他厂商 CLI 或多网关协调。容量取决于实际席位及资源。只向对应使用者分配获准的席位。

## 验证

```sh
go vet ./...
go test -race ./...
go test -bench=Admission -benchmem ./internal/scheduler
NORA_OFFLINE_TEST=1 go test -race -run TestOfflineCLI -count=1 ./internal/codex
```

最后一项需要 macOS、Codex CLI 0.179.0 和系统 sandbox-exec。真实本地 Codex 通过网关向独立 Runner 发请求，本机读取临时 README，模拟上游验证工具结果、调用 ID、全量历史和跨会话隔离。它不验证真实订阅扣费、生产吞吐或在线厂商兼容性。

浏览器测试使用已启动的演示服务和本机 Chrome。把演示 Operator 值设置为 NORA_DEMO_TOKEN，执行 `BROWSER_CHANNEL=chrome npm --prefix web run test:e2e`。CI 自动创建演示环境并检查两个镜像。
