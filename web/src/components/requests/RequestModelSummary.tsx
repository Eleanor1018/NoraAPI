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
      <div className="rounded-2xl border border-border/80 bg-card py-10 text-center text-sm text-muted-foreground shadow-[0_1px_2px_rgba(67,33,120,0.03),0_8px_24px_-12px_rgba(67,33,120,0.08)]">
        {emptyLabel}
      </div>
    )
  }

  return (
    <>
      <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-[0_1px_2px_rgba(67,33,120,0.03),0_8px_24px_-12px_rgba(67,33,120,0.08)] md:block">
        <Table className="text-xs">
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead className="h-9 pl-3">模型</TableHead>
              <TableHead className="h-9 text-right">请求数</TableHead>
              <TableHead className="h-9 text-right">已完成</TableHead>
              <TableHead className="h-9 text-right">失败</TableHead>
              <TableHead className="h-9 text-right">已知用量</TableHead>
              <TableHead className="h-9 text-right">输入</TableHead>
              <TableHead className="h-9 text-right">输出</TableHead>
              <TableHead className="h-9 text-right">缓存</TableHead>
              <TableHead className="h-9 text-right">总量</TableHead>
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
                  <TableCell className="text-right">{formatCount(item.requests)}</TableCell>
                  <TableCell className="text-right">{formatCount(item.completed)}</TableCell>
                  <TableCell className="text-right">
                    <span className={item.failed > 0 ? 'text-destructive' : undefined}>
                      {formatCount(item.failed)}
                    </span>
                  </TableCell>
                  <TableCell className="text-right">{formatCount(item.known_usage)}</TableCell>
                  <TableCell className="text-right">{formatTokens(tokens.input)}</TableCell>
                  <TableCell className="text-right">{formatTokens(tokens.output)}</TableCell>
                  <TableCell className="text-right">{formatTokens(tokens.cached)}</TableCell>
                  <TableCell className="text-right font-medium">
                    {formatTokens(tokens.total)}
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

      <div className="space-y-2.5 md:hidden">
        {models.map((item) => {
          const tokens = getSummaryTokens(item)
          const fields = [
            ['已完成 / 失败', `${formatCount(item.completed)} / ${formatCount(item.failed)}`],
            ['总量 / 缓存', `${formatTokens(tokens.total)} / ${formatTokens(tokens.cached)}`],
            ['输入 / 输出', `${formatTokens(tokens.input)} / ${formatTokens(tokens.output)}`],
            [
              '平均耗时 / 首字',
              `${formatDuration(getAverageDuration(item))} / ${formatDuration(item.avg_first_ms)}`,
            ],
          ]
          return (
            <div
              key={item.model}
              className="space-y-2 rounded-2xl border border-border/80 bg-card p-3.5 text-xs shadow-[0_1px_2px_rgba(67,33,120,0.03),0_6px_18px_-10px_rgba(67,33,120,0.07)]"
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
                {fields.map(([label, value]) => (
                  <div key={label} className="min-w-0">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="break-words tabular-nums">{value}</dd>
                  </div>
                ))}
              </dl>
            </div>
          )
        })}
      </div>
    </>
  )
}
