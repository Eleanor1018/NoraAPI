# NoraAPI

[![CI](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml/badge.svg)](https://github.com/Eleanor1018/NoraAPI/actions/workflows/ci.yml)

NoraAPI 让本地编程助手通过一个平台 API Key 和 Base URL 访问已授权的模型。Gateway 可以直接连接模型 API，也可以把请求调度到运行官方 Codex、Claude Code、Gemini CLI 或 Antigravity CLI 的独立 Runner。文件、工具执行和审批留在用户电脑上。

[架构 RFC](docs/architecture.md) · [核心能力路线图](docs/core-roadmap.md) · [部署与运维](deploy/README.md) · [管理 API](docs/control-plane.md) · [管理台组件来源](web/THIRD_PARTY.md)

![NoraAPI 概览，使用离线样本展示趋势](docs/images/console.png)

[运维监控](docs/images/operations.png) · [添加后端](docs/images/backend.png) · [签发密钥](docs/images/keys.png) · [移动端](docs/images/mobile.png) · [登录](docs/images/login.png) · [席位](docs/images/seats.png)

## 选择部署方式

| 目标 | 入口 |
| --- | --- |
| 从空网关开始，在管理台创建后端和签发密钥 | [SQLite、PostgreSQL 与 Docker](deploy/README.md#从管理台开始) |
| 用平台 Key 在本机运行 Codex | [连接专用 Runner 与真实账号测试](deploy/README.md#用管理台接通-codex) |
| Antigravity CLI、Claude Code 调用 Luna | [原生协议接入 Codex Runner](deploy/README.md#原生协议接入-codex-runner) |
| Antigravity CLI 作为 Google 订阅后端 | [本机接入与缓存实测](docs/antigravity.md) |
| Claude Code、Gemini CLI | [原生客户端与后端 CLI](deploy/README.md#claude-code-和-gemini-cli) |
| 只有上游 API Key | 编译 `go build -o bin/nora-gateway ./cmd/gateway`，参考 [API 单机部署](deploy/README.md#仅使用-api) |
| 在服务器登录 Codex，客户端使用平台 Key | [Linux 与 macOS](deploy/README.md#linux-与-macos-本机启动) · [Windows](deploy/README.md#windows-原生-runner) |
| 家用主机主动接入，按模型选择 CLI 或 API | [反向连接与混合部署](deploy/README.md#反向连接与混合部署) |
| 使用容器 | [Docker Compose](deploy/README.md#docker-compose) · [Kubernetes](deploy/README.md#kubernetes) |

## 本地演示

需要 Go 1.25+ 和 Node.js 24。以下命令启动真实网关、两个回环模拟 Runner 和一个待接入的模拟 API，使用一次性演示密钥，无需订阅。

```sh
npm ci --prefix web
npm run build --prefix web
go run ./cmd/demo
```

要用邮箱和密码登录，可先[设置本地管理员账号](docs/control-plane.md#设置管理员账号)，再启动演示程序。账号模式下终端不会输出演示令牌。

默认演示模式下，打开 [本地管理台](http://127.0.0.1:8181/admin/)，输入终端输出的 Operator 值。将终端输出的 Client 值设为 NORA_DEMO_CLIENT 后测试 SSE。两个实例共用一个并发名额。可以排空其中一个实例，再发请求观察调度结果。

```sh
curl -N http://127.0.0.1:8181/v1/responses \
  -H "Authorization: Bearer $NORA_DEMO_CLIENT" \
  -H 'Content-Type: application/json' \
  -d '{"model":"demo","input":"hello","stream":true}'
```

在管理台打开“工作实例”，点“添加后端”，选择 `demo-api` 并确认。接着可以用同一个平台 Key 验证 Chat Completions 直连。

```sh
curl -N http://127.0.0.1:8181/v1/chat/completions \
  -H "Authorization: Bearer $NORA_DEMO_CLIENT" \
  -H 'Content-Type: application/json' \
  -d '{"model":"demo-chat","messages":[{"role":"user","content":"hello"}],"stream":true}'
```

## 账号与订阅

打开 **账号与订阅** 接入 Codex、Claude Code、Gemini CLI 或 Antigravity CLI，按实例、厂商和状态筛选，查看登录、套餐、配置模型和额度窗口。厂商没有提供的字段显示未知。运行期间登录失效、账号不符或上游明确禁止普通用量时，调度器会跳过该实例。登录凭据仍由官方 CLI 保管。[状态与恢复](docs/control-plane.md#账号与订阅)

## 使用日志

在 **概览** 查看请求、完成率、已知 Token 和当前并发。在 **运维监控** 对照首输出、排队和总耗时的分位数，查看失败原因与实例负载。[指标口径](docs/control-plane.md#概览与运维监控)

概览、运维监控和 **使用日志** 共用时间选择器。点击「查看日志」会沿用看板时段。日志也可只设起点或终点，或用客户端响应头中的 `X-Request-ID` 定位一次推理。可以按模型、席位、密钥和后端筛选，查看排队、首字、总耗时以及实际报告的用量。流式请求分别记录 HTTP 状态和模型终态。最近 4096 条脱敏记录支持[查询和跨重启恢复](docs/control-plane.md#使用日志)。

![使用日志，按请求查看 Runner 与 API 的结果和用量](docs/images/requests.png)

## 请求路径

```mermaid
flowchart LR
  C[本地 Harness] <-->|平台 Key + Base URL| G[Gateway]
  G --> S[Scheduler]
  S --> B[Backend Registry]
  B -->|HTTP 或反向连接| R[Runner + 官方 CLI]
  B -->|上游 Key| A[兼容模型 API]
  R --> U[官方服务]
  O[管理台] -->|管理会话或运维令牌| G
  G -->|控制配置与脱敏日志| D[(SQLite / PostgreSQL)]
```

| 边界 | 当前实现 |
| --- | --- |
| 客户端 | `GET /v1/models`、`POST /v1/responses`、`POST /v1/chat/completions`、Anthropic Messages、Gemini generateContent，JSON 或 SSE。[Responses WebSocket](docs/responses-websocket.md) 按轮调度，未升级的普通 GET 返回 426 |
| 路由 | 按平台 Key 所属席位、模型和协议授权。禁止同一公开模型混用 CLI 与付费 API，不自动切换或重放 |
| 调度 | 共享席位并发上限，CLI 单实例单并发，API 多并发、令牌桶限速与独立冷却。有界排队，健康探测、排空和会话亲和 |
| 会话 | 同一席位、模型和线程串行，缺少会话标识时独立调度。每次携带完整历史，网关不持久化聊天正文。可选 [Codex 进程和线程复用](docs/luna-cache.md) |
| CLI | Runner 用专用状态目录和每轮独立临时目录运行 Codex App Server。客户端执行获批的本地工具。支持 HTTP 直达与主动回连 |
| API | 支持 Responses、Chat Completions、Anthropic Messages 和 Gemini generateContent。模型别名、同步流式响应、用量和工具事件透传 |
| 管理 | React、Tailwind、Shadcn Admin。管理 CLI 订阅，新建席位、调整席位并发、添加 Runner 和 API 后端，签发和吊销密钥，激活、排空和恢复实例 |

**持久化**　用 `-config deploy/control.json -db /path/to/nora.db` 启动，或改用 `NORA_DATABASE_URL` 连接 PostgreSQL。两者均需独立、固定的 `NORA_MASTER_KEY`。管理配置加密保存，平台 Key 只留摘要。未指定数据库时使用内存，重启丢失管理端变更。只运行一个活跃网关。

**调度与订阅**　工作实例可以配置[优先级、权重和订阅额度保留线](docs/control-plane.md#实例调度)。使用日志显示选路和转派原因。一个专用登录可以[授权多个模型](docs/runner-models.md)，共用同一个 Runner 的容量。

**兼容范围**　Codex Runner 使用实验性 App Server 协议，支持 Responses、Anthropic Messages 和 Gemini generateContent 的文本、流式输出和每轮一个客户端工具调用。Claude、Gemini Runner 支持[专用订阅登录](deploy/README.md#接入-claude-和-gemini-订阅)或独立 API Key，Antigravity Runner 使用 [Google 订阅](docs/antigravity.md)。三者均支持 Responses 纯文本。订阅模式还开放[原生文本入口](docs/native-protocols.md)，Claude 对应 Messages，Gemini 和 Antigravity 对应 generateContent。Claude Code 2.1.309 可单独启用 [Messages 单函数交接](docs/claude-tools.md)，默认关闭，已用真实 CLI 和模拟上游验证。[Antigravity](docs/antigravity-tools.md) 可在双端显式启用 Responses 流式多函数串行交接。[Gemini CLI](docs/gemini-tools.md) 订阅后端只接收文本。完整原生工具事件走对应的直连 API。暂不支持通用协议互转、托管搜索、服务端会话存储或多网关协调。示例只面向本人或具有独立授权的席位。

## 验证

```sh
go vet ./...
go test -race ./...
go test -bench=Admission -benchmem ./internal/scheduler
NORA_OFFLINE_TEST=1 go test -race -run TestOffline -count=1 ./internal/codex
NORA_NATIVE_TEST=1 go test -race -run TestOfflineNative -count=1 ./internal/gateway
```

最后两项需要 macOS 和系统 sandbox-exec，分别使用 Codex CLI 0.179.0，以及 Claude Code 2.1.309 和 Gemini CLI 0.74.1。真实本地 Codex 分别通过纯 API 和独立 Runner 两条链路读取本机临时 README，模拟上游验证工具结果和调用 ID。Runner 路径还检查完整历史和跨会话隔离。Claude 与 Gemini 分别在客户端和服务端执行真实 CLI，使用回环模拟上游。以上测试不使用真实订阅或付费 API。生产吞吐、具体模型权限和厂商计费需要另行验收。

浏览器测试使用已启动的演示服务和本机 Chrome。把演示 Operator 值设置为 NORA_DEMO_TOKEN，执行 `BROWSER_CHANNEL=chrome npm --prefix web run test:e2e`。CI 自动创建演示环境并检查网关、三种 Runner 镜像及持久卷恢复。
