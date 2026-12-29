# 部署与运维

单席位 Codex 测试环境可用[分机部署](edge/README.md)。网关与 Runner 独立启动，外部仅能访问模型接口和指定实例的回连路径。

**回退保护**　升级前停写，备份引导清单和数据库，主密钥分开保存。使用项目、限权密钥或新版渠道后，控制状态写入 v2 格式，旧网关不能读取。早期开发版可能还没有此保护。禁止让旧网关直接连接升级过的库。回退须先关闭外部流量、恢复升级前的备份，核对暂停状态、撤销和轮换可能重新生效的 Key 后再开放。

**升级顺序**　先升级 Gateway，再逐个排空并更新 Runner。回退旧版前先排空 Claude 和 Gemini 订阅并备份数据库。旧版只能识别 Codex 暂停，不能恢复新增的订阅配置。新网关兼容仅上报身份的旧实例。过渡版本 `49283f9` 无法识别新版 Runner 的 `unconfirmed` 状态，会将该实例标为离线。

先选一种运行方式。在仓库根目录执行示例。所有清单均使用环境变量名称引用凭据，客户端使用平台 Key、对应协议的网关地址和公开模型名。示例模型用于演示，请按客户端支持的模型和实际授权调整。

| 使用场景 | 启动组件 | 清单 |
| --- | --- | --- |
| 已有兼容的模型 API Key | 一个 Gateway | [api.json](api.json) |
| 已登录的官方 Codex CLI | Gateway 和 HTTP Runner | [gateway.json](gateway.json) |
| 个人电脑主动接入网关，同时按需使用付费 API | Gateway 和反向连接的 Runner | [mixed.json](mixed.json) |
| 单机容器 | 两个独立镜像 | [compose.yaml](compose.yaml) · [docker.json](docker.json) |
| 集群 | Gateway 和单实例服务 | [kubernetes.yaml](kubernetes.yaml) |

从 v0.3 升级时，旧 `workers` 条目仍按 Codex HTTP Runner 加载。将 `noraapi -mode gateway`、`noraapi -mode runner`、`noraapi -mode verify` 分别换成 `nora-gateway`、`nora-runner`、`nora-runner -verify`。Runner 的默认端口为 8090。镜像和 Kubernetes 清单一起更新。

## 从管理台开始

