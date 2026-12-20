# 管理接口

管理台位于 `/admin/`。请求 `/admin/api/` 时使用独立运维令牌 `Authorization: Bearer <operator-token>`。运维令牌不能访问模型。平台 Key、Runner Token、上游 Key、目标地址和会话正文不会出现在状态接口。

## 查看状态

`GET /admin/api/status` 返回单个网关的状态。沿用 `workers` 字段以兼容旧管理工具。每项代表一个可单独排空的后端。

```json
{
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
| `protocol` | `responses` 或 `chat_completions`。客户端选择公开的 `model` |
| `healthy` / `last_seen` | Runner 记录身份探测。API 在冷却期以外可调度，时间为最近一次成功转发，初始为空。网关不通过付费请求探活 |
| `busy` / `active` / `capacity` | 已满、运行中、后端上限。席位并发是另一层上限 |
| `rpm` | API 令牌桶每分钟补充量。0 表示不额外限速。突发量取 rpm 和 capacity 的较小值 |
| `pending` | 已配置但尚未启用的后端，字段同 workers。不会接收模型请求，也不接受反向注册 |
| `paused` | 当前席位的 Runner 订阅已暂停。独立 API 路由仍可调度 |

## 运维操作

| 操作 | 请求 | 效果 |
| --- | --- | --- |
| 接入 | `POST /admin/api/workers/{id}/activate` | 激活清单内标记 pending 的后端。重复激活幂等。无法通过接口注入 URL 或选择任意环境变量 |
| 排空或恢复 | `PUT /admin/api/workers/{id}/drain`，JSON 请求体为 `{"draining":true}` 或 `{"draining":false}` | 排空后停止新请求，等待在途任务自然结束 |
| 恢复席位 | `POST /admin/api/seats/{id}/resume` | 解除 CLI 额度暂停。操作前先核对实际额度 |

成功返回 204。身份错误返回 401，找不到资源返回 404，无效请求体返回 400。接入、排空、席位暂停、计数和排队状态保存在内存。需要永久生效时更新清单并重启。统计计入获准执行的请求，未获得容量的排队请求不计入完成或失败。
