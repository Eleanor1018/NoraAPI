import { Activity, CheckCircle2, Layers, Server } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import type { GatewayStatus } from '@/lib/api'
import {
  computeSuccessRate,
  formatCount,
  formatRate,
  getWorkerFreeSlots,
  isWorkerSeatPaused,
} from '@/lib/format'
import { cn } from '@/lib/utils'

interface OverviewSectionProps {
  status: GatewayStatus
}

export function OverviewSection({ status }: OverviewSectionProps) {
  const totalWorkers = status.workers.length
  const seatMap = new Map(status.seats.map((s) => [s.id, s]))
  const freeBySeat = new Map<string, number>()
  let unseatedFree = 0
  let unseatedCapacity = 0
  for (const w of status.workers) {
    const seat = seatMap.get(w.seat)
    const free = getWorkerFreeSlots(w, seat)
    if (seat) {
      freeBySeat.set(seat.id, (freeBySeat.get(seat.id) ?? 0) + free)
    } else {
      unseatedFree += free
      unseatedCapacity += w.capacity
    }
  }

  const schedulableCount =
    status.seats.reduce(
      (sum, s) => sum + Math.min(freeBySeat.get(s.id) ?? 0, Math.max(0, s.capacity - s.active)),
      0,
    ) + unseatedFree
  const totalCapacity = status.seats.reduce((sum, s) => sum + s.capacity, 0) + unseatedCapacity
  const activeCount = status.workers.reduce((sum, w) => sum + w.active, 0)
  const availableCount = status.workers.filter(
    (w) => w.healthy && !w.draining && !isWorkerSeatPaused(w, seatMap.get(w.seat)),
  ).length
  const runnerCount = status.workers.filter((w) => w.kind === 'runner').length
  const apiCount = status.workers.filter((w) => w.kind === 'api').length
  const drainingCount = status.workers.filter((w) => w.draining).length
  const unhealthyCount = status.workers.filter((w) => !w.healthy).length
  const pausedSeats = status.seats.filter((s) => s.paused).length

  const queueLimit = status.queue_limit
  const queuePercent =
    queueLimit > 0 ? Math.round(Math.min(1, status.queued / queueLimit) * 100) : 0
  const queueFull = queueLimit > 0 && status.queued >= queueLimit

  const totalHandled = status.completed + status.failed
  const successRate = computeSuccessRate(status.completed, status.failed)

  return (
    <section aria-label="核心指标" className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">请求队列</CardTitle>
          <Layers className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className={cn('text-2xl font-bold tabular-nums', queueFull && 'text-destructive')}>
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
            执行中 {formatCount(activeCount)}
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
          <CardTitle className="text-sm font-medium">可用后端</CardTitle>
          <Server className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className="text-2xl font-bold tabular-nums">
            {formatCount(availableCount)}
            <span className="text-base font-normal text-muted-foreground">
              {' '}
              / {formatCount(totalWorkers)}
            </span>
          </div>
          <p className="mt-1 text-xs text-muted-foreground tabular-nums">
            {apiCount > 0 ? (
              <>
                {runnerCount > 0 ? `Runner ${formatCount(runnerCount)} · ` : ''}
                API {formatCount(apiCount)}
                {drainingCount > 0 ? ` · 排空 ${formatCount(drainingCount)}` : ''}
                {unhealthyCount > 0 ? (
                  <span className="text-destructive"> · 异常 {formatCount(unhealthyCount)}</span>
                ) : null}
              </>
            ) : (
              <>
                排空 {formatCount(drainingCount)} ·{' '}
                <span className={cn(unhealthyCount > 0 && 'text-destructive')}>
                  异常 {formatCount(unhealthyCount)}
                </span>
              </>
            )}
          </p>
        </CardContent>
      </Card>

      <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
          <CardTitle className="text-sm font-medium">已完成请求</CardTitle>
          <CheckCircle2 className="size-4 text-muted-foreground" />
        </CardHeader>
        <CardContent>
          <div className="text-2xl font-bold tabular-nums">{formatCount(status.completed)}</div>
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
