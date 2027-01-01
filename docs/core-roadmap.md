# 网关与调度平台核心能力

2026-12-31 更新 · 初始基线 [f5a715d](https://github.com/Eleanor1018/NoraAPI/tree/f5a715d) · [架构约束](architecture.md)

## 交付目标

在服务器的独立 Runner 中完成官方 CLI 登录。本人或获授权的用户在任意设备的本机编程助手中配置平台 Key、网关地址和模型。代码、工具权限和审批留在本机。管理员能回答三个问题。

1. 这把 Key 能用哪些模型，是否会产生按量费用？
2. 这次请求为什么选中这个实例，还能不能继续使用？
3. 如果账号需要登录、额度受限或实例断开，应该如何恢复？

## 近期四阶段

| 批次 | 并行交付 |
| --- | --- |
| 第一阶段 | [订阅模型可用性与实例管理、Codex 工具可靠性、多设备和多实例调度验收](architecture.md#27第一阶段交付与验收) |
| 第二阶段 | [Claude、Gemini、Antigravity 订阅的本机工具交接与运维诊断、真实双 Runner 验收](architecture.md#28第二阶段交付与验收)。无法安全交接时仅开放文本 |
| 第三阶段 | 项目共享额度、角色审计与告警、Runner 部署自动化 |
| 第四阶段 | 跨网关租约、故障切换、独立的集群扩缩容控制器 |

第一阶段验收基线为 [29b4db4d](https://github.com/Eleanor1018/NoraAPI/tree/29b4db4d)。[空回复回归与公网复测](codex-tool-reliability.md)中 10 次本机命令及最终答复全部匹配，历史空消息仍需追踪。[双项目验收](fleet-acceptance.md)覆盖了两台主机、两端官方 CLI、公网 WSS、撤权和取消。该阶段的双 Runner 实验使用回环模拟上游。

第二阶段已部署 [e55eeb58](https://github.com/Eleanor1018/NoraAPI/tree/e55eeb58)，包括并发调整和工具拒绝诊断。[Claude](claude-tools.md) 通过隔离的真实 CLI 单次工具往返，线上默认关闭。[Gemini CLI](gemini-tools.md) 保持文本模式。后续 [Antigravity MCP](antigravity-tools.md) 支持双端可选的多函数串行交接。两个独立 Codex Free 账号已通过[公网双实例验收](fleet-acceptance.md#公网双实例实测)，覆盖同主机双容器的并发、排空与断连。[Antigravity Linux 实例](antigravity.md#linux-公网验收)已用真实 Google 登录验证 Responses 与 Gemini 文本入口。Claude 和独立 Gemini CLI 仍待真实账号验收。

实测 Luna 通过指定实例的试调用。测试 Runner 的 Free 登录对 Sol 返回明确的 `modelNotFound`，另一登录直连成功。按实例和模型分别判断可用性。不要从单个账号推断全部订阅权益。试调与明确拒绝记录保留至 Gateway 重启，具体操作见[订阅试调](control-plane.md#逐模型试调与实例变更)。

## 实施顺序

Codex 已通过[单设备实测](#codex-单设备验收)。[Antigravity 本机测试](antigravity.md)和 [Linux 公网实测](antigravity.md#linux-公网验收)已记录。分开记录真实客户端、真实订阅与模拟上游的结果。下表按产品交付顺序排列，架构文档中的 P0 至 P3 是技术阶段。

| 顺序 | 范围 | 已有能力 | 下一步及验收条件 |
| --- | --- | --- | --- |
| 1 | 账号与订阅 | Codex、Claude、Gemini 和 Antigravity 均有身份检查、异常停派和[多模型订阅](runner-models.md)。Codex Free 已实测登录、文本和本机工具往返 | 完成 [P0.6](#第一项的交付顺序)。分别核实登录、对话、失效、恢复及实际用量归属，确认没有转向按量 API |
| 2 | 渠道与模型 | [渠道](control-plane.md#渠道与模型)可配置多个公开模型及映射，共享容量、凭据和速率限制。支持试调用、启用、换密、修改和下线 | 在实际部署验证换密、排空和长流。真实上游试调用单独授权 |
| 3 | 项目与接入 | [项目与密钥](control-plane.md#项目与密钥)支持项目暂停、有效期、公开模型白名单、并发、RPM 和无密钥的接入模板。入队和派发时复核 | 公网双实例已验证同名会话、排队撤权及转派期间的权限隔离。后续补齐项目共享额度和角色审计 |
| 4 | 资源调度 | [调度策略](control-plane.md#实例调度)已支持线程串行、会话亲和、额度保留线、优先级、负载、权重、项目轮转与选路原因 | 双实例已核对小样本混合场景的排队 P95、转派与缓存。下一步分机演练主机故障，测量持续混合负载下的排队与吞吐 |
| 5 | 客户端覆盖 | Codex Runner 已接入 Codex、Antigravity CLI 和 Claude Code。Claude、Gemini、Antigravity 订阅的[原生文本与 DeepSeek 直连工具往返](native-protocols.md)已通过离线回环 | [Responses WebSocket](responses-websocket.md) 和 [Codex 工具回传](luna-cache.md)已通过公网边缘代理的双实例验收。后续扩大长上下文和多工具样本。分别实测各厂商客户端默认配置、订阅文本和本机工具边界 |
| 6 | 运营与扩展 | 单管理员、单活网关，支持 SQLite 或 PostgreSQL。看板与日志共用时间筛选，[历史记录](control-plane.md#使用日志)默认保留最近 4096 条 | 多人开放前补角色、管理操作审计和告警。按需加入长期统计、预算和自动部署。多活前须实现共享租约、额度协调并完成故障演练 |

### 渠道回归验收

1. **共享连接**。先用模拟 API 配置一份凭据、两个公开模型和一个并发名额。两个模型同时请求时，最多一个上游请求执行。两条路由共用限速，模型映射和使用日志各自正确。旧配置可升级并重启恢复。
2. **显式启用**。新建连接默认待验证，普通请求不可选中。管理员明确发起试调用后，核对目标模型、协议、结果和计费路径，再启用。健康探测不得发起付费推理。
3. **安全变更**。长流进行中修改、换密或下线。已派发请求不切换、不重放，新请求按新配置处理，排队请求派发前复核权限。写入失败时旧配置仍可用。
4. **额度隔离**。以渠道每分钟限额 1 次为例，排队时吊销第一把密钥。出队时该请求应返回 401。第二把有效密钥仍可完成一次请求，再次调用才返回 429。见[网关回归测试](../internal/gateway/lease_test.go)和[预留额度测试](../internal/scheduler/channel_test.go)。

参考 New API 的[渠道生命周期](https://docs.newapi.pro/zh/docs/guide/feature-guide/admin/channel)、[密钥权限](https://docs.newapi.pro/zh/docs/guide/feature-guide/user/token)和[同层权重](https://github.com/QuantumNous/new-api/blob/bce0802e6b02de1c062065ae7a0284d184977898/model/channel_cache.go#L152-L217)。保留 CLI 登录凭据本地化、显式计费路径和派发后不重放的约束。远程仓库沙箱、平台充值及套餐暂不列入近期交付。

## 第一项的交付顺序

| 阶段 | 可验收结果 |
| --- | --- |
| P0.1 | Codex 账号、模型与默认额度进入调度和实例详情 |
| P0.2 | 三家共用监测器和脱敏状态契约。路由、注册、持久化和连接均校验认证方式 |
| P0.3 | Claude Code 独立登录、身份核对、文本流、结构化限额与异常停派 |
| P0.4 | Gemini CLI 独立 Google 登录、模型发现、文本流与认证异常停派，与 P0.3 并行 |
| P0.5 | 账号与订阅页面支持跨厂商筛选、接入、诊断、排空与恢复 |
| P0.6 | 按厂商分别在获授权的专用环境核验真实登录、对话、失效、恢复及计费路径 |

P0.1 至 P0.5 已有实现及离线验证。P0.6 仍需各厂商授权账号在线验收。参考 [分机验收](../deploy/edge/README.md)、[Codex 实测](../deploy/README.md#用管理台接通-codex)和 [Claude、Gemini 实测](../deploy/README.md#接入-claude-和-gemini-订阅)。

验收记录按厂商分别保留 CLI 版本、认证方式、测试时间、脱敏请求 ID、预期与实际结果。Codex 另需验证客户端能读取仅存在于本机的标记、续聊和取消。Claude、Gemini 的文本通过不代表 CLI 工具已验证。不得在记录中写入登录信息、请求正文或工具内容。

### Codex 单设备验收

2026-12-28 05:20 UTC · 网关和 Runner 使用 [aae11e2](https://github.com/Eleanor1018/NoraAPI/tree/aae11e2)，Mac 客户端和容器均使用 Codex CLI 0.179.0。独立容器通过官方浏览器登录 ChatGPT Free。临时项目 Key 仅允许 `gpt-5.6-luna`，后端使用订阅模式，未配置按量 API。

| 检查 | 预期与结果 | 脱敏请求 ID |
| --- | --- | --- |
| 容器直连 | 关闭模型回退，推理强度设为 `low`，1.06 秒后回复与预期一致 | 未经过网关 |
| HTTPS 文本 | 模型列表仅返回授权模型。Responses 请求返回 HTTP 200，随机标记完全匹配，客户端耗时 2.79 秒 | `OXV7…J7INSV` |
| [本机工具往返](../internal/codex/live_test.go) | `TestDeployedCLI` 通过。客户端读取本机临时文件，最终回复与文件中的随机标记一致。两次 SSE 请求均正常结束 | `7PSU…HHMTGX`、`JRMV…7XK5PN` |

网关共记录 3 次成功、0 次失败。已吊销临时项目 Key，确认无在途请求。耗时为单次观测。此次未覆盖跨设备隔离、主动取消或重新登录。

### 原生客户端调用 Luna

2026-12-28 06:00 UTC · [网关 4530b9b](https://github.com/Eleanor1018/NoraAPI/tree/4530b9b) 和现有 Codex 订阅 Runner。使用限定 `gpt-5.6-luna` 的临时 Key，分别在隔离目录中核对流式返回和仅存在于本机文件的随机内容。

| 客户端 | 协议 | 文本测试 | 本机工具及后续回复 |
| --- | --- | --- | --- |
| Antigravity CLI 1.6.4 | Gemini SSE | 通过，`PSCW…GM4NFK` | `read_file` 通过，`5RTP…BUOOJJ`、`7J5Q…L3RGOC` |
| Claude Code 2.1.309 | Messages SSE | 通过，`IAGD…HDELV4` | `Read` 通过，`RKPG…WDF75V`、`AOXH…LXUDZD` |

以上六次请求均返回 HTTP 200 并记录为已完成。原有 Codex 的 `TestDeployedCLI` 同时通过回归。验收 Key 已吊销。操作步骤见[客户端配置](../deploy/README.md#原生协议接入-codex-runner)。

2026-12-28 06:15 UTC · [网关 4dd9555](https://github.com/Eleanor1018/NoraAPI/tree/4dd9555) 上复测三款客户端的本地文件工具。Antigravity CLI 通过命令行指定 Gemini 提供商，无需改写用户配置。三款客户端的最终输出均与本机文件中的随机标记一致。六次请求全部成功，临时 Key 已撤销。

| 客户端 | 单次完整往返耗时 | 检查 |
| --- | --- | --- |
| Antigravity CLI | 7.58 秒 | `OUVI…5VZUCD`、`VNKQ…PY675X` |
| Claude Code | 6.59 秒 | `LTFH…2AXCFE`、`IWLU…JQQPYV` |
| Codex CLI | 9.96 秒 | `TestDeployedCLI` |

另用离线测试模拟网关超时、客户端主动取消与额度耗尽。超时和额度耗尽各自返回原生错误事件，客户端取消后停止写入并释放席位。测试未消耗真实订阅额度来触发限流。

## 第一项的状态约定

- 进程心跳只读缓存。官方 [Codex App Server](https://developers.openai.com/codex/app-server/) 在 Runner 内核对预期账号，通过 `account/rateLimits/read` 获取默认限额窗口，通过 `model/list` 查询配置模型。探测不请求推理，不能挤占真实任务的 CLI 状态目录。
- 网关只接收固定状态、是否列出、时间、用量百分比和窗口长度等白名单字段。账号、邮箱、工作区、凭据、厂商原文和模型清单均不离开 Runner。管理端按实例展示，不能将同一订阅的多个副本相加。
- 账号不符、需登录或官方明确禁止普通用量时，保持连接并停止给该实例派新单。模型未列出只用于诊断。百分比、重置时间、未知数据和瞬时故障均不能解除已知限制。解除实例限制不能解除人工排空或席位暂停。
- 兼容只上报身份的旧版 Runner。未知、真实零值、过期与离线分别展示。按量路径不接收订阅状态。厂商各自的观测边界见[账号与订阅](architecture.md#账号与订阅)。

## 验收

| 场景 | 预期结果 |
| --- | --- |
| 一个可用实例、一个登录异常实例 | 新请求只选前者。异常实例保留管理连接，重新登录核验后可再次入选 |
| 额度拒绝后重置时间过去 | 未得到明确允许前不按倒计时恢复。上游推理已触发的同席位同厂商订阅暂停仍需管理员复核恢复 |
| 探测和真实任务同时发生 | 心跳不等待官方服务。前台任务优先，后台任务可取消，不并发占用同一个状态目录 |
| 两台设备、不同项目同时工作 | 各自读本机独有标记，分别续聊与取消。吊销其一不影响另一设备，不存聊天正文 |
| 真实订阅 | 用专用账号核对管理页与官方 CLI 的窗口、状态和模型，再执行[真实工具往返测试](../deploy/README.md#用管理台接通-codex)。离线模拟测试不能替代此项 |
