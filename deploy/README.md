# 部署与运维

先选一种运行方式。在仓库根目录执行示例。所有清单均使用环境变量名称引用凭据，客户端只需平台 Key、网关的 `/v1` 地址和公开模型名。示例模型用于演示，请按客户端支持的模型和实际授权调整。

| 使用场景 | 启动组件 | 清单 |
| --- | --- | --- |
| 已有兼容的模型 API Key | 一个 Gateway | [api.json](api.json) |
| 已登录的官方 Codex CLI | Gateway 和 HTTP Runner | [gateway.json](gateway.json) |
| 个人电脑主动接入网关，同时按需使用付费 API | Gateway 和反向连接的 Runner | [mixed.json](mixed.json) |
| 单机容器 | 两个独立镜像 | [compose.yaml](compose.yaml) · [docker.json](docker.json) |
| 集群 | Gateway 和单实例服务 | [kubernetes.yaml](kubernetes.yaml) |

从 v0.3 升级时，旧 `workers` 条目仍按 Codex HTTP Runner 加载。将 `noraapi -mode gateway`、`noraapi -mode runner`、`noraapi -mode verify` 分别换成 `nora-gateway`、`nora-runner`、`nora-runner -verify`。Runner 的默认端口为 8090。镜像和 Kubernetes 清单一起更新。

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

- `kind: api` 使用 `base_url` 和 `secret_env`。地址包含供应商版本前缀，例如 `https://api.openai.com/v1`，不含最终操作路径。只允许 HTTPS，测试时可使用回环 IP 的 HTTP。直连仅发送服务端配置的 Bearer 凭据。
- Codex 选 `protocol: responses`。使用 Chat Completions 的其他客户端选 `chat_completions`，访问 `POST /v1/chat/completions`。两种协议各走原生接口，网关不在二者之间翻译。
- `model` 是客户端可见名称。API 可用 `upstream_model` 指定实际模型。原生回复包括上游模型名、用量、工具调用标识。请为每个席位分配独立授权的上游项目，避免共用文件或检索资源。直连 Responses 强制 `store=false`，拒绝后台任务、存储提示与服务端会话引用。同步请求最长 10 分钟。
- `capacity` 是 API 最大在途数。`rpm` 是每分钟令牌补充量，省略或为 0 时不额外限速。429 触发单后端冷却，参考 Retry-After，默认一秒，上限一小时。连续三次不可用后暂停该后端 30 秒。不自动改用另一条计费路径，也不会重放已派发的请求。
- `pending: true` 在管理台列入“添加后端”。仅能激活预先登记的条目，重新启动后按文件恢复。永久启用请修改清单。密钥即使处于待接入状态也需在启动前注入。所有凭据均需独立，平台、运维和 Runner 密钥至少 32 字符，上游密钥使用供应商给定格式。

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
codex login --device-auth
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

3. 执行 `kubectl -n nora apply -f deploy/kubernetes.yaml`。示例假定命名空间名为 nora。首次启动时 init 容器等待登录。由席位所有者运行 `kubectl -n nora exec -it deploy/codex-0 -c login -- codex login --device-auth`，按照官方 CLI 提示完成登录。验证通过后 Runner 自动启动。已有有效登录时不需要重复操作。
4. 使用 `kubectl -n nora port-forward svc/nora-gateway 8080:8080` 在本机检查管理台。确认账号、上游权限、实际用量归属、工具审批、取消与限额后再开放访问。

Kubernetes 管理每个 Pod 的节点放置。网关无需 Kubernetes API 权限。每增加一个实例，分别创建独立的 Deployment、Service、PVC 和 Worker 密钥，更新清单并重新启动网关。属于同一席位的多个实例必须指向同一 seat，使用各自独立登录的 CLI 环境。新增席位时分配独立的平台 Key。请勿增加 gateway 或单个 worker Deployment 的 replicas，当前没有跨网关的全局租约。Recreate 更新期间存在服务中断，先排空、等待在途任务完成再发布。

管理台状态和额度暂停标记保存在进程内。重启后重新检查额度和排空策略。Runner 启动时和每次调用时核对登录账号，五秒一次的心跳只验证进程与配置身份，无法证明订阅剩余额度。遇到登录失效，先排空实例，重建对应 Pod 后在 login 容器完成官方登录。上游明确返回额度耗尽时，该席位的 CLI 暂停派发，独立 API 不受影响，待额度实际恢复后在管理台恢复。

## 参考实现

- [Codex App Server](https://developers.openai.com/codex/app-server/) 的 stdio 通道和本机 CLI 导出的实验 JSON Schema 用于实现工具调用和线程生命周期。应用层不自行处理 OAuth。
- [Kubernetes Scheduling Framework](https://kubernetes.io/docs/concepts/scheduling-eviction/scheduling-framework/) 的筛选、评分和预留流程为调度设计提供参考。这里调度的是已存在的实例。会话亲和表复用 [HashiCorp golang-lru](https://github.com/hashicorp/golang-lru)。
- 管理台采用 [Shadcn Admin](https://github.com/satnaing/shadcn-admin) 布局和组件，见 [出处与许可](../web/THIRD_PARTY.md)。
