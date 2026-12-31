# 管理接口

管理台位于 `/admin/`。网页可以使用本地管理员账号登录。管理脚本继续通过 `Authorization: Bearer <operator-token>` 访问管理接口。两种凭据均不能访问模型。平台 Key、Runner Token、上游 Key、目标地址和会话正文不会出现在状态接口。

## 设置管理员账号

在仓库根目录运行以下命令。按提示输入邮箱和密码，密码输入时不会回显。邮箱仅作本机账号名，无需连接邮箱服务。

```sh
mkdir -p -m 700 "$HOME/.config/nora"
export NORA_ADMIN_ACCOUNT_FILE="$HOME/.config/nora/admin.json"
go run ./cmd/admin-init -out "$NORA_ADMIN_ACCOUNT_FILE"
```

用同一环境启动 Gateway 或演示程序。此后启动只需设置 `NORA_ADMIN_ACCOUNT_FILE`，无需重新初始化。容器部署时将文件只读挂载给网关，并将该变量设为容器内路径。文件内保存账号和加盐的 Argon2id 密码哈希，初始化工具不会覆盖已有文件。更换密码时生成新文件，切换路径并重启网关。启用此设置后，读取或解析失败会阻止启动。未设置时，网页沿用运维令牌登录。远程登录请使用 HTTPS 或 SSH 隧道。

| 操作 | 接口 | 行为 |
| --- | --- | --- |
| 读取登录方式 | `GET /admin/api/auth` | 仅返回 `mode`，值为 `account` 或 `token` |
| 登录 | `POST /admin/api/login` | 账号模式下提交含 `account` 和 `password` 的 JSON。成功返回临时 `token`，错误返回 401，尝试过于频繁返回 429 |
| 退出 | `POST /admin/api/logout` | 以临时 Bearer 会话调用，成功返回 204 并撤销该会话 |

网页只在内存中保存会话，刷新后需要重新登录。每个网关进程最多保留 32 个会话，超出时淘汰最早的会话。会话最长有效 8 小时，重启后全部失效。当前仅支持单活网关，管理会话保存在该进程内。请勿记录登录请求体或响应。

## 从空网关开始

`deploy/control.json` 只配置运维令牌变量名和排队参数。建议第一次部署使用此清单并开启数据库。网页与管理 API 共用同一套校验。

