import { memo, useState } from 'react'
import { ChartNoAxesCombined } from 'lucide-react'
import { Bar, CartesianGrid, ComposedChart, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'
import { Card } from '@/components/ui/card'
import { formatCount } from '@/lib/format'
import type { Metrics } from '@/lib/metrics'
import { formatDuration } from '@/lib/request-format'
import { cn } from '@/lib/utils'

const clock = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const seconds = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const compact = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 })
const tick = { fill: 'var(--muted-foreground)', fontSize: 11 }
const durationTick = (ms: number) => (ms >= 1000 ? compact.format(ms / 1000) + 's' : ms + 'ms')

interface TrendProps {
  metrics: Metrics | null
  operations?: boolean
}

const series = {
  requests: [
    { key: 'completed', label: '已完成', color: 'var(--chart-1)' },
    { key: 'other', label: '其他结果', color: 'var(--chart-5)' },
  ],
  tokens: [{ key: 'tokens', label: '已上报 Token', color: 'var(--chart-1)' }],
  latency: [
    { key: 'p95_ms', label: '总耗时', color: 'var(--chart-1)' },
    { key: 'first_p95_ms', label: '首输出', color: 'var(--chart-2)' },
  ],
}

export const TrendChart = memo(function TrendChart({ metrics, operations }: TrendProps) {
  const [mode, setMode] = useState<'tokens' | 'requests'>('requests')
  const lines = series[operations ? 'latency' : mode]
  const points =
    metrics?.buckets.map((b) => ({
      ...b,
      other: b.requests - b.completed,
      tokens: b.known_usage > 0 ? b.total_tokens : null,
    })) ?? []
  let emptyLabel = ''
  if (!metrics) emptyLabel = '—'
  else if (!metrics.summary.requests) emptyLabel = '暂无请求'
  else if (operations && !metrics.duration.samples && !metrics.first.samples) {
    emptyLabel = metrics.summary.rejected === metrics.summary.requests ? '仅有拒绝请求，无延迟样本' : '无延迟样本'
  } else if (!operations && mode === 'tokens' && !metrics.summary.known_usage) {
    emptyLabel = '暂无 Token 上报'
  }

  const title = operations ? 'P95 延迟趋势' : '用量趋势'
  const step = metrics ? (Date.parse(metrics.until) - Date.parse(metrics.since)) / points.length : 0
  const interval = step === 30_000 ? '30 秒' : step === 120_000 ? '2 分钟' : '1 小时'
  const time = (value: string) => (step < 60_000 ? seconds : clock).format(Date.parse(value))
  return (
    <Card className="min-w-0 gap-4 rounded-3xl p-4 sm:p-5">
      <div className="flex min-h-8 items-center justify-between gap-2">
        <h2 className="text-[15px] font-semibold">{title}</h2>
        {!operations && (
          <div className="flex rounded-full bg-muted p-1" role="group" aria-label="趋势指标">
            {(['requests', 'tokens'] as const).map((item) => (
              <button
                key={item}
                type="button"
                aria-pressed={item === mode}
                className={cn(
                  'rounded-full px-3 py-1 text-xs font-medium transition-colors',
                  item === mode
                    ? 'bg-card text-primary shadow-control'
                    : 'text-muted-foreground hover:text-foreground',
                )}
                onClick={() => setMode(item)}
              >
                {item === 'tokens' ? 'Token' : '请求数'}
              </button>
            ))}
          </div>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        {lines.map((line) => (
          <span key={line.key} className="flex items-center gap-1.5">
            <span className="size-2 rounded-full" style={{ background: line.color }} />
            {line.label}
          </span>
        ))}
        {metrics && <span className="ml-auto">每 {interval}</span>}
      </div>
      <div className="relative min-h-48 min-w-0 flex-1" role="group" aria-label={title}>
        {emptyLabel ? (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 rounded-2xl bg-muted/40 text-xs text-muted-foreground">
            <ChartNoAxesCombined className="size-7 text-primary/50" strokeWidth={1.5} />
            {emptyLabel}
          </div>
        ) : (
          <div className="absolute inset-0 overflow-hidden">
            <ResponsiveContainer width="100%" height="100%">
              <ComposedChart data={points} margin={{ top: 8, right: 10, left: 0, bottom: 0 }}>
                <CartesianGrid vertical={false} stroke="var(--border)" strokeDasharray="3 4" />
                <XAxis
                  dataKey="start"
                  axisLine={false}
                  tickLine={false}
                  tick={tick}
                  tickMargin={10}
                  minTickGap={22}
                  tickFormatter={time}
                />
                <YAxis
                  width={operations ? 52 : 36}
                  tick={tick}
                  allowDecimals={false}
                  tickLine={false}
                  axisLine={false}
                  tickFormatter={operations ? durationTick : compact.format}
                />
                <Tooltip
                  isAnimationActive={false}
                  cursor={{ fill: 'var(--muted)', stroke: 'var(--border)' }}
                  contentStyle={{
                    background: 'var(--popover)',
                    border: '1px solid var(--border)',
                    borderRadius: 16,
                    fontSize: 12,
                    boxShadow: 'var(--shadow-panel)',
                  }}
                  labelFormatter={(label) => {
                    const start = Date.parse(String(label))
                    return seconds.format(start) + ' – ' + seconds.format(start + step)
                  }}
                  filterNull={false}
                  formatter={(value) =>
                    typeof value !== 'number' ? '—' : operations ? formatDuration(value) : formatCount(value)
                  }
                />
                {lines.map(({ key, label, color }) =>
                  operations ? (
                    <Line
                      key={key}
                      dataKey={key}
                      name={label}
                      stroke={color}
                      strokeWidth={2.5}
                      dot={{ r: 2.75, fill: color, strokeWidth: 0 }}
                      connectNulls={false}
                      isAnimationActive={false}
                    />
                  ) : (
                    <Bar
                      key={key}
                      dataKey={key}
                      name={label}
                      stackId={mode === 'requests' ? 'volume' : undefined}
                      fill={color}
                      radius={3}
                      maxBarSize={22}
                      isAnimationActive={false}
                    />
                  ),
                )}
              </ComposedChart>
            </ResponsiveContainer>
          </div>
        )}
      </div>
    </Card>
  )
})
