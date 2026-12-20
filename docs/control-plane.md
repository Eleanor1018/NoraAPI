# 管理接口

管理台位于 `/admin/`。请求 `/admin/api/` 时使用独立运维令牌 `Authorization: Bearer <operator-token>`。运维令牌不能访问模型。平台 Key、Runner Token、上游 Key、目标地址和会话正文不会出现在状态接口。

## 从空网关开始

`deploy/control.json` 只配置运维令牌变量名和排队参数。建议第一次部署使用此清单并开启数据库。网页与管理 API 共用同一套校验。

| 操作 | 请求 | 请求体示例或结果 |
| --- | --- | --- |
| 新建席位 | `POST /admin/api/seats` | `{"id":"seat-a","capacity":2}` |
| 新建后端 | `POST /admin/api/backends` | 见下方示例，成功返回 201 与后端 ID |
| 签发密钥 | `POST /admin/api/keys` | `{"seat":"seat-a","name":"MacBook Pro"}`。201 响应仅此一次包含 `key` |
| 吊销密钥 | `DELETE /admin/api/keys/{id}` | 用状态接口返回的 ID，成功返回 204，可重复调用 |

新建的反向 Runner 等待同一身份的实例上线。将 `secret` 安全地交给 Runner 作为 `NORA_WORKER_KEY`。直达模式改用 `"connection":"http"` 并提供 `url`。同席位的 Key 共享模型权限和并发上限，各自独立吊销。网关在接收请求和调度出队时检查凭据，已执行的请求仍可完成。清单中由环境变量注入的固定 Key 需在部署侧轮换。

```json
{
  "id":"codex-0", "kind":"runner", "seat":"seat-a", "model":"gpt-6-sol",
  "provider":"codex", "protocol":"responses", "connection":"reverse",
  "secret":"<请替换为至少32字符的独立随机令牌>"
}
```

直连 API 后端在创建后立即可调度。网关只检查连接参数和路由一致性，真实调用才能验证供应商权限。管理接口只接收 `secret`，禁止从浏览器指定服务端环境变量。不要在反向代理、审计系统或调试工具记录请求体或签发响应。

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

## 查看状态

`GET /admin/api/status` 返回单个网关的状态。沿用 `workers` 字段以兼容旧管理工具。每项代表一个可单独排空的后端。

```json
{
  "storage":"sqlite",
  "keys":[{"id":"k-example","seat":"seat-a","name":"MacBook Pro","created_at":"2026-01-01T10:00:00Z","revoked":false}],
  "workers": [
    {
      "id": "api-0", "kind": "api", "provider": "openai",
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
| `healthy` / `last_seen` | Runner 记录身份探测。API 在冷却期以外可调度，时间为最近一次成功转发，初始为空。网关不通过付费请求探活 |
| `busy` / `active` / `capacity` | 已满、运行中、后端上限。席位并发是另一层上限 |
| `rpm` | API 令牌桶每分钟补充量。0 表示不额外限速。突发量取 rpm 和 capacity 的较小值 |
| `pending` | 已配置但尚未启用的后端，字段同 workers。不会接收模型请求，也不接受反向注册 |
| `paused` | 当前席位的 Runner 订阅已暂停。独立 API 路由仍可调度 |

## 运维操作

| 操作 | 请求 | 效果 |
| --- | --- | --- |
| 接入 | `POST /admin/api/workers/{id}/activate` | 激活清单内标记 pending 的后端。重复激活幂等。激活操作不能修改地址或引用新的环境变量 |
| 排空或恢复 | `PUT /admin/api/workers/{id}/drain`，JSON 请求体为 `{"draining":true}` 或 `{"draining":false}` | 排空后停止新请求，等待在途任务自然结束 |
| 恢复席位 | `POST /admin/api/seats/{id}/resume` | 解除 CLI 额度暂停。操作前先核对实际额度 |

成功返回 204。身份错误返回 401，找不到资源返回 404，无效请求体返回 400。`storage` 为 `sqlite` 或 `postgres` 时，管理端新增的席位、后端、密钥摘要、吊销记录、激活、排空和席位暂停均可跨重启恢复。`memory` 模式下操作仅在当前进程有效。计数和队列始终只留在内存中。统计计入获准执行的请求，未获得容量的排队请求不计入完成或失败。
