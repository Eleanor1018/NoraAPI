import { useState } from 'react'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { formatCount } from '@/lib/format'
import { formatCacheHitRate, formatLatency, formatTps } from '@/lib/request-format'
import type { RequestSummary } from '@/lib/requests'

function samples(count?: number | null) {
  return count == null ? '' : `${formatCount(count)} 个样本 · `
}

export function performanceStats(summary?: RequestSummary, firstSamples?: number) {
  const first = `${samples(firstSamples)}从网关收到请求到首个文本或工具事件，仅统计有首字时间的请求。`
  return [
    {
      label: '缓存命中率',
      value: formatCacheHitRate(summary?.cache_hit_ratio),
      hint: `${samples(summary?.cache_samples)}缓存读取量占输入 Token 总量的比例。仅统计同时上报有效输入量和缓存量的请求。`,
    },
    {
      label: '首字 P50',
      value: formatLatency(summary?.first_p50_ms),
      hint: `${first}至少 50% 的样本在此时间内收到首字。`,
    },
    {
      label: '首字 P95',
      value: formatLatency(summary?.first_p95_ms),
      hint: `${first}至少 95% 的样本在此时间内收到首字。`,
    },
    {
      label: '输出 TPS',
      value: formatTps(summary?.output_tps),
      hint: `${samples(summary?.tps_samples)}估算每秒输出的 Token 数。每个正常完成的流扣除首个 Token，按首字至结束的总用时计算，含传输和收尾时间。`,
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

export function PerformanceStats({ summary, firstSamples }: { summary?: RequestSummary; firstSamples?: number }) {
  return (
    <div
      role="group"
      aria-label="请求性能"
      className="grid grid-cols-2 rounded-2xl bg-secondary/55 p-1.5 @xl/content:grid-cols-4"
    >
      {performanceStats(summary, firstSamples).map((stat) => (
        <Stat key={stat.label} {...stat} />
      ))}
    </div>
  )
}
