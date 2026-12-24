import { memo } from 'react'
import { AlertCircle, Check, Clock3 } from 'lucide-react'
import { OperationsSection } from '@/components/OperationsSection'
import { OverviewSection } from '@/components/OverviewSection'
import { Button } from '@/components/ui/button'
import type { GatewayConsoleState } from '@/hooks/useGatewayConsole'
import { useSyncedQuery } from '@/hooks/useSyncedQuery'
import { formatCount } from '@/lib/format'
import type { MetricsWindow, PanelProps } from '@/lib/metrics'
import { cn } from '@/lib/utils'

const ranges = [
  ['15m', '15 分钟'],
  ['1h', '1 小时'],
  ['24h', '24 小时'],
] as const

interface DashboardProps extends Pick<PanelProps, 'status' | 'onNavigate' | 'onInspect'> {
  page: 'overview' | 'operations'
  range: MetricsWindow
  setRange: (value: MetricsWindow) => void
  syncedAt: Date | null
  queryMetrics: GatewayConsoleState['queryMetrics']
}

const time = new Intl.DateTimeFormat('zh-CN', { hourCycle: 'h23', hour: '2-digit', minute: '2-digit' })
const day = new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric' })

function timeRange(since: string, until: string) {
  const start = new Date(since)
  const end = new Date(until)
  const crossesDay = day.format(start) !== day.format(end)
  const stamp = (date: Date) => (crossesDay ? day.format(date) + ' ' : '') + time.format(date)
  return stamp(start) + ' – ' + stamp(end)
}

export default memo(function Dashboard({
  page,
  syncedAt,
  queryMetrics,
  range,
  setRange,
  ...props
}: DashboardProps) {
  const { data, isLoading, isStale, error, reload } = useSyncedQuery(range, syncedAt, queryMetrics)
  const metrics = isStale ? null : data
  const minute = metrics?.last_minute
  const Panel = page === 'operations' ? OperationsSection : OverviewSection

  return (
    <div className="space-y-4 sm:space-y-5" aria-busy={isLoading}>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
        <div
          role="group"
          aria-label="统计时段"
          className="inline-flex rounded-full border bg-card p-1 shadow-control"
        >
          {ranges.map(([value, label]) => (
            <button
              key={value}
              type="button"
              aria-pressed={range === value}
              onClick={() => setRange(value)}
              className={cn(
                'flex h-8 min-w-20 items-center justify-center gap-1.5 rounded-full px-2.5 text-xs font-medium transition-colors sm:min-w-24 sm:text-[13px]',
                range === value
                  ? 'bg-secondary text-secondary-foreground'
                  : 'text-muted-foreground hover:bg-muted',
              )}
            >
              {range === value && <Check className="size-3.5" aria-hidden />}
              {label}
            </button>
          ))}
        </div>
        {page === 'operations' && minute ? (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs tabular-nums">
            <span className="text-muted-foreground" title="按请求结束时间统计">
              近 60 秒结束
            </span>
            <span>
              <strong>{formatCount(minute.requests)}</strong> RPM
            </span>
            <span className="border-l pl-3" title={`已上报 ${minute.known_usage} / ${minute.requests}`}>
              <strong>{minute.known_usage ? formatCount(minute.total_tokens) : '—'}</strong> TPM
            </span>
          </div>
        ) : (
          metrics && (
            <span className="hidden items-center gap-1.5 text-xs text-muted-foreground tabular-nums @xl/content:flex">
              <Clock3 className="size-3.5" />
              {timeRange(metrics.since, metrics.until)}
            </span>
          )
        )}
      </div>
      {error && (
        <div
          role="alert"
          className="flex items-center gap-2 rounded-2xl bg-destructive/5 px-4 py-2 text-sm text-destructive"
        >
          <AlertCircle className="size-4 shrink-0" />
          {metrics ? '统计未更新' : '统计加载失败'}
          <Button className="ml-auto" variant="outline" size="sm" disabled={isLoading} onClick={reload}>
            重试
          </Button>
        </div>
      )}
      {metrics && (metrics.limited || metrics.dropped > 0) && (
        <div
          role="status"
          className="flex flex-wrap gap-x-5 gap-y-1 rounded-2xl bg-amber-500/10 px-4 py-2 text-xs text-amber-900 dark:text-amber-200"
        >
          {metrics.limited && (
            <span>仅保留最近 {formatCount(metrics.capacity)} 条记录，时段数据可能不全</span>
          )}
          {metrics.dropped > 0 && <span>本次启动以来有 {formatCount(metrics.dropped)} 条记录未保存</span>}
        </div>
      )}
      <Panel {...props} metrics={metrics} window={range} />
    </div>
  )
})
