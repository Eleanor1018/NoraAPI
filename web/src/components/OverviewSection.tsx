import { Activity, CheckCircle2, Layers, Server } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import type { GatewayStatus } from '@/lib/api'
import { computeSuccessRate, formatCount, formatRate } from '@/lib/format'
import { cn } from '@/lib/utils'

interface OverviewSectionProps {
  status: GatewayStatus
}

export function OverviewSection({ status }: OverviewSectionProps) {
  const totalWorkers = status.workers.length
  const idle = new Map<string, number>()
  for (const w of status.workers) {
    if (w.healthy && !w.draining && !w.busy) {
      idle.set(w.seat, (idle.get(w.seat) ?? 0) + 1)
    }
  }

  const schedulableCount = status.seats.reduce(
    (sum, s) =>
      sum +
      (s.paused
        ? 0
        : Math.min(idle.get(s.id) ?? 0, Math.max(0, s.capacity - s.active))),
    0,
  )
  const totalCapacity = status.seats.reduce((sum, s) => sum + s.capacity, 0)
  const busyCount = status.workers.filter((w) => w.busy).length
  const healthyCount = status.workers.filter((w) => w.healthy).length
  const drainingCount = status.workers.filter((w) => w.draining).length
  const unhealthyCount = status.workers.filter((w) => !w.healthy).length
  const pausedSeats = status.seats.filter((s) => s.paused).length

  const queueLimit = status.queue_limit
  const queuePercent =
    queueLimit > 0
      ? Math.round(Math.min(1, status.queued / queueLimit) * 100)
      : 0
  const queueFull = queueLimit > 0 && status.queued >= queueLimit

  const totalHandled = status.completed + status.failed
  const successRate = computeSuccessRate(status.completed, status.failed)

  return (
    <section
      aria-label="核心指标"
      className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4"
    >
      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">请求队列</CardTitle>
          <Layers className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div
            className={cn(
              'text-2xl font-bold tabular-nums',
              queueFull && 'text-destructive',
            )}
          >
            {formatCount(status.queued)}
            <span className="text-base font-normal text-muted-foreground">
              {' '}
              / {formatCount(queueLimit)}
            </span>
          </div>
          <p className="mt-1 text-xs text-muted-foreground tabular-nums">
            {queueLimit > 0 ? `占用 ${queuePercent}%` : '上限 0'}
          </p>
        </CardContent>
      </Card>

      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">可用并发</CardTitle>
          <Activity className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className="text-2xl font-bold tabular-nums">
            {formatCount(schedulableCount)}
            <span className="text-base font-normal text-muted-foreground">
              {' '}
              / {formatCount(totalCapacity)}
            </span>
          </div>
          <p className="mt-1 text-xs text-muted-foreground tabular-nums">
            执行中 {formatCount(busyCount)}
            {pausedSeats > 0 ? (
              <span className="text-amber-600 dark:text-amber-400">
                {' '}
                · 暂停席位 {formatCount(pausedSeats)}
              </span>
            ) : null}
          </p>
        </CardContent>
      </Card>

      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">健康实例</CardTitle>
          <Server className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className="text-2xl font-bold tabular-nums">
            {formatCount(healthyCount)}
            <span className="text-base font-normal text-muted-foreground">
              {' '}
              / {formatCount(totalWorkers)}
            </span>
          </div>
          <p className="mt-1 text-xs text-muted-foreground tabular-nums">
            排空 {formatCount(drainingCount)} ·{' '}
            <span className={cn(unhealthyCount > 0 && 'text-destructive')}>
              异常 {formatCount(unhealthyCount)}
            </span>
          </p>
        </CardContent>
      </Card>

      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">已完成请求</CardTitle>
          <CheckCircle2 className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className="text-2xl font-bold tabular-nums">
            {formatCount(status.completed)}
          </div>
          <p className="mt-1 text-xs text-muted-foreground tabular-nums">
            <span className={cn(status.failed > 0 && 'text-destructive')}>
              失败 {formatCount(status.failed)}
            </span>
            {totalHandled > 0 ? ` · 成功率 ${formatRate(successRate)}` : ''}
          </p>
        </CardContent>
      </Card>
    </section>
  )
}
