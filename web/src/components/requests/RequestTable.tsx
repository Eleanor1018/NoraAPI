import { CopyRequestIdButton } from '@/components/requests/CopyRequestIdButton'
import { RequestOutcomeBadge } from '@/components/requests/RequestOutcomeBadge'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatExactTimestamp, formatShortTimestamp, formatWorkerProtocol } from '@/lib/format'
import { formatDuration, formatRequestKey, formatTokens } from '@/lib/request-format'
import type { RequestRecord } from '@/lib/requests'

// The split stays available in the detail sheet when the table is too narrow for it.
const WIDE_ONLY = 'hidden @4xl/content:table-cell'

interface RequestTableProps {
  records: RequestRecord[]
  keyNames: ReadonlyMap<string, string>
  emptyLabel: string
  onInspect: (record: RequestRecord) => void
}

export function RequestTable({ records, keyNames, emptyLabel, onInspect }: RequestTableProps) {
  return (
    <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel @3xl/content:block">
      <Table className="text-xs">
        <TableHeader>
          <TableRow className="bg-muted/65 hover:bg-muted/65">
            <TableHead className="h-9 pl-3">时间 / 请求 ID</TableHead>
            <TableHead className="h-9">模型 / 协议</TableHead>
            <TableHead className="h-9">席位 / 密钥</TableHead>
            <TableHead className="h-9">后端 / 提供方</TableHead>
            <TableHead className="h-9">结果</TableHead>
            <TableHead className={`h-9 text-right ${WIDE_ONLY}`}>输入 / 输出</TableHead>
            <TableHead className="h-9 text-right">总量 / 缓存</TableHead>
            <TableHead className="h-9 pr-3 text-right">耗时 / 首字</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {records.length === 0 ? (
            <TableRow>
              <TableCell colSpan={8} className="h-20 text-center text-sm text-muted-foreground">
                {emptyLabel}
              </TableCell>
            </TableRow>
          ) : (
            records.map((record) => (
              <TableRow
                key={record.id}
                onClick={() => onInspect(record)}
                className="cursor-pointer"
              >
                <TableCell className="py-1.5 pl-3">
                  <div className="tabular-nums" title={formatExactTimestamp(record.started_at || null)}>
                    {formatShortTimestamp(record.started_at || null)}
                  </div>
                  <div className="flex items-center">
                    <button
                      type="button"
                      title={record.id}
                      aria-label={`查看请求 ${record.id}`}
                      onClick={(event) => {
                        event.stopPropagation()
                        onInspect(record)
                      }}
                      className="max-w-[132px] truncate font-mono text-[11px] text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                    >
                      {record.id}
                    </button>
                    <CopyRequestIdButton requestId={record.id} className="size-6" />
                  </div>
                </TableCell>
                <TableCell className="py-1.5">
                  <div title={record.model} className="max-w-[180px] truncate font-mono">
                    {record.model || '—'}
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    {formatWorkerProtocol(record.protocol)}
                  </div>
                </TableCell>
                <TableCell className="py-1.5">
                  <div className="max-w-[120px] truncate font-mono">{record.seat || '—'}</div>
                  <div className="max-w-[120px] truncate text-[11px] text-muted-foreground">
                    {formatRequestKey(record.key_id, keyNames)}
                  </div>
                </TableCell>
                <TableCell className="py-1.5">
                  <div className="max-w-[140px] truncate font-mono">{record.backend || '—'}</div>
                  <div className="max-w-[140px] truncate text-[11px] text-muted-foreground">
                    {record.provider || '—'}
                  </div>
                </TableCell>
                <TableCell className="py-1.5">
                  <RequestOutcomeBadge outcome={record.outcome} />
                </TableCell>
                <TableCell className={`py-1.5 text-right tabular-nums ${WIDE_ONLY}`}>
                  <div>{formatTokens(record.usage.input_tokens)}</div>
                  <div className="text-muted-foreground">
                    {formatTokens(record.usage.output_tokens)}
                  </div>
                </TableCell>
                <TableCell className="py-1.5 text-right tabular-nums">
                  <div className="font-medium">{formatTokens(record.usage.total_tokens)}</div>
                  <div className="text-muted-foreground">
                    {formatTokens(record.usage.cached_tokens)}
                  </div>
                </TableCell>
                <TableCell className="py-1.5 pr-3 text-right tabular-nums">
                  <div>{formatDuration(record.duration_ms)}</div>
                  <div className="text-muted-foreground">{formatDuration(record.first_ms)}</div>
                </TableCell>
              </TableRow>
            ))
          )}
        </TableBody>
      </Table>
    </div>
  )
}
