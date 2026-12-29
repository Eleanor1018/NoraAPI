import {
  Activity,
  BarChart3,
  CheckCircle2,
  ChevronRight,
  Gauge,
  KeyRound,
  Layers,
  Server,
  Sparkles,
} from 'lucide-react'
import { MetricTile, resources, share } from '@/components/metrics/MetricTile'
import { PerformanceStats } from '@/components/metrics/PerformanceStats'
import { TrendChart } from '@/components/metrics/TrendChart'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { activeKeyCount } from '@/lib/key-policy'
import { formatCount } from '@/lib/format'
import type { PanelProps } from '@/lib/metrics'
import { getSummaryTokens } from '@/lib/request-format'
import { cn } from '@/lib/utils'

const MODEL_BAR_TONES = ['bg-primary', 'bg-chart-2', 'bg-chart-4', 'bg-chart-3', 'bg-chart-5']

export function OverviewSection({ status, metrics, onNavigate }: PanelProps) {
  const { active, capacity, paused, healthy } = resources(status)
  const summary = metrics?.summary
  const total = summary?.requests ?? 0
  const models = total ? (metrics?.by_model.slice(0, 5) ?? []) : []
  const shortcuts = [
    {
      route: 'workers',
      icon: Server,
      label: '工作实例',
      value: `${healthy} / ${status.workers.length} 健康`,
      extra: status.pending.length ? `${status.pending.length} 待接入` : '',
    },
    {
      route: 'seats',
      icon: Layers,
      label: '席位',
      value: formatCount(status.seats.length),
      extra: paused ? `${paused} 个有订阅暂停` : '',
    },
    {
      route: 'keys',
      icon: KeyRound,
      label: '密钥',
      value: `${formatCount(activeKeyCount(status))} 有效`,
      extra: '',
    },
  ] as const
  return (
    <section aria-label="网关概览" className="space-y-4 sm:space-y-5">
      <div className="grid grid-cols-2 gap-3 @3xl/content:grid-cols-4 @3xl/content:gap-4">
        <MetricTile
          icon={Activity}
          label="请求总数"
          value={summary?.requests ?? null}
          primary
          detail={summary ? `已完成 ${formatCount(summary.completed)}` : '—'}
        />
        <MetricTile
          icon={CheckCircle2}
          label="完成率"
          color="teal"
          value={summary ? share(summary.completed, summary.requests) : null}
          detail={
            summary ? (
              <>
                <span>失败 {formatCount(summary.failed)}</span>
                <span>拒绝 {formatCount(summary.rejected)}</span>
              </>
            ) : '—'
          }
        />
        <MetricTile
          icon={Sparkles}
          label="Token 用量"
          color="rose"
          value={summary ? getSummaryTokens(summary).total : null}
          detail={
            summary && total > 0
              ? `已上报 ${formatCount(summary.known_usage)} / ${formatCount(summary.requests)}`
              : summary
                ? '暂无上报'
                : '—'
          }
        />
        <MetricTile
          icon={Gauge}
          label="当前并发"
          color="amber"
          value={active}
          limit={capacity}
          detail={`排队 ${formatCount(status.queued)}`}
        />
      </div>
      <PerformanceStats summary={summary} firstSamples={metrics?.first.samples} />
      <div className="grid items-stretch gap-4 @4xl/content:grid-cols-[minmax(0,1.7fr)_minmax(278px,1fr)]">
        <TrendChart metrics={metrics} />
        <Card className="min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
          <div className="flex items-center justify-between">
            <h2 className="text-[15px] font-semibold">模型分布</h2>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => onNavigate('requests')}
              className="-mr-2 gap-1 text-xs text-primary"
            >
              查看日志 <ChevronRight className="size-3.5" />
            </Button>
          </div>
          {!models.length ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 py-8 text-xs text-muted-foreground">
              <BarChart3 className="size-7 text-primary/50" strokeWidth={1.5} />
              {metrics ? '暂无模型调用' : '—'}
            </div>
          ) : (
            <ol className="space-y-4">
              {models.map(({ model, requests }, index) => (
                <li key={model}>
                  <div className="mb-2 flex items-baseline gap-3 text-[13px]">
                    <span className="min-w-0 flex-1 truncate font-medium" title={model}>
                      {model || '未匹配模型'}
                    </span>
                    <span className="tabular-nums">{formatCount(requests)}</span>
                    <span className="w-12 text-right text-xs text-muted-foreground tabular-nums">
                      {share(requests, total)}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-muted">
                    <div
                      className={cn('h-full rounded-full', MODEL_BAR_TONES[index])}
                      style={{ width: `${(100 * requests) / total}%` }}
                    />
                  </div>
                </li>
              ))}
            </ol>
          )}
        </Card>
      </div>
      <Card className="grid gap-0 divide-y divide-border/70 overflow-hidden rounded-3xl py-0 @2xl/content:grid-cols-3 @2xl/content:divide-x @2xl/content:divide-y-0">
        {shortcuts.map(({ route, icon: Icon, label, value, extra }) => (
          <button
            type="button"
            key={route}
            onClick={() => onNavigate(route)}
            aria-label={`管理${label}`}
            className="group flex min-w-0 items-center gap-3 p-4 text-left transition-colors hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-inset sm:p-5"
          >
            <span className="grid size-10 shrink-0 place-items-center rounded-2xl bg-secondary/75 text-primary">
              <Icon className="size-[18px]" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="mb-1 text-xs text-muted-foreground">{label}</div>
              <div className="flex flex-wrap items-center gap-x-2 text-sm font-semibold tabular-nums">
                {value}
                {extra && <span className="text-xs font-normal text-muted-foreground">{extra}</span>}
              </div>
            </div>
            <ChevronRight className="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5" />
          </button>
        ))}
      </Card>
    </section>
  )
}
