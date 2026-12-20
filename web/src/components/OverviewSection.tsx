import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  Layers,
  Server,
  XCircle,
} from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import type { GatewayStatus } from '@/lib/api'
import {
  computeSuccessRate,
  formatCount,
  formatRate,
  formatUptime,
} from '@/lib/format'
import { cn } from '@/lib/utils'

interface OverviewSectionProps {
  status: GatewayStatus
}

export function OverviewSection({ status }: OverviewSectionProps) {
  const totalWorkers = status.workers.length
  const idle = new Map<string, number>()
  for (const w of status.workers) {
    if (w.healthy && !w.draining && !w.busy) idle.set(w.seat, (idle.get(w.seat) ?? 0) + 1)
  }
  const schedulableCount = status.seats.reduce(
    (sum, s) => sum + (s.paused ? 0 : Math.min(idle.get(s.id) ?? 0, Math.max(0, s.capacity - s.active))), 0,
  )
  const capacity = status.seats.reduce((sum, s) => sum + s.capacity, 0)
  const busyCount = status.workers.filter((w) => w.busy).length

  // Strictly disjoint visual posture partition so the segmented bar always sums to totalWorkers.
  const readyIdleCount = status.workers.filter(
    (w) => w.healthy && !w.draining && !w.busy,
  ).length
  const activeDispatchCount = status.workers.filter(
    (w) => w.healthy && !w.draining && w.busy,
  ).length
  const healthyDrainingCount = status.workers.filter(
    (w) => w.healthy && w.draining,
  ).length
  const unhealthyCount = status.workers.filter((w) => !w.healthy).length

  const queueLimit = status.queue_limit
  const queueRatio =
    queueLimit > 0 ? Math.min(1, status.queued / queueLimit) : 0
  const queuePercent = Math.round(queueRatio * 100)

  const queueState =
    queueLimit > 0 && status.queued >= queueLimit
      ? { label: '队列已满', badge: 'error' as const, bar: 'bg-error' }
      : queueRatio >= 0.75
        ? { label: '背压偏高', badge: 'warning' as const, bar: 'bg-warning' }
        : status.queued > 0
          ? { label: '排队处理中', badge: 'info' as const, bar: 'bg-primary' }
          : { label: '队列畅通', badge: 'success' as const, bar: 'bg-success' }

  const successRate = computeSuccessRate(status.completed, status.failed)
  const totalHandled = status.completed + status.failed

  const postureSegments = [
    {
      key: 'ready',
      label: '空闲',
      count: readyIdleCount,
      barClass: 'bg-success',
      dotClass: 'bg-success',
    },
    {
      key: 'busy',
      label: '执行中',
      count: activeDispatchCount,
      barClass: 'bg-info',
      dotClass: 'bg-info',
    },
    {
      key: 'draining',
      label: '排空中',
      count: healthyDrainingCount,
      barClass: 'bg-warning',
      dotClass: 'bg-warning',
    },
    {
      key: 'unhealthy',
      label: '健康异常',
      count: unhealthyCount,
      barClass: 'bg-error',
      dotClass: 'bg-error',
    },
  ]

  return (
    <section aria-label="网关实时概览" className="grid grid-cols-1 gap-4 lg:grid-cols-12">
      {/* Primary Hero Card: Queue Backpressure & Runtime */}
      <Card className="flex flex-col justify-between lg:col-span-5">
        <CardContent className="flex h-full flex-col justify-between gap-5 p-6">
          <div className="space-y-4">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-xs font-medium text-on-surface-variant">
                <Layers className="h-4 w-4 text-primary" />
                <span>请求队列</span>
              </div>
              <Badge variant={queueState.badge}>{queueState.label}</Badge>
            </div>

            <div className="flex items-baseline justify-between gap-3">
              <div className="flex items-baseline gap-2 tabular-nums">
                <span className="text-4xl font-semibold tracking-tight text-on-surface">
                  {formatCount(status.queued)}
                </span>
                <span className="text-base font-medium text-on-surface-variant">
                  / {formatCount(queueLimit)}
                </span>
              </div>
              <span className="rounded-full bg-surface-container-low px-2.5 py-1 font-mono text-xs font-medium text-on-surface-variant tabular-nums">
                {queueLimit > 0 ? `${queuePercent}%` : '上限 0'}
              </span>
            </div>

            <div
              role="progressbar"
              aria-label="队列占用比例"
              aria-valuenow={status.queued}
              aria-valuemin={0}
              aria-valuemax={queueLimit}
              className="h-2.5 w-full overflow-hidden rounded-full bg-surface-container-high"
            >
              <div
                className={cn(
                  'h-full rounded-full transition-all duration-300 ease-out',
                  queueState.bar,
                )}
                style={{
                  width: `${status.queued > 0 && queueLimit > 0 ? Math.max(4, queuePercent) : 0}%`,
                }}
              />
            </div>
          </div>

          <div className="grid grid-cols-3 gap-2.5 rounded-[18px] bg-surface-container-low p-3.5">
            <div className="min-w-0 space-y-1">
              <div className="flex items-center gap-1 text-[11px] text-on-surface-variant">
                <Clock className="h-3 w-3 shrink-0" />
                <span className="truncate">运行时长</span>
              </div>
              <p className="truncate text-sm font-semibold text-on-surface tabular-nums">
                {formatUptime(status.uptime_seconds)}
              </p>
            </div>

            <div className="min-w-0 space-y-1 border-l border-outline-variant/65 pl-2.5">
              <div className="flex items-center gap-1 text-[11px] text-on-surface-variant">
                <Server className="h-3 w-3 shrink-0" />
                <span className="truncate">可用并发</span>
              </div>
              <p className="text-sm font-semibold text-on-surface tabular-nums">
                {formatCount(schedulableCount)}
                <span className="font-normal text-on-surface-variant">
                  {' '}
                  / {formatCount(capacity)}
                </span>
              </p>
            </div>

            <div className="min-w-0 space-y-1 border-l border-outline-variant/65 pl-2.5">
              <div className="flex items-center gap-1 text-[11px] text-on-surface-variant">
                <Activity className="h-3 w-3 shrink-0" />
                <span className="truncate">执行中</span>
              </div>
              <p className="text-sm font-semibold text-on-surface tabular-nums">
                {formatCount(busyCount)}
                <span className="font-normal text-on-surface-variant">
                  {' '}
                  / {formatCount(totalWorkers)}
                </span>
              </p>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Right Column: Throughput Totals + Fleet Posture */}
      <div className="grid grid-cols-1 gap-4 lg:col-span-7">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Card>
            <CardContent className="flex h-full flex-col justify-between gap-3 p-5.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-on-surface-variant">
                  已完成请求
                </span>
                <span className="inline-flex h-8 w-8 items-center justify-center rounded-full bg-success-container text-on-success-container">
                  <CheckCircle2 className="h-4 w-4" />
                </span>
              </div>
              <div className="flex items-baseline justify-between gap-2">
                <span className="text-3xl font-semibold tracking-tight text-on-surface tabular-nums">
                  {formatCount(status.completed)}
                </span>
                <Badge variant={totalHandled > 0 ? 'success' : 'tonal'}>
                  {totalHandled > 0
                    ? `成功率 ${formatRate(successRate)}`
                    : '暂无记录'}
                </Badge>
              </div>
            </CardContent>
          </Card>

          <Card
            className={cn(
              status.failed > 0 && 'border-error/25 bg-error-container/20',
            )}
          >
            <CardContent className="flex h-full flex-col justify-between gap-3 p-5.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-on-surface-variant">
                  失败请求
                </span>
                <span
                  className={cn(
                    'inline-flex h-8 w-8 items-center justify-center rounded-full',
                    status.failed > 0
                      ? 'bg-error-container text-on-error-container'
                      : 'bg-surface-container text-on-surface-variant',
                  )}
                >
                  {status.failed > 0 ? (
                    <AlertTriangle className="h-4 w-4" />
                  ) : (
                    <XCircle className="h-4 w-4" />
                  )}
                </span>
              </div>
              <div className="flex items-baseline justify-between gap-2">
                <span
                  className={cn(
                    'text-3xl font-semibold tracking-tight tabular-nums',
                    status.failed > 0 ? 'text-on-error-container' : 'text-on-surface',
                  )}
                >
                  {formatCount(status.failed)}
                </span>
                <Badge variant={status.failed > 0 ? 'error' : 'tonal'}>
                  {status.failed > 0 && totalHandled > 0
                    ? `占比 ${((status.failed / totalHandled) * 100).toFixed(1)}%`
                    : '暂无失败'}
                </Badge>
              </div>
            </CardContent>
          </Card>
        </div>

        {/* Fleet Posture Distribution */}
        <Card>
          <CardContent className="space-y-3.5 p-5.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-on-surface-variant">
                实例状态
              </span>
              <span className="text-xs text-on-surface-variant tabular-nums">
                共 {formatCount(totalWorkers)} 个工作实例
              </span>
            </div>

            {totalWorkers > 0 ? (
              <div
                aria-label="实例状态分布"
                className="flex h-3 w-full overflow-hidden rounded-full bg-surface-container-high"
              >
                {postureSegments.map((seg) =>
                  seg.count > 0 ? (
                    <div
                      key={seg.key}
                      title={`${seg.label}：${seg.count}`}
                      className={cn(
                        'h-full transition-all duration-300 first:rounded-l-full last:rounded-r-full',
                        seg.barClass,
                      )}
                      style={{ width: `${(seg.count / totalWorkers) * 100}%` }}
                    />
                  ) : null,
                )}
              </div>
            ) : (
              <div className="flex h-3 w-full items-center rounded-full bg-surface-container-high" />
            )}

            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 pt-0.5">
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5">
                {postureSegments.map((seg) => (
                  <div
                    key={seg.key}
                    className="flex items-center gap-1.5 text-xs text-on-surface-variant tabular-nums"
                  >
                    <span
                      aria-hidden="true"
                      className={cn('h-2 w-2 rounded-full', seg.dotClass)}
                    />
                    <span>{seg.label}</span>
                    <span className="font-semibold text-on-surface">
                      {formatCount(seg.count)}
                    </span>
                  </div>
                ))}
              </div>
            </div>

            <p className="border-t border-outline-variant/55 pt-2.5 text-[11px] leading-relaxed text-on-surface-variant">
              统计计数与排空标记仅归属当前调度器进程；单实例单并发，席位并发由同席位实例共享。
            </p>
          </CardContent>
        </Card>
      </div>
    </section>
  )
}
