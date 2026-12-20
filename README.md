# NoraAPI

[![CI](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml/badge.svg)](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml)

NoraAPI 让本地编程助手通过一个平台 API Key 和 Base URL 访问已授权的模型。Gateway 可以独立连接模型 API，也可以把请求调度到运行官方 Codex CLI 的独立 Runner。文件、工具执行和审批留在用户电脑上。

[架构 RFC](docs/architecture.md) · [部署与运维](deploy/README.md) · [管理 API](docs/control-plane.md) · [管理台组件来源](web/THIRD_PARTY.md)

![NoraAPI 控制台，使用本机模拟 Runner 和 API 后端](docs/images/console.png)

[移动端](docs/images/mobile.png) · [登录](docs/images/login.png) · [席位](docs/images/seats.png)

## 选择部署方式

| 目标 | 入口 |
| --- | --- |
| 只有上游 API Key | 编译 `go build -o bin/nora-gateway ./cmd/gateway`，参考 [API 单机部署](deploy/README.md#仅使用-api) |
| 在服务器登录 Codex，客户端使用平台 Key | [Linux 与 macOS](deploy/README.md#linux-与-macos-本机启动) · [Windows](deploy/README.md#windows-原生-runner) |
| 家用主机主动接入，按模型选择 CLI 或 API | [反向连接与混合部署](deploy/README.md#反向连接与混合部署) |
| 使用容器 | [Docker Compose](deploy/README.md#docker-compose) · [Kubernetes](deploy/README.md#kubernetes) |

## 本地演示

需要 Go 1.25+ 和 Node.js 24。以下命令启动真实网关和两个回环模拟 Runner 和一个待接入的模拟 API，使用一次性演示密钥，无需订阅。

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

在管理台点“添加后端”，选择 `demo-api` 并确认。接着可以用同一个平台 Key 验证 Chat Completions 直连。

```sh
curl -N http://127.0.0.1:8181/v1/chat/completions \
  -H "Authorization: Bearer $NORA_DEMO_CLIENT" \
  -H 'Content-Type: application/json' \
  -d '{"model":"demo-chat","messages":[{"role":"user","content":"hello"}],"stream":true}'
```

## 请求路径

```mermaid
flowchart LR
  C[本地 Harness] <-->|平台 Key + Base URL| G[Gateway]
  G --> S[Scheduler]
  S --> B[Backend Registry]
  B -->|HTTP 或反向连接| R[Runner + Codex CLI]
  B -->|上游 Key| A[兼容模型 API]
  R --> U[官方服务]
  O[管理台] -->|独立运维令牌| G
```

| 边界 | 当前实现 |
| --- | --- |
| 客户端 | `GET /v1/models`、`POST /v1/responses`、`POST /v1/chat/completions`，JSON 或 SSE。Codex 尝试 WebSocket 时返回 426，引导回退到 HTTP |
| 路由 | 按平台 Key 所属席位、模型和协议授权。禁止同一公开模型混用 CLI 与付费 API，不自动切换或重放 |
| 调度 | 共享席位并发上限，CLI 单实例单并发，API 多并发、令牌桶限速与独立冷却。有界排队，健康探测、排空和会话亲和 |
| 会话 | 同一席位、模型和线程串行，缺少会话标识时独立调度。每次携带完整历史，网关不持久化聊天正文 |
| CLI | Runner 用专用状态目录和每轮独立临时目录运行 Codex App Server。客户端执行获批的本地工具。支持 HTTP 直达与主动回连 |
| API | 兼容原生 Responses 或 Chat Completions 的 Bearer Key 上游。模型别名、同步流式响应、用量和工具事件透传 |
| 管理 | React、Tailwind、Shadcn Admin。按类型、状态、席位和提供方筛选，激活预授权条目，排空或恢复，查看并发与近期活动 |

**当前边界**　单网关、静态预授权清单。管理台操作保存在内存中。CLI 路径目前只支持 Codex，依赖实验性协议，支持文本与每轮一个客户端工具调用。尚未支持托管搜索、完整自定义工具语法和所有 Responses 参数。直连路径不做跨协议翻译。未提供原生 Anthropic Messages、Gemini 协议、客户端 WebSocket、服务端会话存储或多网关协调。

## 验证

```sh
go vet ./...
go test -race ./...
go test -bench=Admission -benchmem ./internal/scheduler
NORA_OFFLINE_TEST=1 go test -race -run TestOffline -count=1 ./internal/codex
```

最后一项需要 macOS、Codex CLI 0.179.0 和系统 sandbox-exec。真实本地 Codex 分别通过纯 API 和独立 Runner 两条链路读取本机临时 README，模拟上游验证工具结果和调用 ID。Runner 路径还检查完整历史和跨会话隔离。测试不使用真实订阅或付费 API。生产吞吐、具体模型权限和厂商计费需要另行验收。

浏览器测试使用已启动的演示服务和本机 Chrome。把演示 Operator 值设置为 NORA_DEMO_TOKEN，执行 `BROWSER_CHANNEL=chrome npm --prefix web run test:e2e`。CI 自动创建演示环境并检查两个镜像。
