# Operations API

The console at /admin/ uses a dedicated operator token via Authorization: Bearer. Never pass a platform key or a CLI credential here. API errors use HTTP status and {"error":{"message":"..."}}. The control plane never exposes prompt content, platform keys or worker secrets.

GET /admin/api/status

```json
{
  "workers": [
    {"id":"pod-0","provider":"codex","model":"gpt-5.4","seat":"seat-a","healthy":true,"draining":false,"busy":true,"completed":35,"failed":2,"last_seen":"2026-01-01T12:00:00Z"}
  ],
  "queued":2,"queue_limit":64,"completed":35,"failed":2,"uptime_seconds":123,
  "seats":[{"id":"seat-a","capacity":1,"active":1}]
}
```

last_seen is nullable. Statistics and drain flags are scoped to this scheduler process. Draining stops new assignments without interrupting the current request. A worker handles one request at a time. Seat concurrency is shared across its workers.

PUT /admin/api/workers/{id}/drain with Content-Type application/json and body {"draining":true} or {"draining":false} returns 204 on success.

Each seat also has a boolean `paused`. An upstream quota-exhaustion event pauses the whole seat. POST /admin/api/seats/{id}/resume uses the operator token and returns 204. Only resume after confirming the entitlement has recovered. Stats count admitted turns. Waiting requests that never ran are not counted as completed or failed.
