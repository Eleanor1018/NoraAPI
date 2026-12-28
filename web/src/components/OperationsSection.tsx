import { ArrowUpRight, Clock, Layers, Link2, Pause, Server } from 'lucide-react'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { MetricTile, resources, share } from '@/components/metrics/MetricTile'
import { PerformanceStats } from '@/components/metrics/PerformanceStats'
import { TrendChart } from '@/components/metrics/TrendChart'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { formatCount, formatWorkerKind, isWorkerSeatPaused } from '@/lib/format'
import type { Metrics, PanelProps } from '@/lib/metrics'
import { formatLatency, formatOutcome, formatReason } from '@/lib/request-format'
import { cn } from '@/lib/utils'

const outcomes = [
  ['completed', 'bg-chart-2'],
  ['failed', 'bg-destructive'],
  ['incomplete', 'bg-chart-5'],
  ['cancelled', 'bg-chart-4'],
  ['rejected', 'bg-chart-3'],
] as const

const latencyRows = [
  ['duration', '总耗时', 'bg-chart-1'],
  ['first', '首字', 'bg-chart-2'],
  ['queue', '排队', 'bg-chart-4'],
] as const

function LatencyTable({ metrics }: { metrics: Metrics | null }) {
  return (
    <Card className="min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
      <h2 className="flex min-h-8 items-center text-[15px] font-semibold">延迟分布</h2>
      <table aria-label="延迟分布" className="w-full flex-1 text-right text-xs tabular-nums">
        <thead>
          <tr className="h-8 text-muted-foreground">
            <th className="text-left font-normal">阶段</th>
            {['样本', 'P50', 'P95', 'P99'].map((name) => (
              <th key={name} className="font-normal">
                {name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {latencyRows.map(([key, label, color]) => {
            const row = metrics?.[key]
            return (
              <tr key={key} className="h-11 border-t border-border/70">
                <th scope="row" className="text-left font-medium">
                  <span className={cn('mr-2 hidden size-2 rounded-full sm:inline-block', color)} />
                  {label}
                </th>
                <td>{row ? formatCount(row.samples) : '—'}</td>
                <td>{formatLatency(row?.p50_ms)}</td>
                <td className="font-semibold text-primary">{formatLatency(row?.p95_ms)}</td>
                <td>{formatLatency(row?.p99_ms)}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
      <div className="flex items-center gap-2 rounded-2xl bg-muted/75 px-3 py-3 text-xs">
        <Link2 className="size-4 text-primary" />
        会话亲和命中
        <strong className="ml-auto tabular-nums">
          {metrics ? `${formatCount(metrics.affinity_hits)} / ${formatCount(metrics.dispatched)}` : '—'}
        </strong>
      </div>
    </Card>
  )
}

function Results({ metrics, onNavigate }: Pick<PanelProps, 'metrics' | 'onNavigate'>) {
  const total = metrics?.summary.requests ?? 0
  const reasons = metrics?.reasons.slice(0, 5)
  return (
    <Card className="@container min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
      <div className="flex items-center justify-between">
        <h2 className="text-[15px] font-semibold">请求结果</h2>
        <Button
          variant="ghost"
          size="sm"
          className="-mr-2 gap-1 text-xs text-primary"
          onClick={() => onNavigate('requests')}
        >
          查看日志 <ArrowUpRight className="size-3.5" />
        </Button>
      </div>
      <div className="flex h-2 w-full overflow-hidden rounded-full bg-muted" aria-hidden>
        {total > 0 &&
          metrics &&
          outcomes.map(([key, color]) => (
            <div key={key} className={color} style={{ width: `${(100 * metrics.summary[key]) / total}%` }} />
          ))}
      </div>
      <dl className="grid grid-cols-3 gap-3 @md:grid-cols-5">
        {outcomes.map(([key, color]) => (
          <div key={key}>
            <dt className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <span className={cn('size-2 rounded-full', color)} />
              {formatOutcome(key)}
            </dt>
            <dd className="mt-1 text-lg font-semibold tabular-nums">
              {metrics ? formatCount(metrics.summary[key]) : '—'}
            </dd>
          </div>
        ))}
      </dl>
      <div className="flex flex-1 flex-col gap-3 border-t border-border/70 pt-4">
        <h3 className="text-xs font-medium text-muted-foreground">主要异常原因</h3>
        {!reasons?.length ? (
          <div className="grid min-h-12 flex-1 place-items-center rounded-xl bg-muted/40 text-xs text-muted-foreground">
            {metrics ? '暂无异常' : '—'}
          </div>
        ) : (
          reasons.map(({ reason, count }) => (
            <div key={reason} className="flex items-center gap-2 text-xs">
              <span className="min-w-0 flex-1 truncate" title={reason}>
                {formatReason(reason)}
              </span>
              <div className="h-1.5 w-1/3 rounded-full bg-muted">
                <div
                  className="h-full rounded-full bg-chart-5"
                  style={{ width: `${(100 * count) / reasons[0].count}%` }}
                />
              </div>
              <span className="min-w-8 text-right font-semibold tabular-nums">{formatCount(count)}</span>
            </div>
          ))
        )}
      </div>
    </Card>
  )
}

function priority(worker: WorkerStatus, seat?: SeatStatus) {
  if (!worker.healthy) return 0
  if (worker.draining) return 1
  if (isWorkerSeatPaused(worker, seat)) return 2
  return worker.active || worker.busy ? 3 : 4
}

function WorkerLoad({ status, onInspect, onNavigate }: Omit<PanelProps, 'metrics' | 'window'>) {
  const seats = new Map(status.seats.map((seat) => [seat.id, seat]))
  const workers = status.workers
    .map((worker) => ({
      worker,
      rank: priority(worker, seats.get(worker.seat)),
      load: worker.active / Math.max(1, worker.capacity),
    }))
    .sort((a, b) => a.rank - b.rank || b.load - a.load)
    .slice(0, 6)
  return (
    <Card className="min-w-0 gap-2 rounded-3xl p-4 sm:p-5">
      <div className="flex items-center justify-between">
        <h2 className="text-[15px] font-semibold">实例负载</h2>
        <Button
          variant="ghost"
          size="sm"
          className="-mr-2 gap-1 text-xs text-primary"
          onClick={() => onNavigate('workers')}
        >
          全部实例 <ArrowUpRight className="size-3.5" />
        </Button>
      </div>
      {workers.length === 0 && <div className="m-auto p-6 text-xs text-muted-foreground">暂无实例</div>}
      <div className="divide-y divide-border/60">
        {workers.map(({ worker, load }) => (
          <button
            key={worker.id}
            type="button"
            onClick={() => onInspect(worker.id)}
            className="flex w-full items-center gap-3 py-3 text-left hover:text-primary"
          >
            <div className="min-w-0 flex-1">
              <div className="truncate text-[13px] font-medium" title={worker.id}>
                {worker.id}
              </div>
              <div className="mt-1 truncate text-xs text-muted-foreground">
                {formatWorkerKind(worker.kind)} · {worker.models.join('、')}
              </div>
            </div>
            <div className="text-center text-xs tabular-nums">
              {formatCount(worker.active)} / {formatCount(worker.capacity)}
              <div className="mt-1.5 h-1 w-12 rounded-full bg-muted">
                <div
                  className="h-full rounded-full bg-primary"
                  style={{ width: `${Math.min(1, load) * 100}%` }}
                />
              </div>
            </div>
            <WorkerStatusBadges loadOnly worker={worker} seat={seats.get(worker.seat)} />
          </button>
        ))}
      </div>
    </Card>
  )
}

export function OperationsSection({ status, metrics, onNavigate, onInspect }: PanelProps) {
  const { active, capacity, paused, healthy, draining } = resources(status)
  const grid = 'grid gap-4 @4xl/content:grid-cols-[minmax(0,1.5fr)_minmax(350px,1fr)]'
  return (
    <section aria-label="运行状况" className="space-y-4 sm:space-y-5">
      <div className="grid grid-cols-2 gap-3 @3xl/content:grid-cols-4 @3xl/content:gap-4">
        <MetricTile
          icon={Layers}
          label="实时并发"
          value={active}
          limit={capacity}
          primary
          detail={`席位利用率 ${share(active, capacity)}`}
        />
        <MetricTile
          icon={Clock}
          label="队列深度"
          color="amber"
          value={status.queued}
          limit={status.queue_limit}
          detail={`占用率 ${share(status.queued, status.queue_limit)}`}
        />
        <MetricTile
          icon={Server}
          label="健康实例"
          color="teal"
          value={healthy}
          limit={status.workers.length}
          detail={`异常 ${status.workers.length - healthy} · 排空 ${draining}`}
        />
        <MetricTile
          icon={Pause}
          label="订阅暂停席位"
          color="rose"
          value={paused}
          limit={status.seats.length}
          detail={`待接入实例 ${status.pending.length}`}
        />
      </div>
      <PerformanceStats summary={metrics?.summary} firstSamples={metrics?.first.samples} />
      <div className={grid}>
        <TrendChart metrics={metrics} operations />
        <LatencyTable metrics={metrics} />
      </div>
      <div className={grid}>
        <Results metrics={metrics} onNavigate={onNavigate} />
        <WorkerLoad status={status} onNavigate={onNavigate} onInspect={onInspect} />
      </div>
    </section>
  )
}
