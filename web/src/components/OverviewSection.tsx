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

  const cardClass =
    'gap-3 py-4 transition-all duration-200 hover:border-primary/20 hover:shadow-[0_2px_6px_rgba(67,33,120,0.05),0_12px_28px_-12px_rgba(113,65,198,0.14)] sm:py-5'
  const iconBoxClass =
    'flex size-8 shrink-0 items-center justify-center rounded-xl ring-1 ring-inset ring-black/[0.04] dark:ring-white/[0.08] sm:size-10 sm:rounded-[14px]'

  return (
    <section aria-label="核心指标" className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
      <Card className={cardClass}>
        <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0 px-3.5 pb-0 sm:px-5">
          <CardTitle className="text-[13px] font-medium text-muted-foreground sm:text-sm">
            请求队列
          </CardTitle>
          <span
            aria-hidden="true"
            className={cn(
              iconBoxClass,
              queueFull
                ? 'bg-destructive/12 text-destructive'
                : 'bg-[#efe7ff] text-[#6d3cc5] dark:bg-primary/20 dark:text-primary',
            )}
          >
            <Layers className="size-4 sm:size-[19px]" />
          </span>
        </CardHeader>
        <CardContent className="px-3.5 sm:px-5">
          <div
            className={cn(
              'text-2xl leading-none font-bold tracking-[-0.03em] text-foreground tabular-nums sm:text-[1.875rem]',
              queueFull && 'text-destructive',
            )}
          >
            {formatCount(status.queued)}
            <span className="text-sm font-medium tracking-normal text-muted-foreground/75 sm:text-base">
              {' '}
              / {formatCount(queueLimit)}
            </span>
          </div>
          <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground tabular-nums sm:mt-2.5 sm:text-xs">
            {queueLimit > 0 ? `占用 ${queuePercent}%` : '上限 0'}
          </p>
        </CardContent>
      </Card>

      <Card className={cardClass}>
        <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0 px-3.5 pb-0 sm:px-5">
          <CardTitle className="text-[13px] font-medium text-muted-foreground sm:text-sm">
            可用并发
          </CardTitle>
          <span
            aria-hidden="true"
            className={cn(
              iconBoxClass,
              'bg-[#eaefff] text-[#4b56c6] dark:bg-indigo-500/20 dark:text-indigo-300',
            )}
          >
            <Activity className="size-4 sm:size-[19px]" />
          </span>
        </CardHeader>
        <CardContent className="px-3.5 sm:px-5">
          <div className="text-2xl leading-none font-bold tracking-[-0.03em] text-foreground tabular-nums sm:text-[1.875rem]">
            {formatCount(schedulableCount)}
            <span className="text-sm font-medium tracking-normal text-muted-foreground/75 sm:text-base">
              {' '}
              / {formatCount(totalCapacity)}
            </span>
          </div>
          <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground tabular-nums sm:mt-2.5 sm:text-xs">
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

      <Card className={cardClass}>
        <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0 px-3.5 pb-0 sm:px-5">
          <CardTitle className="text-[13px] font-medium text-muted-foreground sm:text-sm">
            可用后端
          </CardTitle>
          <span
            aria-hidden="true"
            className={cn(
              iconBoxClass,
              'bg-[#f6e8f9] text-[#943e8f] dark:bg-fuchsia-500/20 dark:text-fuchsia-300',
            )}
          >
            <Server className="size-4 sm:size-[19px]" />
          </span>
        </CardHeader>
        <CardContent className="px-3.5 sm:px-5">
          <div className="text-2xl leading-none font-bold tracking-[-0.03em] text-foreground tabular-nums sm:text-[1.875rem]">
            {formatCount(availableCount)}
            <span className="text-sm font-medium tracking-normal text-muted-foreground/75 sm:text-base">
              {' '}
              / {formatCount(totalWorkers)}
            </span>
          </div>
          <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground tabular-nums sm:mt-2.5 sm:text-xs">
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

      <Card className={cardClass}>
        <CardHeader className="flex flex-row items-center justify-between gap-2 space-y-0 px-3.5 pb-0 sm:px-5">
          <CardTitle className="text-[13px] font-medium text-muted-foreground sm:text-sm">
            已完成请求
          </CardTitle>
          <span
            aria-hidden="true"
            className={cn(
              iconBoxClass,
              'bg-[#e3f5ef] text-[#1d7a66] dark:bg-emerald-500/20 dark:text-emerald-300',
            )}
          >
            <CheckCircle2 className="size-4 sm:size-[19px]" />
          </span>
        </CardHeader>
        <CardContent className="px-3.5 sm:px-5">
          <div className="text-2xl leading-none font-bold tracking-[-0.03em] text-foreground tabular-nums sm:text-[1.875rem]">
            {formatCount(status.completed)}
          </div>
          <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground tabular-nums sm:mt-2.5 sm:text-xs">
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