第一次部署推荐空清单、一个 Gateway 和 SQLite。若需使用邮箱和密码登录网页，请在启动前[设置本地管理员账号](../docs/control-plane.md#设置管理员账号)。生产环境将运维令牌和数据库主密钥分别保存在密码管理器或 Secret 服务。以下示例使用独立的本机私有目录保存两个随机值，重复启动时沿用原值。请避免在已丢失密钥的旧数据库上重新生成主密钥。

```sh
umask 077
state="$HOME/.local/share/noraapi/gateway"
mkdir -p "$state"
test -f "$state/admin" || openssl rand -hex 32 > "$state/admin"
test -f "$state/master" || openssl rand -hex 32 > "$state/master"
export NORA_ADMIN_KEY="$(cat "$state/admin")"
export NORA_MASTER_KEY="$(cat "$state/master")"
```

选择一种启动方式，默认只向本机开放 8080。异地访问建议将管理端口通过 SSH 转发。将模型入口挂到 HTTPS 反向代理时，限制管理路径的访问并关闭流式响应缓冲。务必保护运维令牌，持有者可以指定网关出站地址。

```sh
# 本机编译
npm ci --prefix web && npm run build --prefix web
go build -o bin/nora-gateway ./cmd/gateway
bin/nora-gateway -config deploy/control.json -db "$state/nora.db"
```

```sh
# 或者用 Docker Compose，数据库保存在 control_state 命名卷中
docker compose -f deploy/control.compose.yaml up -d --build
```

1. 打开 [管理台](http://127.0.0.1:8080/admin/)，用 `$state/admin` 中的值登录。顶部存储类型应为 SQLite 或 PostgreSQL。显示“内存”时重启会丢失控制台变更。
2. 在“席位”中创建 `seat-a`，从并发 1 开始。一个席位对应同一授权边界，可供本人的多个设备使用。
3. 在“工作实例 → 添加后端”选择 Runner 或 API。Runner 需要保存独立令牌、设置相同的实例 ID、席位、提供方和模型。API 需要填写对应协议、完整版本地址和上游密钥。详情见[管理接口](../docs/control-plane.md)。
4. 在“密钥”中为每台电脑签发独立的平台 Key，立即保存。公开客户端只接触平台 Key 和网关地址。模型名须与该席位下的公开模型一致。

**PostgreSQL**　设置 `NORA_DATABASE_URL` 为专用数据库的连接串，去掉 `-db`。使用直连或会话池，连接远端时校验服务器证书。切换数据库不会自动迁移已有数据。SQLite 与 PostgreSQL 只允许一个活跃网关，更新时先停止旧实例。数据库保存加密的控制配置，主密钥使用独立的 64 位十六进制值。备份时停止网关并同步保存引导清单，主密钥分开备份。恢复旧快照可能恢复已吊销的 Key，重新开放访问前先复核。详见[配置与恢复](../docs/architecture.md#控制面变更)。

## 用管理台接通 Codex

在管理台添加反向 Runner，例如实例 `codex-0`、席位 `seat-a`、提供方 `codex`、模型 `gpt-6-sol`。实际模型取决于账号权限。通过私密环境变量将 Runner Token 注入 `NORA_WORKER_KEY`。以下命令在安装了官方 CLI 的 Runner 主机执行。由账号所有者使用专用目录登录，邮箱与该登录身份一致。

```sh
go build -o bin/nora-runner ./cmd/runner
export CODEX_HOME="$HOME/.local/share/noraapi/codex-0"
mkdir -p "$CODEX_HOME" && chmod 700 "$CODEX_HOME"
export NORA_ACCOUNT_EMAIL='owner@example.org'
export NORA_WORKER_ID=codex-0 NORA_SEAT=seat-a NORA_MODEL=gpt-6-sol
: "${NORA_WORKER_KEY:?supply this runner token}"
codex -c 'cli_auth_credentials_store="file"' login
bin/nora-runner -verify
bin/nora-runner -connect http://127.0.0.1:8080
```

Codex 的 `-verify` 会通过官方 CLI 检查账号并查询默认限额窗口，不生成内容。网络不可用或未取到有效快照时检查不通过，先核对网络和 CLI 版本。账号额度耗尽本身不要求重新登录。无桌面服务器可用 `codex -c 'cli_auth_credentials_store="file"' login --device-auth`。异机回连改用网关 HTTPS 根地址。等待后台显示实例健康。可在启动常驻 Runner 前执行一次真实验收，脚本会签发临时平台 Key、重启临时 SQLite 网关、通过客户端本地工具读取随机标记并核对最终回答。它会消耗真实模型额度。

```sh
NORA_LIVE_TEST=1 go test -count=1 -v -run '^TestLiveCLI$' ./internal/codex
```

客户端在另一个终端或电脑运行，使用管理台签发的平台密钥。下例为客户端单独建立配置目录，保留原来的桌面登录。若使用 SSH 端口转发，可保留回环地址。交互模式首次使用 API Key 时可用官方 `codex login --with-api-key` 从标准输入登录一次。

```sh
export CODEX_HOME="$HOME/.local/share/noraapi/client"
mkdir -p "$CODEX_HOME" && chmod 700 "$CODEX_HOME"
: "${NORA_CLIENT_KEY:?supply the issued platform key}"
printf '%s' "$NORA_CLIENT_KEY" | codex -c 'cli_auth_credentials_store="file"' login --with-api-key
codex -m gpt-6-sol -c 'cli_auth_credentials_store="file"' -c 'openai_base_url="http://127.0.0.1:8080/v1"'
```

## 原生协议接入 Codex Runner

同一个订阅 Runner 可以接收 Codex、Antigravity CLI 和 Claude Code 的请求。注册时保留 `provider=codex`、`protocol=responses` 和一个公开模型名。网关按入口识别客户端，复用同一份模型权限、席位和订阅。API 直连渠道仍按原生协议转发。

先将平台 Key 放入当前终端的 `NORA_CLIENT_KEY`。下面的 `NORA_ORIGIN` 必须是受信任的 HTTPS 网关根地址，不含 `/v1`。反向代理需开放[示例中的精确路径](edge/nginx.conf.example)，保留 SSE 和查询参数，禁用响应缓冲。示例中的模型可替换为本席位已授权的名称。

```sh
: "${NORA_CLIENT_KEY:?请先设置平台 Key}"
NORA_ORIGIN=https://api-test.example.com
NORA_MODEL=gpt-5.6-luna

# Antigravity CLI 1.6.4，仅本次运行启用 Gemini API 模式
GEMINI_API_KEY="$NORA_CLIENT_KEY" GOOGLE_GEMINI_BASE_URL="$NORA_ORIGIN" \
  agy --no-server --settings '{"modelProvider":"gemini"}' \
  --model "gemini-api://$NORA_MODEL" -p 'Reply with OK'

# Claude Code 2.1.309
ANTHROPIC_API_KEY="$NORA_CLIENT_KEY" ANTHROPIC_BASE_URL="$NORA_ORIGIN" \
  claude --bare --no-session-persistence --strict-mcp-config \
  --model "$NORA_MODEL" --effort low -p 'Reply with OK'
```

Antigravity CLI 在有自定义地址时使用 `gemini-api://模型名`，不要再将地址写入模型名。桌面版的个人 Google AI Studio 密钥入口不能设置自定义地址。Claude Code 可能提示无法识别这个模型的上下文窗口。使用独立终端，避免同时设置其他认证头。Codex 客户端继续使用 `$NORA_ORIGIN/v1`。

**边界**　客户端提供完整历史。支持系统指令、文本、客户端函数声明、单轮一个工具调用及下一轮工具结果。需要审批的操作仍在本机确认。图片、托管搜索、强制工具选择、结构化输出及原生精确计数不在支持范围内。Gemini 的温度、Top-P、Top-K、随机种子和重复惩罚只校验格式与范围。采样策略与输出上限由 CLI 控制，不保证固定种子可复现。非空的 Gemini 安全策略无法映射，请求会被拒绝。网关不合成思考签名。原生格式的错误不会泄露上游原文。

在 macOS 安装这两款 CLI 后，执行 `NORA_BRIDGE_TEST=1 go test -race -count=1 -run '^TestOfflineBridgeCLI$' ./internal/gateway`。测试在临时目录使用回环模拟 Runner，检查真实客户端能否读取本机随机标记并继续处理事件流。

## Claude Code 和 Gemini CLI

**原生 API 直连**　需要供应商原生能力时，使用管理台 API 后端。上游密钥只配置在网关。客户端变量中的 `NORA_CLIENT_KEY` 由后台签发。供应商地址带版本，客户端网关地址使用根地址。下例用回环地址或 SSH 转发，只在需要的客户端进程中设置变量。

| 客户端 | 协议 | 后端 Base URL | 网关调用 |
| --- | --- | --- | --- |
| Claude Code | `anthropic` | `https://api.anthropic.com/v1` | `/v1/messages` 与 `/v1/messages/count_tokens` |
| Gemini CLI | `gemini` | `https://generativelanguage.googleapis.com/v1beta` | `/v1beta/models/{model}:generateContent` 和 `:streamGenerateContent?alt=sse` |

```sh
ANTHROPIC_BASE_URL=http://127.0.0.1:8080 ANTHROPIC_API_KEY="$NORA_CLIENT_KEY" \
  claude --bare --model claude-sonnet-4-6 -p 'Hello'
```

Gemini CLI 0.74.1 在自定义地址下需要显式选用 API Key 认证。使用新建的客户端目录，在 `$HOME/.local/share/noraapi/gemini-client/.gemini/settings.json` 中设置 `{"security":{"auth":{"selectedType":"gemini-api-key"}}}`。在自己信任的项目内运行，首次进入时按官方 CLI 的提示确认目录信任。

```sh
GEMINI_CLI_HOME="$HOME/.local/share/noraapi/gemini-client" \
  GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8080 GOOGLE_GENAI_API_VERSION=v1beta \
  GEMINI_API_KEY="$NORA_CLIENT_KEY" gemini --model gemini-2.5-flash -p 'Hello'
```

### 接入 Claude 和 Gemini 订阅

先升级 Gateway。每个账号使用独立的 Runner、专用系统用户或容器，以及仅由该实例访问的私有目录。只为本人或有明确授权的席位部署。先核对[厂商授权范围](../docs/architecture.md#6订阅授权是独立的上线条件)。网页只登记实例，登录、重新授权和退出均在 Runner 主机完成。

1. 在「账号与订阅 → 接入订阅」选择提供方、席位、实例 ID 和公开模型。选「订阅登录」和「反向连接」，生成独立 Runner Token，保存在该实例的 Secret 中。CLI 接收的模型名等于公开模型名。
2. 在专用环境安装 Claude Code 2.1.309 或 Gemini CLI 0.74.1，编译 `go build -o bin/nora-runner ./cmd/runner`。将以下变量注入对应实例。以真实登录邮箱替换示例值，勿使用管理台的登录凭据。
3. 只运行该实例对应的登录命令。以下示例适用于 Linux 和 macOS。容器中的登录与服务进程使用同一用户和挂载点，持久目录归 UID 1000 所有，权限 0700。不要挂载个人主目录或共享系统钥匙串。

```sh
umask 077
unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN GEMINI_API_KEY GOOGLE_API_KEY GOOGLE_APPLICATION_CREDENTIALS
export NORA_AUTH_MODE=subscription NORA_SEAT=seat-a
export NORA_ACCOUNT_EMAIL='owner@example.org'
: "${NORA_WORKER_KEY:?supply this runner token}"
```

**Claude Code**

```sh
export NORA_WORKER_ID=claude-0 NORA_MODEL=claude-sonnet-4-6
export NORA_CLI_HOME="$HOME/.local/share/noraapi/claude-0"
mkdir -p "$NORA_CLI_HOME" && chmod 700 "$NORA_CLI_HOME"
CLAUDE_CONFIG_DIR="$NORA_CLI_HOME" claude auth login --claudeai
bin/nora-runner -provider claude -verify
bin/nora-runner -provider claude -connect http://127.0.0.1:8080
```

[Claude Code 登录检查](https://code.claude.com/docs/en/cli-reference)核对本机身份、登录方式、配置目录与可识别套餐。会话使用安全模式，禁用项目设置、工具、MCP 和历史持久化。登录检查无法证明当前模型权限或远端令牌仍有效。推理收到明确的身份拒绝后，后台本地检查不能恢复派单。请在专用目录重新登录并重启该 Runner。额度仅取实际任务明确返回的五小时和七日窗口，页面单独标注上报时间。请在厂商侧核实额外用量设置和账单。

**Gemini CLI**

```sh
export NORA_WORKER_ID=gemini-0 NORA_MODEL=gemini-2.5-flash
export NORA_CLI_HOME="$HOME/.local/share/noraapi/gemini-0"
mkdir -p "$NORA_CLI_HOME" && chmod 700 "$NORA_CLI_HOME"
GEMINI_CLI_HOME="$NORA_CLI_HOME" gemini
# 选择 Login with Google，完成登录后退出交互界面
bin/nora-runner -provider gemini -verify
bin/nora-runner -provider gemini -connect http://127.0.0.1:8080
```

使用[个人 Google 登录](https://geminicli.com/docs/get-started/authentication/)的默认文件存储。专用目录下应有 `.gemini`。只将登录文件路径交给官方 CLI，Runner 在新临时目录中核对 CLI 返回的当前邮箱与模型列表，强制个人登录并禁用按量超额。临时目录在任务结束后清理。刷新由 CLI 完成，刷新结果只留在当次临时目录。长期凭据轮换时需重新登录。需要额外 Google Cloud 项目、加密存储或组织策略的环境尚未验收。模型列出不能证明付费套餐或[可用额度](https://geminicli.com/docs/resources/quota-and-pricing/)。

**核验与恢复**

异机回连使用 HTTPS 网关根地址。若使用 HTTP 直达，改用 `-listen` 并限制私网访问。Docker 构建目标分别为 `runner-claude` 和 `runner-gemini`。登录时用 `--entrypoint claude` 或 `--entrypoint gemini` 开交互终端，另设与服务一致的 `CLAUDE_CONFIG_DIR` 或 `GEMINI_CLI_HOME`。

`-verify` 不发送推理。常驻服务在启动和空闲时检查，每次任务也会核对邮箱。账号异常会保留管理连接。先排空实例，等在途请求结束后停止该 Runner，在同一专用目录用官方 CLI 退出或重新登录，再运行 `-verify`，启动并确认身份正确后取消排空。若额度触发订阅暂停，核实实际额度后按厂商恢复。人工排空与额度暂停分别生效。

用获授权的平台 Key 在客户端执行下面的真实对话检查，会消耗上游用量。每个厂商分别验证，检查 `response.completed` 和管理台使用日志中的实例 ID。对照官方用量界面确认计费来源。排空该实例再重试，确认没有切换到按量路由。

```sh
: "${NORA_CLIENT_KEY:?supply the platform key}"
: "${NORA_MODEL:?supply the registered model name}"
curl -fsSN http://127.0.0.1:8080/v1/responses \
  -H "Authorization: Bearer $NORA_CLIENT_KEY" -H 'Content-Type: application/json' \
  -d "{\"model\":\"$NORA_MODEL\",\"input\":\"Reply OK\",\"stream\":true}"
```

### 后端 CLI 使用 API Key

在「工作实例 → 添加后端」选择 Runner、`claude` 或 `gemini` 和「API Key」。设置 `NORA_AUTH_MODE=api_key`，按提供方注入 `ANTHROPIC_API_KEY` 或 `GEMINI_API_KEY`，不要设置 `NORA_CLI_HOME`。同时设置 `NORA_WORKER_KEY`、`NORA_WORKER_ID`、`NORA_SEAT` 和 `NORA_MODEL`，沿用对应的启动命令并跳过登录。`-verify` 仅检查 CLI 和密钥格式。旧版 Claude、Gemini 注册默认为此方式。变更计费方式需另建公开路由。

CLI 使用 API Key 时通过 `/v1/responses` 接收文本对话。使用[独立订阅](../docs/runner-models.md)时，Claude 另可接收 Messages，Gemini 和 Antigravity 另可接收 generateContent。详见[原生文本入口](../docs/native-protocols.md)。这些路径使用临时工作目录，禁用远端工具。当前不支持发送工具、图片或推理强度。完整原生工具调用请选用本节开头的直连 API。

## 仅使用 API

只需要 Go 1.25+。API Key 由操作者从自己的密钥管理系统注入 `NORA_UPSTREAM_KEY`。下面的检查不消耗模型额度。启动成功、列出模型或看到“可调度”只能证明配置已加载。

```sh
go build -o bin/nora-gateway ./cmd/gateway
export NORA_ADMIN_KEY="$(openssl rand -hex 32)"
export NORA_CLIENT_KEY="$(openssl rand -hex 32)"
: "${NORA_UPSTREAM_KEY:?supply the upstream key separately}"
bin/nora-gateway -web='' -config deploy/api.json &
gateway_pid=$!
curl -fsS --retry 5 --retry-connrefused -H "Authorization: Bearer $NORA_CLIENT_KEY" \
  http://127.0.0.1:8080/v1/models
```

管理网页可选。运行 `npm ci --prefix web` 和 `npm run build --prefix web` 后去掉 `-web=''`。默认只监听回环地址。异地客户端可以先通过 SSH 隧道访问。对公网部署时为模型入口配置 HTTPS 和流式转发，管理入口只向运维网络开放。前端管理操作见 [控制面说明](../docs/control-plane.md)。

### 模型与路由

每个 `backends` 条目声明一个实例及一个公开模型。同一席位的同名模型只能绑定相同协议、类型、提供方和实际模型。不同计费路径使用独立名称。后端并发还受席位总并发限制。

- `kind: api` 使用 `base_url` 和 `secret_env`。地址包含供应商版本前缀，例如 `https://api.openai.com/v1`，不含最终操作路径。只允许 HTTPS，测试时可使用回环 IP 的 HTTP。直连仅发送服务端配置的供应商凭据。
- Codex 选 `protocol: responses`。使用 Chat Completions 的其他客户端选 `chat_completions`，访问 `POST /v1/chat/completions`。两种协议各走原生接口，网关不在二者之间翻译。
- `model` 是客户端可见名称。API 可用 `upstream_model` 指定实际模型。原生回复包括上游模型名、用量、工具调用标识。请为每个席位分配独立授权的上游项目，避免共用文件或检索资源。直连 Responses 强制 `store=false`，拒绝后台任务、存储提示与服务端会话引用。同步请求最长 10 分钟。
- `capacity` 是 API 最大在途数。`rpm` 是每分钟令牌补充量，省略或为 0 时不额外限速。429 触发单后端冷却，参考 Retry-After，默认一秒，上限一小时。连续三次不可用后暂停该后端 30 秒。不自动改用另一条计费路径，也不会重放已派发的请求。
- `pending: true` 在管理台列入“添加后端”。开启数据库后，激活操作跨重启生效。内存模式重启后按文件恢复。密钥即使处于待接入状态也需在启动前注入。所有凭据均需独立，平台、运维和 Runner 密钥至少 32 字符，上游密钥使用供应商给定格式。

## Linux 与 macOS 本机启动

使用 Go 1.25+、Node.js 24 和已安装的 Codex CLI。以下示例在仓库根目录执行。请在空的专用目录中以预期席位登录，不复制个人登录目录，也不要把订阅令牌交给网关。

```sh
npm ci --prefix web
npm run build --prefix web
go build -o bin/nora-gateway ./cmd/gateway
go build -o bin/nora-runner ./cmd/runner

export NORA_WORKER_KEY="$(openssl rand -hex 32)"
export NORA_ADMIN_KEY="$(openssl rand -hex 32)"
export NORA_CLIENT_KEY="$(openssl rand -hex 32)"
```

在 Runner 所在环境单独配置以下变量。实例 ID、席位和模型与 [清单](gateway.json) 一致。请将邮箱替换成该席位实际的 ChatGPT 登录邮箱，并选择拥有使用权限的模型。

```sh
export CODEX_HOME="$PWD/.state/codex-0"
mkdir -p "$CODEX_HOME"
chmod 700 "$CODEX_HOME"
export NORA_ACCOUNT_EMAIL='owner@example.org'
export NORA_WORKER_ID=codex-0 NORA_SEAT=seat-a NORA_MODEL=gpt-5.4
codex -c 'cli_auth_credentials_store="file"' login --device-auth
bin/nora-runner -verify
env -u NORA_ADMIN_KEY -u NORA_CLIENT_KEY -u NORA_UPSTREAM_KEY bin/nora-runner -listen 127.0.0.1:8090 &
runner_pid=$!
```

登录和令牌续期由官方 CLI 处理。只在本人或已授权席位上运行。请勿在该状态目录启用额外的模型提供方、插件、MCP 服务或用户脚本。生产环境应使用专属操作系统用户和隔离卷。

```sh
env -u CODEX_HOME -u NORA_ACCOUNT_EMAIL bin/nora-gateway -config deploy/gateway.json &
gateway_pid=$!
curl -fsS -H "Authorization: Bearer $NORA_ADMIN_KEY" http://127.0.0.1:8080/admin/api/status
```

待目标实例健康后，客户端使用平台密钥及网关地址。以下命令会发起真实模型请求，消耗当前席位额度。示例通过单独的客户端目录避免改动桌面登录状态。

```sh
CODEX_HOME="$PWD/.state/client" CODEX_API_KEY="$NORA_CLIENT_KEY" \
  codex exec -m gpt-5.4 -c 'openai_base_url="http://127.0.0.1:8080/v1"' '用一句话介绍这个项目。'
```

访问 [管理台](http://127.0.0.1:8080/admin/) 使用 NORA_ADMIN_KEY。停止本机进程可执行 `kill "$gateway_pid" "$runner_pid"`。生产环境将三类密钥分别注入，避免写入日志或命令历史。密钥至少 32 字符，必须互不相同。

## 反向连接与混合部署

[mixed.json](mixed.json) 同时声明 CLI 模型 `gpt-5.4` 和待接入的 API 模型 `paid-gpt`。纯反向 Runner 可以删除清单中的 API 条目并省略上游密钥。先在网关侧按清单注入运维、平台、Runner 和 API 密钥。Runner 侧仅需要自己的专用令牌、身份、账号与登录状态。

```sh
# 网关
bin/nora-gateway -config deploy/mixed.json -web=''
```

```sh
# Runner 主机，先完成专用目录登录和 -verify
bin/nora-runner -connect https://gateway.example.org
```

`-connect` 使用网关根地址，不加 `/v1`。本机联调可用 `http://127.0.0.1:8080`。反向连接模式不监听端口。代理需要允许 `GET /internal/runners/{id}/connect` 的 WebSocket Upgrade 和 Authorization 头。通道内部复用 HTTP/2 承载心跳、执行和取消。网关先核对专属令牌、实例 ID、席位和模型，再开始派发。掉线后按 1 到 30 秒退避重连。在途请求需要客户端处理失败，不自动重放。

启用网页后，管理员可在“添加后端”里接入 `api-0`。只有显式选择 `paid-gpt` 的请求才会使用这条直连 API。核对真实计费前先用本地演示验证操作。

## Docker Compose

先导出 `NORA_ACCOUNT_EMAIL`、`NORA_ADMIN_KEY`、`NORA_CLIENT_KEY` 和 `NORA_WORKER_KEY`。容器使用专用卷保存官方 CLI 的登录状态，Runner 只在 Compose 私有网络可见。

```sh
docker compose -f deploy/compose.yaml build
docker compose -f deploy/compose.yaml run --rm --no-deps --entrypoint codex runner login --device-auth
docker compose -f deploy/compose.yaml run --rm --no-deps runner -verify
docker compose -f deploy/compose.yaml up -d
```

网关监听宿主机 `127.0.0.1:8080`。停止时使用 `docker compose -f deploy/compose.yaml down`，保留状态卷。修改模型时同步修改 [docker.json](docker.json) 与 Compose 的 `NORA_MODEL`。

## Windows 原生 Runner

在专用 Windows 用户下运行。PATH 需要包含原生 `codex.exe`，只有 npm 的 `codex.cmd` 时请改用原生可执行文件。网关可以部署在其他主机。单独注入与网关相同的 `NORA_WORKER_KEY`，将邮箱和接入地址替换为真实值。下例在新目录上设置访问控制。

```powershell
go build -o bin/nora-runner.exe ./cmd/runner
$env:CODEX_HOME = Join-Path $env:LOCALAPPDATA "NoraAPI\\codex-0"
New-Item -ItemType Directory -Path $env:CODEX_HOME -ErrorAction Stop
$identity = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
icacls.exe $env:CODEX_HOME /inheritance:r /grant:r "${identity}:(OI)(CI)F"
$env:NORA_ACCOUNT_EMAIL = "owner@example.org"
$env:NORA_WORKER_ID = "codex-0"
$env:NORA_SEAT = "seat-a"
$env:NORA_MODEL = "gpt-5.4"
codex.exe login --device-auth
.\\bin\\nora-runner.exe -verify
.\\bin\\nora-runner.exe -connect https://gateway.example.org
```

Runner 核对专用目录的访问控制和独占锁。它使用 [Windows Job Objects](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects) 管理 CLI 子进程。CI 使用替代进程验证取消时清理子进程，真实 Codex 在 Windows 的登录、工具往返和厂商访问需按实际环境验收。

## Kubernetes

[kubernetes.yaml](kubernetes.yaml) 是独立命名空间内的最小部署示例。需要提供默认 StorageClass、支持 NetworkPolicy 的网络插件，以及可以访问上游的网络。网关服务只在集群内开放。生产入口应设置 TLS，并限制管理面的访问来源。示例集群内使用 HTTP，跨不可信网络需要 HTTPS 或服务网格 mTLS。请关闭 SSE 响应缓冲和上游自动重试，并保证长连接空闲超时覆盖最长请求预算 600 秒。

1. 用 `docker build --target gateway -t nora-gateway:local .` 和 `docker build --target runner -t nora-runner:local .` 构建。单机测试集群需要预先导入镜像。多节点部署请将清单内三处镜像引用替换为私有仓库的实际镜像摘要。
2. 在专属命名空间内用密钥管理系统创建下表中的两个 Secret。两个 NORA_WORKER_KEY 值需要一致。不要把这些值提交到 Git。两个 Secret 都不包含上游登录令牌。

| Secret | 字段 |
| --- | --- |
| nora-gateway-keys | NORA_ADMIN_KEY、NORA_CLIENT_KEY、NORA_WORKER_KEY |
| nora-codex-0 | NORA_ACCOUNT_EMAIL、NORA_WORKER_KEY |

3. 执行 `kubectl -n nora apply -f deploy/kubernetes.yaml`。示例假定命名空间名为 nora。首次启动时 init 容器等待登录。由席位所有者运行 `kubectl -n nora exec -it deploy/codex-0 -c login -- codex -c 'cli_auth_credentials_store="file"' login --device-auth`，按照官方 CLI 提示完成登录。验证通过后 Runner 自动启动。已有有效登录时不需要重复操作。若上游额度接口故障，初始化容器会继续等待，每 10 秒重试。先检查网络及上游服务，恢复后会自动继续。
4. 使用 `kubectl -n nora port-forward svc/nora-gateway 8080:8080` 在本机检查管理台。确认账号、上游权限、实际用量归属、工具审批、取消与限额后再开放访问。

Kubernetes 管理每个 Pod 的节点放置。网关无需 Kubernetes API 权限。每增加一个实例，分别创建独立的 Deployment、Service、PVC 和 Worker 密钥，更新清单并重新启动网关。属于同一席位的多个实例必须指向同一 seat，使用各自独立登录的 CLI 环境。新增席位时分配独立的平台 Key。请勿增加 gateway 或单个 worker Deployment 的 replicas，当前没有跨网关的全局租约。Recreate 更新期间存在服务中断，先排空、等待在途任务完成再发布。

本节的 Kubernetes 示例默认使用内存，管理台状态和额度暂停标记保存在进程内。重启后重新检查额度和排空策略。Runner 启动时和每次调用时核对登录账号，五秒一次的心跳同时带回最近一次[账号核验和额度窗口](../docs/control-plane.md#账号与订阅)。首次启动仍要求预先登录。若运行时发现账号或订阅异常，管理连接保留，实例停止接新任务。CLI 未提供额度时显示未知。遇到登录失效，先排空实例，重建对应 Pod 后在 login 容器完成官方登录。上游明确返回额度耗尽时，该席位的 Codex 订阅暂停派发，其他厂商和独立 API 不受影响，待额度实际恢复后在管理台恢复。

## 参考实现

- [Codex App Server](https://developers.openai.com/codex/app-server/) 的 stdio 通道和本机 CLI 导出的实验 JSON Schema 用于实现工具调用和线程生命周期。应用层不自行处理 OAuth。
- [Kubernetes Scheduling Framework](https://kubernetes.io/docs/concepts/scheduling-eviction/scheduling-framework/) 的筛选、评分和预留流程为调度设计提供参考。这里调度的是已存在的实例。会话亲和表复用 [HashiCorp golang-lru](https://github.com/hashicorp/golang-lru)。
- 管理台采用 [Shadcn Admin](https://github.com/satnaing/shadcn-admin) 布局和组件，见 [出处与许可](../web/THIRD_PARTY.md)。