| 操作 | 请求 | 请求体示例或结果 |
| --- | --- | --- |
| 新建席位 | `POST /admin/api/seats` | `{"id":"seat-a","capacity":2}` |
| 修改席位并发 | `PUT /admin/api/seats/{id}/capacity` | `{"expected_capacity":1,"capacity":2}`。成功返回 204 |
| 新建渠道 | `POST /admin/api/channels` | [直连 API 与模型映射](#渠道与模型)，创建后待验证 |
| 新建后端 | `POST /admin/api/backends` | 订阅 Runner 可一次注册多个模型，保留单模型接入。成功返回 201 与后端 ID |
| 更新实例调度 | `PUT /admin/api/workers/{id}/scheduling` | `{"priority":10,"weight":3,"reserve_percent":5}`。成功返回 204，策略可从状态接口的 `scheduling` 回读 |
| 新建项目 | `POST /admin/api/projects` | `{"seat":"seat-a","name":"本地工具"}`。201 返回项目及固定 ID |
| 管理项目 | `PUT /admin/api/projects/{id}` | 提交 `name` 改名或 `paused` 暂停、恢复。成功返回 204 |
| 签发密钥 | `POST /admin/api/keys` | `{"seat":"seat-a","name":"MacBook Pro"}`。201 响应仅此一次包含 `key` |
| 编辑密钥权限 | `PUT /admin/api/keys/{id}` | 仅提交要变更的权限字段。成功返回 204 |
| 吊销密钥 | `DELETE /admin/api/keys/{id}` | 用状态接口返回的 ID，成功返回 204，可重复调用 |

从管理台调整席位并发时，`expected_capacity` 是打开编辑框时看到的旧值，两项均为 1 到 65536 的整数。旧值不符返回 409，刷新后再确认。静态清单中的席位不可在此修改，返回 404。已配置数据库时先持久化再更新调度。扩容会唤醒队列，缩容不取消在途请求，单个 CLI 实例仍然单并发。

新建的反向 Runner 等待同一身份的实例上线。将 `secret` 安全地交给 Runner 作为 `NORA_WORKER_KEY`。直达模式改用 `"connection":"http"` 并提供 `url`。同席位的 Key 共享席位并发上限，各自独立授权和吊销。网关在接收请求和调度出队时检查凭据，已执行的请求仍可完成。清单中由环境变量注入的固定 Key 需在部署侧轮换。

```json
{
  "id":"codex-0", "kind":"runner", "seat":"seat-a", "model":"gpt-6-sol",
  "provider":"codex", "auth_mode":"subscription", "protocol":"responses", "connection":"reverse",
  "secret":"<请替换为至少32字符的独立随机令牌>"
}
```

Runner 的 `auth_mode` 必须与服务端的 `NORA_AUTH_MODE` 对应。Codex 和 [Antigravity CLI](antigravity.md) 仅接受 `subscription`。Claude Code 和 Gemini CLI 可显式选 `subscription`，省略时沿用 `api_key`。直连固定使用 `api_key`。同席位同公开模型的后端必须同认证方式。凭据类型冲突返回 400。接入订阅时只向网关提交 Runner Token，邮箱和官方登录目录只配置在 Runner 主机。详见[登录步骤](../deploy/README.md#接入-claude-和-gemini-订阅)。

订阅使用多个模型时，在「接入订阅」的「公开模型」中用逗号分隔名称。管理请求和静态 `backends` 中将示例的 `"model":"gpt-6-sol"` 换为 `"models":[{"model":"alpha"},{"model":"beta"}]`，Runner 对应设置 `NORA_MODELS=alpha,beta` 并取消 `NORA_MODEL`。示例名需替换为实际授权的 CLI 模型 ID。单模型可继续使用 `model` 和 `NORA_MODEL`。

- 每份清单接受 1 到 32 个不重复的 ID，区分大小写，不接受通配符或上游映射。多模型需两端都升级。网关与 Runner 的清单必须完全相同，顺序不限。按量 CLI 仍用单模型。
- 直达心跳和回连握手均核对整份授权。每个请求只在平台 Key 允许的模型内选路。多个模型共用一个登录目录、一个执行名额、一条连接、同一排空状态和同一份订阅额度。网关重启后恢复注册和人工操作，重新探测后才派单。
- [多模型离线验收](runner-models.md)列出账号、故障和双项目测试范围。

旧版客户端仍可用 `POST /admin/api/backends` 创建单模型直连 API，创建后立即可调度。管理台新建 API 统一使用下方待验证流程。管理接口只接收 `secret`，禁止从浏览器指定服务端环境变量。不要在反向代理、审计系统或调试工具记录请求体或签发响应。

```json
{
  "id":"messages-0", "kind":"api", "seat":"seat-a",
  "model":"claude-public", "upstream_model":"claude-sonnet-4-6",
  "provider":"claude", "protocol":"anthropic", "connection":"direct",
  "base_url":"https://api.anthropic.com/v1", "capacity":2, "rpm":60,
  "secret":"<请替换为供应商授权的密钥>"
}
```

ID、提供方和公开模型名使用英文字母或数字开头，后续可用字母、数字、点、下划线和短横线，最长 128 字符。创建冲突返回 409。写库失败返回 503。超时后先核对状态，避免重复签发。若未取得一次性明文，吊销对应 Key 后重新签发。

## 渠道与模型

在 `/admin/#/channels` 新建渠道，配置同一席位下的公开模型。每个渠道共用一份凭据、并发上限、RPM 和故障冷却。上游模型留空时沿用公开名。同席位的已启用同名副本须使用相同提供方、协议、后端类型和认证方式。待验证和已下线的管理台渠道不占用公开名称。启用时会检查所有映射，禁止同名模型混用订阅和直连 API。静态清单保留原有预配置规则。选中副本后再应用该渠道的上游映射。使用日志按公开模型和渠道 ID 归属。

`POST /admin/api/channels` 创建待验证渠道并返回 201。请求示例如下。

```json
{
  "id":"vendor-a", "seat":"seat-a", "provider":"vendor",
  "protocol":"responses", "base_url":"https://api.example.com/v1",
  "capacity":2, "rpm":60, "secret":"<上游密钥>",
  "models":[
    {"model":"fast", "upstream_model":"vendor/fast"},
    {"model":"full", "upstream_model":"vendor/full"}
  ]
}
```

以下路径相对 `/admin/api/channels/{id}`。每次成功变更都会返回最新版本，下次操作须提交该 `version`。启用时若任一模型与现有渠道冲突，返回 409 和 `channel_model_conflict`，`error.model` 与 `error.channel_id` 标明冲突来源，整条渠道保持待启用。其他 409 请重新读取状态。试调用超时后先核对结果，避免重复计费。

| 操作 | 方法和路径 | 请求与结果 |
| --- | --- | --- |
| 试调用 | `POST /test` | `{"version":1,"model":"fast","confirm_usage":true}`。只请求选定渠道和模型一次，可能产生按量费用。检查 `check.passed`，HTTP 200 也可能表示验证失败 |
| 启用 | `POST /enable` | `{"version":2}`。当前版本成功验证一个模型后，显式启用该渠道全部路由 |
| 编辑或换密 | `PUT` | 提交创建时的完整配置和 `version`。ID、席位不可修改。省略地址或密钥沿用原值。更改地址或协议须重新输入密钥。保存后回到待验证 |
| 下线 | `POST /disable` | `{"version":3}`。撤回路由，保留配置，再次启用前需重新试调用 |

Chat Completions 试调用默认发送 `max_completion_tokens: 16`。仅支持旧参数的渠道可在试调用弹窗选择 `max_tokens`，或在 `POST /test` 中提交 `"token_limit_field":"max_tokens"`。两种模式都只发送一次请求，不会自动重试。其他协议不接受该选项。

试调用占用渠道和席位容量并消耗 RPM，限流或容量不足时返回 429。更换上游密钥或地址会清除旧连接的故障和限流冷却，保留本地 RPM 用量和在途并发。仅修改模型或上下线不会清除冷却。已启用的渠道需先下线或编辑再验证。健康探测、刷新页面和重启均不会发起试调用。写库失败时旧配置继续生效。撤回后已派发的请求仍按原绑定完成，队列中的请求不能使用已撤回的连接。

状态接口的 `channels` 返回模型映射、容量、版本、状态和最近一次试调用的模型、时间与结果。管理台渠道依次可见 `pending`、`failed`、`verified`、`enabled` 或 `disabled`。部署清单中的静态 API 使用版本 0，保留原有预配置接入和排空操作。静态配置可用 `models` 数组替代单个 `model` 与 `upstream_model`，仍用 `secret_env` 注入凭据。Runner 保持单模型。

## 实例调度

在工作实例详情的「调度策略」编辑。每次提交以下三个整数。策略按实例 ID 保存，所有模型共用。配置持久化后才生效，失败时沿用旧策略。修改策略不会中断在途请求、重置限流或发布草稿。

| 字段 | 默认值 | 范围与效果 |
| --- | --- | --- |
| `priority` | 0 | 0–1000，越大越优先 |
| `weight` | 1 | 1–1000，同一模型、同一优先级和负载下的相对权重 |
| `reserve_percent` | 0 | 0–99，0 关闭。仅订阅实例可设非零值，任一有效窗口的剩余百分比小于或等于阈值时，优先将新会话交给其他实例 |

1. 从已发布、获授权的实例中排除停派、离线、排空、模型不可用、限速或没有空闲容量的实例。原会话仍可用时优先沿用。实例忙时允许转派，已派发的请求不重放。
2. 没有可用绑定时，依次比较剩余额度是否触及保留线、优先级和已用并发比例。未知、已重置或超过 5 分钟的额度数据不触发保留。只有低余量实例时仍可使用。
3. 多个实例并列时，默认优先累计请求较少的实例。配置不同权重可按模型平滑轮转。例如两个持续空闲的并列实例设置 3 和 1，连续 100 个无亲和请求分配为 75 和 25。优先级、负载或健康不同会改变分布。
4. 容量不足时，同一席位内的排队请求按项目轮转。未分组密钥共用一组，阻塞中的会话让其他可执行请求先行。排队上限与等待时间仍有效。派发前再次核对权限和实例状态。

## 项目与密钥

在「项目与密钥」页新建项目，或通过项目筛选选择后编辑。项目名在席位内唯一，改名保留 ID。暂停项目会阻止新签发和新请求，恢复后仅未过期、未吊销的密钥可用。同一席位和模型下，不同项目的同名会话互相隔离。Codex 和 Antigravity Runner 还按平台 Key 和协议区分作用域。

签发示例中的 `project` 使用创建项目时返回的 ID。省略时不分组。席位和项目在签发后固定。

```json
{
  "name": "开发电脑", "seat": "seat-a", "project": "p-example",
  "expires_at": "2030-01-01T00:00:00Z", "models": ["gpt-6-sol"],
  "max_concurrency": 2, "rpm": 30
}
```

| 权限 | 约定 |
| --- | --- |
| `expires_at` | 带时区的 RFC 3339 未来时间。签发时省略或编辑时设为 `""` 表示长期有效。已过期或已吊销的密钥不能再编辑 |
| `models` | 非空、不重复的本席位公开模型名数组。新增授权只能选择当前已发布的模型。编辑时可保留或移除原白名单中已下线的模型，移除后须等重新发布才能再次授权。旧密钥和签发时省略该字段的密钥跟随席位，包括以后新增的按量模型。编辑时用 `{"all_models":true}` 恢复跟随席位 |
| `max_concurrency` | 0 至 65536。排队、执行和整个流共用一份名额，完成、取消和出错均释放 |
| `rpm` | 0 至 10000000。每把密钥跨模型、跨协议共享一个令牌桶，桶容量和每分钟补充量均为 RPM。准入扣一次，派发前复核不重复扣。模型列表不扣，原生计数请求会扣 |

两个限额省略或设为 0 均表示签发时不额外限制。编辑时省略的字段保持原值。瞬时计数在单活网关内维护，重启清空。密钥失效或项目暂停返回 401，模型不在授权范围内返回 404，超限返回 429。排队期间撤回模型、吊销、过期、暂停或收紧限额会阻止旧请求派发。已执行的请求可继续完成，吊销后的在途计数随请求结束递减。派发复核失败不扣渠道的共享 RPM。

启用项目或限制密钥权限前，请备份控制库。旧版网关无法识别这些限制，读取带有新版标记的配置时会拒绝启动。恢复旧备份后，须复核备份时间之后的吊销记录和授权变更。

在密钥行选择「客户端接入」，核对客户端可达的 HTTPS 网关根地址、模型、协议和计费方式。通过 SSH 转发管理台时，可单独填写公网网关地址。复制的配置引用本机环境变量 `NORA_CLIENT_KEY`，明文仅在签发时单独显示一次。管理台状态的 `projects` 列出项目，`keys` 返回归属、策略、到期标记 `expired` 和当前占用 `active`，不返回明文或摘要。

## 查看状态

`GET /admin/api/status` 返回单个网关的状态。沿用 `workers` 字段以兼容旧管理工具。每项代表一个可单独排空的后端。

```json
{
  "storage":"sqlite",
  "keys":[{"id":"k-example","seat":"seat-a","name":"MacBook Pro","created_at":"2026-01-01T10:00:00Z","revoked":false}],
  "workers": [
    {
      "id": "api-0", "kind": "api", "provider": "openai", "auth_mode": "api_key",
      "protocol": "responses", "connection": "direct",
      "model": "paid-gpt", "seat": "seat-a",
      "healthy": true, "draining": false, "busy": false,
      "active": 1, "capacity": 3, "rpm": 60,
      "completed": 35, "failed": 2, "last_seen": "2026-01-01T12:00:00Z"
    }
  ],
  "pending": [],
  "queued": 2, "queue_limit": 64, "completed": 35, "failed": 2, "uptime_seconds": 123,
  "seats": [{"id": "seat-a", "capacity": 4, "active": 1, "paused": false}]
}
```

| 字段 | 含义 |
| --- | --- |
| `kind` / `connection` | `runner` 使用 `http` 或 `reverse`，`api` 使用 `direct` |
| `protocol` | `responses`、`chat_completions`、`anthropic` 或 `gemini`。客户端选择公开的 `model` |
| `healthy` / `last_seen` | Runner 的 healthy 表示身份匹配且无已知账号阻断，last_seen 是最近一次身份探测成功时间。API 在冷却期以外可调度，时间为最近一次成功转发，初始为空。网关不通过付费请求探活 |
| `busy` / `active` / `capacity` | 已满、运行中、后端上限。席位并发是另一层上限 |
| `rpm` | API 令牌桶每分钟补充量。0 表示不额外限速。突发量取 rpm 和 capacity 的较小值 |
| `model` / `models` | API 实例通过 `models` 列出所有公开模型，`model` 保留首个名称供旧客户端读取 |
| `pending` | 清单内待接入的后端，字段同 workers。管理台新建的未启用渠道仅在 `channels` 展示 |
| `paused` / `paused_providers` | 当前席位是否有暂停的订阅、暂停厂商列表。其他厂商和按量路由正常调度 |

### 账号与订阅

在「账号与订阅」或「工作实例 → 实例详情」查看。网关以 5 秒为周期取得已认证的缓存快照。控制面只返回当前实例的信息，断开时清空。仅单模型旧版 Codex Runner 可在未上报账号信息时按身份探测调度。多模型实例及 Claude、Gemini 订阅需通过登录核验。Antigravity 还要求模型清单明确包含目标模型。

| 字段 | 含义 |
| --- | --- |
| `online` | Runner 私有通道可用且实例身份匹配。为假时省略。登录或额度异常时可同时有 `online=true` 和 `healthy=false` |
| `account.login` | `verified` 表示通过对应厂商的身份检查。证据不足时显示 `unconfirmed`，不解除已知阻断。`login_required` 和 `mismatch` 分别表示需要登录和账号不符 |
| `account.restart_required` | Claude 任务明确拒绝登录或组织授权后为真。本地身份缓存不能解除此限制。重新登录并重启该 Runner 后再次核验 |
| `account.plan` | 厂商明确报告的已知套餐标识。缺失时省略，不由厂商名或模型推测 |
| `account.checked_at` | Runner 核验时间，Unix 秒。相对最近一次成功心跳超过 5 分钟或超前 1 分钟时，页面提示数据已过期。请保持两端时钟同步 |
| `model` / `models` | 单模型名和多模型授权清单。多模型实例的 `model` 保留配置中的首项，供旧管理客户端展示 |
| `account.listed` / `account.model_listings` | 单模型返回布尔值，多模型按授权名称返回布尔值，如 `{"alpha":true,"beta":false}`。缺失表示未知。Antigravity 只向明确列出的模型派单，其他 CLI 的目录仅作诊断 |
| `account.allowed` / `limited` | 默认订阅普通用量的明确许可与本实例限制状态。未报告许可时保留原有限制。使用百分比和重置时间仅展示，不据此解禁 |
| `account.primary` / `secondary` | 默认用量的两个可选窗口。各含 `used_percent`、可选的 `minutes` 和 `resets_at`（Unix 秒）。事件窗口用 `observed_at` 单独记录原始读数时间，登录探测不刷新读数。未知字段省略，0% 表示真实零值 |

订阅 Runner 在启动时核验，之后每两分钟空闲时复查，单次最多 10 秒。前台可中止探测，心跳只读缓存。Codex 账号需匹配且读取到默认额度快照，模型列表最多再占其中 2 秒。Claude 读取本地登录和可识别套餐，只有实际推理事件能提供限额窗口。Gemini 强制 Google 登录，检查新生成的身份和模型列表，套餐及额度未知。所有探测都不生成内容，成功不保证模型可用。账号详情不入库，重启后重新探测。

登录失效、账号不符或实例明确受限时调度其他就绪副本。无合适实例时日志可见 `account_unavailable`。实际请求返回明确的终止性额度拒绝时，按席位和厂商暂停该订阅的所有模型及副本，包括模型专属限额拒绝。不同授权请分席位配置。重置倒计时不解除暂停，升级前保存的席位暂停归属 Codex。实例排空、账号核验和订阅暂停互不解除。

### 逐模型试调与实例变更

在「账号与订阅」或「工作实例」详情中查看授权、目录证据和试调结果。未验证表示缺少试调或拒绝记录，不影响正常业务。订阅实例在状态中提供 `model_checks`，键为模型名，值包含 `status`、`checked_at` 和 `blocked`。目录与调用结果独立判断。

- 确认试调后向 `POST /admin/api/workers/{id}/models/test` 提交 `{"model":"luna","confirm_usage":true,"revision":3}`。版本取当前实例的 `runner_revision`，部署文件中的静态实例省略版本。只接受已登记模型。需要身份已核验、账号允许调用、实例和席位有空位，排空或暂停时拒绝。限定该实例、固定短文本、无工具、无会话，最多等待 30 秒，可能消耗订阅用量。429 或连接失败不能作为对单模型无权的证据。
- HTTP 200 返回一次检查结果。正常结束且收到非空文本为 `passed`，可解除该模型停派。已确认的模型拒绝为 `denied`，仅停止向此实例派发该模型。其他失败为 `failed`，保留此前的模型停派。版本或状态冲突为 409。普通请求也可触发明确拒绝。当前 Codex 仅在归属匹配的失败轮次使用 `modelNotFound`，不匹配厂商错误文案。其余适配器没有专用拒绝证据时保留普通失败。明确的共享额度拒绝仍按席位及厂商暂停。
- **试调与模型拒绝记录只在本次 Gateway 运行期间有效。** 心跳、连接恢复和到达重置时间均不取消停派。网关重启后记录清空，必要时先排空并复核权限。人工排空、共享额度暂停和注册变更在启用数据库时持久化。试调使用独立的管理调用，不计入项目用量日志。
- 管理台登记的订阅实例带正整数 `runner_revision`。编辑与退役均须先排空并等待活动数归零。向 `PUT /admin/api/workers/{id}/registration` 提交 `{"revision":3,"models":["luna","sol"],"rotate_token":true}`，可只改模型或只轮换。模型名仅作示例。保存后返回新版本，轮换时一次性返回 `token`。旧连接终止，实例保持排空。在运行环境更新模型清单和变更后的令牌，待身份与权限核验后恢复。保留模型沿用已有拒绝记录。静态实例由部署端变更。
- `DELETE /admin/api/workers/{id}/registration` 使用 `{"revision":3}`。成功返回 204，清除注册、专属策略和排空记录。不会删除运行环境或官方登录。先停止将退役的进程，避免无效重连。版本或排空状态不符返回 409。对写入结果不确定时先刷新核对，切勿自动重复换密。

## 运维操作

| 操作 | 请求 | 效果 |
| --- | --- | --- |
| 接入 | `POST /admin/api/workers/{id}/activate` | 激活清单内标记 pending 的后端。重复激活幂等。激活操作不能修改地址或引用新的环境变量 |
| 排空或恢复 | `PUT /admin/api/workers/{id}/drain`，JSON 请求体为 `{"draining":true}` 或 `{"draining":false}` | 排空后停止新请求，等待在途任务自然结束 |
| 恢复指定订阅 | `POST /admin/api/seats/{id}/resume?provider=claude` | 仅解除该厂商暂停。支持 `codex`、`claude`、`gemini`、`antigravity` |
| 恢复席位 | `POST /admin/api/seats/{id}/resume` | 解除该席位所有厂商的 CLI 额度暂停。操作前先核对实际额度 |

成功返回 204。身份错误返回 401，找不到资源返回 404，无效请求体返回 400。`storage` 为 `sqlite` 或 `postgres` 时，管理端新增的席位、后端、密钥摘要、吊销记录、激活、排空和席位暂停均可跨重启恢复。`memory` 模式下操作仅在当前进程有效。计数和队列始终只留在内存中。统计计入获准执行的请求，未获得容量的排队请求不计入完成或失败。

## 使用日志

从侧栏打开使用日志，默认显示保留的全部记录。从概览或运维监控点击「查看日志」，会沿用看板时段。点击左上方时间按钮可选快捷时段，或在日历中选择日期并输入本地时分。清除一端即可只设起点或终点。「确定」后从第一页查询，「全部时间」只取消时间限制，「重置」清空所有筛选。

在 `/admin/#/requests` 粘贴客户端响应头里的 `X-Request-ID`，可查看该请求的席位、公开模型、平台密钥 ID、后端、队列耗时、首个文本或工具事件、总耗时、终态和用量。请求 ID 由网关生成。静态密钥没有签发 ID。未知模型在拒绝记录中留空。

```sh
curl -fsSG http://127.0.0.1:8080/admin/api/requests \
  -H "Authorization: Bearer $NORA_ADMIN_KEY" \
  --data-urlencode "request_id=$REQUEST_ID"
```

也可以去掉 `request_id`，按席位等条件查询。接口要求管理员权限。日志不保存密钥明文、摘要、原始会话 ID、上游地址、请求正文、生成内容、工具参数或原始报错。

| 查询参数 | 规则 |
| --- | --- |
| `seat`、`key_id`、`model`、`backend`、`protocol`、`outcome`、`request_id` | 精确匹配，多条件取交集 |
| `window` | `15m`、`1h`、`24h` 或 `7d`，与看板一样按服务端当前时间计算。重复、空值或与 `since`、`until` 混用返回 400 |
| `since`、`until` | 可单独提供。按请求开始时间筛选，RFC 3339，包含起点、排除终点 |
| `limit`、`offset` | 每页默认 25、最多 100，从 0 开始偏移，最近结束的请求在前 |

`items` 是当前页，`total`、`summary`、`by_model` 覆盖同一筛选范围内的全部匹配记录。请求完成时只写一条。字段含义如下。

| 字段 | 解读 |
| --- | --- |
| `status`、`transport` | HTTP 状态和传输结果分别记录。0 代表网关还未写响应头。流在必需终态前结束时可见 `eof` |
| `outcome`、`reason` | 已完成、失败、未完成、取消、拒绝分别为 `completed`、`failed`、`incomplete`、`cancelled`、`rejected`。原因用固定代码表示。HTTP 200 也可能包含模型失败 |
| `client_tools_unsupported` | 请求所选路线仅支持文本。网关在派发前拒绝工具请求，检查所选模型和客户端的工具选项 |
| `runner_tool_blocked` | 已派发，Runner 发现意外工具事件并中断。检查 CLI 版本与工具策略，已收到的部分文字不能作为成功终态 |
| `selection` | 实际派发的选中原因。`affinity` 原实例，`only` 唯一可选，`quota` 额度保留，`priority` 优先级，`load` 负载或累计用量，`weight` 同层权重 |
| `affinity_miss` | 原绑定未沿用时记录 `changed` 绑定变化、`offline` 离线、`blocked` 账号或模型不可用、`busy` 忙、`limited` 限速、`draining` 排空。无历史绑定时省略 |
| `candidates`、`affinity`、`queue_ms` | 路由中已激活的候选实例总数、是否复用会话绑定、调度准入耗时。候选数包含暂时繁忙的实例 |
| `first_ms`、`duration_ms` | 从收到请求到首个有效内容和请求结束的毫秒数。缺少首个内容时返回 null，平均首字时间只统计观测到的样本 |
| `usage` | 输入、输出、总量和缓存读取均可独立为 null。0 表示明确报告了零。Claude 输入含缓存读取和创建。Gemini 总量按厂商报告保留，可能包含思考等额外用量 |
| `known_usage`、`known_input`、`known_output`、`known_cached` | 各列有数值的请求数。部分报告也会计入已知列，不能用汇总输入加输出替代总量 |

只记录通过认证的生成请求，排除模型列表、探活与 `count_tokens`。状态页的完成和失败计数随进程重启清零，仅覆盖已获租约的生成请求。使用日志还包括准入拒绝。两个页面的统计范围可能不同。

客户端在模型给出明确终态后断开时，原有结果和用量保留，传输状态单独标记为取消。收到终态前取消的请求记为已取消。PostgreSQL 模式为日志额外使用至多一个数据库连接，日志超时不会取消持有网关锁的控制连接。

默认保留最近 4096 条。内存模式重启清空。SQLite 或 PostgreSQL 模式下，日志独立加密存储，每 64 条或 250 毫秒批量写入，正常关停会排空队列。异常退出可能丢失尚未落盘的记录。写入队列已满或批量保存失败时，内存仍可查询，`dropped` 显示本次进程未能持久化的记录数。该窗口用于排查问题，不作为结算账本。

## 概览与运维监控

概览（`/admin/#/`）和运维监控（`/admin/#/operations`）共用「统计时段」，默认近 1 小时。点击后可选近 15 分钟、1 小时或 24 小时，也可在日历选择起止日期，按本地时间填写时分。确认后，从看板进入使用日志会沿用所选时段。每 5 秒自动刷新时，快捷时段随当前时间移动，自定义起止时间保持固定。

管理员调用 `GET /admin/api/metrics` 获取聚合结果。可省略参数，或选择以下一种查询方式。

| 参数 | 规则 |
| --- | --- |
| `window` | `15m`、`1h`（默认）或 `24h`，以网关当前时间为终点 |
| `since` 和 `until` | 两者必填，使用带时区的 RFC 3339 时间，精度最高为纳秒。跨度至少 30 纳秒，最长约 292 年 |

参数重复、混用、未知或无效时返回 400。时间范围恰好 24 小时分为 24 桶，其他范围分为 30 桶，各桶时长最多相差 1 纳秒。扩大查询范围不会延长日志保留期。

| 指标 | 范围与口径 |
| --- | --- |
| `since`、`until` | 返回 UTC 时间。与使用日志一样，按请求开始时间筛选已结束的生成请求，含起点、排除终点，计入准入拒绝 |
| `summary`、`by_model`、`buckets` | 从同一快照汇总，独立于分页。完成率为已完成数除以全部已结束请求。未解析出公开模型的请求单列。图中“其他结果”合并失败、未完成、取消和拒绝 |
| `last_minute` | 按结束时间独立统计 `[until − 60 秒, until)` 内的请求，含拒绝和在 `since` 之前开始的流式请求。结束时刻按开始时间加毫秒耗时计算。RPM 为结束数，TPM 为这些请求上报的总 Token 之和。部分上报时只累计已知值，全部缺失时显示空值 |
| `duration`、`first`、`queue` | 总耗时与分桶 P95 仅取已获租约且未被拒绝的请求，耗时仍含排队时间。首输出仅取有有效输出的请求，排队仅取已获租约的请求。返回样本量与毫秒 P50、P95、P99。将样本从小到大排列后，取样本量乘百分位并向上取整所对应的项。无样本为 null |
| `affinity_hits`、`dispatched` | 命中既有会话绑定的次数及总派发数。总派发数包含首次请求和不带会话标识的请求 |
| `reasons` | 未完成、失败、拒绝和取消的原因按次数降序排列。直连上游 HTTP 400、422 记作 `failed / upstream_invalid_request`，本地校验失败为 `rejected / invalid_request`。历史记录保留原分类。上游限流为 `upstream_rate_limited`，本地调度限流为 `rate_limited` |
| `capacity`、`limited`、`dropped` | 最近 4096 条历史、所选时段可能因保留上限而不完整、本进程未持久化的记录数。内存模式只覆盖本次启动以来的数据 |

当前并发与上限取自各席位在用数与容量之和。实例共用席位时不叠加实例上限。队列、暂停与健康状态来自 `/admin/api/status` 的即时快照，不随历史时段变化。空闲实例仍受席位容量、排空和 RPM 限制。点击运维监控中的实例可检查它的状态或排空实例。
