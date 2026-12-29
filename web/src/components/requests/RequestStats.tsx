import type { ReactNode } from 'react'
import { Activity, CircleAlert, Coins, Timer, type LucideIcon } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatCount, formatRate } from '@/lib/format'
import {
  formatDuration,
  formatTokens,
  getAverageDuration,
  getSummaryTokens,
} from '@/lib/request-format'
import type { RequestSummary } from '@/lib/requests'

function StatCard({
  title,
  icon: Icon,
  value,
  children,
}: {
  title: string
  icon: LucideIcon
  value: string
  children: ReactNode
}) {
  return (
    <Card className="gap-2 py-4 max-sm:[&>div]:px-3">
      <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-1">
        <CardTitle className="text-sm font-medium">{title}</CardTitle>
        <Icon className="size-4 text-muted-foreground" />
      </CardHeader>
      <CardContent>
        <div className="text-xl font-bold break-words tabular-nums sm:text-2xl">{value}</div>
        <div className="mt-1 flex flex-wrap gap-x-2 gap-y-0.5 text-xs text-muted-foreground tabular-nums">
          {children}
        </div>
      </CardContent>
    </Card>
  )
}

export function RequestStats({ summary }: { summary: RequestSummary }) {
  const tokens = getSummaryTokens(summary)
  const unsuccessful =
    summary.failed + summary.incomplete + summary.cancelled + summary.rejected
  const completionRate =
    summary.requests > 0 ? (summary.completed / summary.requests) * 100 : null

  return (
    <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
      <StatCard title="请求数" icon={Activity} value={formatCount(summary.requests)}>
        <span>完成率 {formatRate(completionRate)}</span>
      </StatCard>
      <StatCard title="未成功" icon={CircleAlert} value={formatCount(unsuccessful)}>
        <span className={summary.failed > 0 ? 'text-destructive' : undefined}>
          失败 {formatCount(summary.failed)}
        </span>
        <span>未完成 {formatCount(summary.incomplete)}</span>
        <span>取消 {formatCount(summary.cancelled)}</span>
        <span>拒绝 {formatCount(summary.rejected)}</span>
      </StatCard>
      <StatCard title="Token 总量" icon={Coins} value={formatTokens(tokens.total)}>
        <span>输入 {formatTokens(tokens.input)}</span>
        <span>输出 {formatTokens(tokens.output)}</span>
        <span>缓存 {formatTokens(tokens.cached)}</span>
        {summary.known_usage < summary.requests && (
          <span>
            已上报 {formatCount(summary.known_usage)} / {formatCount(summary.requests)}
          </span>
        )}
      </StatCard>
      <StatCard
        title="平均耗时"
        icon={Timer}
        value={formatDuration(getAverageDuration(summary))}
      >
        <span>平均首字 {formatDuration(summary.avg_first_ms)}</span>
      </StatCard>
    </div>
  )
}
