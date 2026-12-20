# 部署与运维

首版采用单网关、静态实例清单。网关不需要 Kubernetes API 权限。Kubernetes 为每个 Worker 提供一个固定地址，每个地址只指向一个 Pod。每个 Pod 挂载独立卷，只有官方 CLI 会读写登录状态。生产镜像中的 CLI 固定为 0.179.0，依赖实验性 App Server 接口。升级前请运行离线测试。

## 本机启动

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
env -u NORA_ADMIN_KEY -u NORA_CLIENT_KEY bin/nora-runner -listen 127.0.0.1:8090 &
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

每增加一个实例，分别创建独立的 Deployment、Service、PVC 和 Worker 密钥，更新清单并重新启动网关。属于同一席位的多个实例必须指向同一 seat，使用各自独立登录的 CLI 环境。新增席位时分配独立的平台 Key。请勿增加 gateway 或单个 worker Deployment 的 replicas，当前没有跨网关的全局租约。Recreate 更新期间存在服务中断，先排空、等待在途任务完成再发布。

管理台状态和额度暂停标记保存在进程内。重启后重新检查额度和排空策略。Runner 启动时和每次调用时核对登录账号，五秒一次的心跳只验证进程与配置身份，无法证明订阅剩余额度。遇到登录失效，先排空实例，重建对应 Pod 后在 login 容器完成官方登录。上游明确返回额度耗尽时，该席位暂停派发，待额度实际恢复后在管理台恢复。

## 参考实现

- [Codex App Server](https://developers.openai.com/codex/app-server/) 的 stdio 通道和本机 CLI 导出的实验 JSON Schema 用于实现工具调用和线程生命周期。应用层不自行处理 OAuth。
- [Kubernetes Scheduling Framework](https://kubernetes.io/docs/concepts/scheduling-eviction/scheduling-framework/) 的筛选、评分和预留流程为调度设计提供参考。这里调度的是已存在的实例。会话亲和表复用 [HashiCorp golang-lru](https://github.com/hashicorp/golang-lru)。
- 管理台采用 [Shadcn Admin](https://github.com/satnaing/shadcn-admin) 布局和组件，见 [出处与许可](../web/THIRD_PARTY.md)。
