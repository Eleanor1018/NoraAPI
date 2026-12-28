import { performanceStats } from '@/components/metrics/PerformanceStats'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatCount } from '@/lib/format'
import {
  formatDuration,
  formatTokens,
  getAverageDuration,
  getSummaryTokens,
} from '@/lib/request-format'
import type { ModelSummary } from '@/lib/requests'

interface RequestModelSummaryProps {
  models: ModelSummary[]
  emptyLabel: string
  onSelectModel: (model: string) => void
}

function ModelName({
  model,
  onSelect,
}: {
  model: string
  onSelect: (model: string) => void
}) {
  if (!model) return <span className="text-muted-foreground">未知模型</span>
  return (
    <button
      type="button"
      title={model}
      onClick={() => onSelect(model)}
      className="block max-w-full truncate font-mono font-medium underline-offset-4 hover:underline md:max-w-[240px]"
    >
      {model}
    </button>
  )
}

export function RequestModelSummary({
  models,
  emptyLabel,
  onSelectModel,
}: RequestModelSummaryProps) {
  if (models.length === 0) {
    return (
      <div className="rounded-2xl border border-border/80 bg-card py-10 text-center text-sm text-muted-foreground shadow-panel">
        {emptyLabel}
      </div>
    )
  }

  return (
    <>
      <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel @5xl/content:block">
        <Table className="text-xs [&_td]:px-2 [&_th]:px-2">
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead className="h-9 pl-3">模型</TableHead>
              <TableHead className="h-9 text-right">请求数 / 已知用量</TableHead>
              <TableHead className="h-9 text-right">已完成 / 失败</TableHead>
              {performanceStats().map(({ label }) => (
                <TableHead key={label} className="h-9 text-right text-primary">{label}</TableHead>
              ))}
              <TableHead className="h-9 text-right">输入 / 输出</TableHead>
              <TableHead className="h-9 text-right">总量 / 缓存</TableHead>
              <TableHead className="h-9 pr-3 text-right">平均耗时 / 首字</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody className="tabular-nums">
            {models.map((item) => {
              const tokens = getSummaryTokens(item)
              return (
                <TableRow key={item.model}>
                  <TableCell className="pl-3">
                    <ModelName model={item.model} onSelect={onSelectModel} />
                  </TableCell>
                  <TableCell className="text-right">
                    {formatCount(item.requests)} / {formatCount(item.known_usage)}
                  </TableCell>
                  <TableCell className="text-right">
                    {formatCount(item.completed)} /{' '}
                    <span className={item.failed > 0 ? 'text-destructive' : undefined}>
                      {formatCount(item.failed)}
                    </span>
                  </TableCell>
                  {performanceStats(item).map(({ label, value, hint }) => (
                    <TableCell key={label} title={hint} className="text-right font-medium text-primary">
                      {value}
                    </TableCell>
                  ))}
                  <TableCell className="text-right">
                    {formatTokens(tokens.input)} / {formatTokens(tokens.output)}
                  </TableCell>
                  <TableCell className="text-right font-medium">
                    {formatTokens(tokens.total)} / {formatTokens(tokens.cached)}
                  </TableCell>
                  <TableCell className="pr-3 text-right">
                    {formatDuration(getAverageDuration(item))} /{' '}
                    {formatDuration(item.avg_first_ms)}
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>

      <div className="space-y-2.5 @5xl/content:hidden">
        {models.map((item) => {
          const tokens = getSummaryTokens(item)
          const fields = [
            ['已知用量', formatCount(item.known_usage)],
            ['已完成 / 失败', `${formatCount(item.completed)} / ${formatCount(item.failed)}`],
            ['总量 / 缓存', `${formatTokens(tokens.total)} / ${formatTokens(tokens.cached)}`],
            ['输入 / 输出', `${formatTokens(tokens.input)} / ${formatTokens(tokens.output)}`],
            [
              '平均耗时 / 首字',
              `${formatDuration(getAverageDuration(item))} / ${formatDuration(item.avg_first_ms)}`,
            ],
          ]
          return (
            <article
              key={item.model}
              aria-label={item.model || '未知模型'}
              className="space-y-2 rounded-2xl border border-border/80 bg-card p-3.5 text-xs shadow-tile"
            >
              <div className="flex items-center justify-between gap-3 text-sm">
                <div className="min-w-0">
                  <ModelName model={item.model} onSelect={onSelectModel} />
                </div>
                <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                  {formatCount(item.requests)} 次请求
                </span>
              </div>
              <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 border-t border-border pt-2">
                {performanceStats(item).map(({ label, value, hint }) => (
                  <div key={label} title={hint} className="min-w-0">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="font-medium break-words text-primary tabular-nums">{value}</dd>
                  </div>
                ))}
                {fields.map(([label, value]) => (
                  <div key={label} className="min-w-0 last:col-span-2">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="break-words tabular-nums">{value}</dd>
                  </div>
                ))}
              </dl>
            </article>
          )
        })}
      </div>
    </>
  )
}
