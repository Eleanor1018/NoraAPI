import { useState } from 'react'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { formatCount, formatRate } from '@/lib/format'
import { formatCacheHitRate, formatLatency, formatTps } from '@/lib/request-format'
import type { RequestSummary } from '@/lib/requests'
import { cn } from '@/lib/utils'

function samples(count?: number | null) {
  return count == null ? '' : `${formatCount(count)} 个样本，`
}

export function performanceStats(summary?: RequestSummary, firstSamples?: number) {
  return [
    {
      label: '缓存命中率',
      value: formatCacheHitRate(summary?.cache_hit_ratio),
      hint: `${samples(summary?.cache_samples)}缓存读取量占输入 Token 的比例`,
    },
    {
      label: '首字 P50',
      value: formatLatency(summary?.first_p50_ms),
      hint: `${samples(firstSamples)}半数在此时间内收到首字`,
    },
    {
      label: '首字 P95',
      value: formatLatency(summary?.first_p95_ms),
      hint: `${samples(firstSamples)}95% 在此时间内收到首字`,
    },
    {
      label: '输出 TPS',
      value: formatTps(summary?.output_tps),
      hint: `${samples(summary?.tps_samples)}估算首字之后每秒输出的 Token 数，仅含正常完成的流式请求`,
    },
  ]
}

function Stat({ label, value, hint }: { label: string; value: string; hint: string }) {
  const [open, setOpen] = useState(false)
  return (
    <Tooltip open={open} onOpenChange={setOpen}>
      <TooltipTrigger
        type="button"
        onClick={(event) => {
          // Touch screens have no hover. Allow a tap to toggle the same hint.
          event.preventDefault()
          setOpen(!open)
        }}
        className="flex min-w-0 flex-col items-center justify-center gap-0.5 rounded-xl px-1 py-1.5 text-xs text-muted-foreground hover:bg-primary/5 focus-visible:ring-2 @4xl/content:flex-row @4xl/content:gap-3"
      >
        <span className="underline decoration-primary/45 decoration-dotted underline-offset-4">{label}</span>
        <span className="max-w-full text-base font-semibold break-words text-primary tabular-nums">{value}</span>
      </TooltipTrigger>
      <TooltipContent sideOffset={6} collisionPadding={12} className="max-w-64 leading-5">
        {hint}
      </TooltipContent>
    </Tooltip>
  )
}

export function PerformanceStats({ summary, firstSamples, affinity }: {
  summary?: RequestSummary
  firstSamples?: number
  /** Replaces first-token latency on pages that already show its full distribution. */
  affinity?: { hits?: number; dispatched?: number }
}) {
  const stats = performanceStats(summary, firstSamples).filter((stat) => !affinity || !stat.label.startsWith('首字'))
  if (affinity) {
    const { hits, dispatched } = affinity
    stats.push({
      label: '会话亲和',
      value: formatRate(hits != null && dispatched ? (hits / dispatched) * 100 : null),
      hint: hits == null || dispatched == null
        ? '请求延续原实例的比例'
        : `${formatCount(dispatched)} 次调度，${formatCount(hits)} 次延续原实例`,
    })
  }
  return (
    <div
      role="group"
      aria-label="请求性能"
      className={cn(
        'grid rounded-2xl bg-secondary/55 p-1.5',
        affinity ? 'grid-cols-3' : 'grid-cols-2 @xl/content:grid-cols-4',
      )}
    >
      {stats.map((stat) => (
        <Stat key={stat.label} {...stat} />
      ))}
    </div>
  )
}
