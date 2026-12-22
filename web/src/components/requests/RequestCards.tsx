import type { ReactNode } from 'react'
import { CopyRequestIdButton } from '@/components/requests/CopyRequestIdButton'
import { RequestOutcomeBadge } from '@/components/requests/RequestOutcomeBadge'
import { Button } from '@/components/ui/button'
import { formatExactTimestamp } from '@/lib/format'
import { formatDuration, formatRequestKey, formatTokens } from '@/lib/request-format'
import type { RequestRecord } from '@/lib/requests'

interface RequestCardsProps {
  records: RequestRecord[]
  keyNames: ReadonlyMap<string, string>
  emptyLabel: string
  onInspect: (record: RequestRecord) => void
}

function CardField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <span className="text-muted-foreground">{label}</span>
      <p className="truncate tabular-nums">{children}</p>
    </div>
  )
}

export function RequestCards({ records, keyNames, emptyLabel, onInspect }: RequestCardsProps) {
  if (records.length === 0) {
    return (
      <div className="rounded-2xl border border-border/80 bg-card py-10 text-center text-sm text-muted-foreground shadow-[0_1px_2px_rgba(67,33,120,0.03),0_8px_24px_-12px_rgba(67,33,120,0.08)] md:hidden">
        {emptyLabel}
      </div>
    )
  }

  return (
    <div className="space-y-2.5 md:hidden">
      {records.map((record) => (
        <div
          key={record.id}
          onClick={() => onInspect(record)}
          className="cursor-pointer space-y-2 rounded-2xl border border-border/80 bg-card p-3.5 shadow-[0_1px_2px_rgba(67,33,120,0.03),0_6px_18px_-10px_rgba(67,33,120,0.07)]"
        >
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0 space-y-0.5">
              <div className="truncate font-mono text-sm font-medium">{record.model || '—'}</div>
              <div className="text-xs text-muted-foreground tabular-nums">
                {formatExactTimestamp(record.started_at || null)}
              </div>
            </div>
            <RequestOutcomeBadge outcome={record.outcome} />
          </div>

          <div className="grid grid-cols-2 gap-x-3 gap-y-1.5 border-t border-border pt-2 text-xs">
            <CardField label="席位">{record.seat || '—'}</CardField>
            <CardField label="密钥">{formatRequestKey(record.key_id, keyNames)}</CardField>
            <CardField label="输入 / 输出">
              {formatTokens(record.usage.input_tokens)} /{' '}
              {formatTokens(record.usage.output_tokens)}
            </CardField>
            <CardField label="总量 / 缓存">
              {formatTokens(record.usage.total_tokens)} /{' '}
              {formatTokens(record.usage.cached_tokens)}
            </CardField>
            <CardField label="耗时 / 首字">
              {formatDuration(record.duration_ms)} / {formatDuration(record.first_ms)}
            </CardField>
            <CardField label="后端">{record.backend || '—'}</CardField>
          </div>

          <div className="flex items-center gap-1 border-t border-border pt-2">
            <span className="min-w-0 truncate font-mono text-xs text-muted-foreground">
              {record.id}
            </span>
            <CopyRequestIdButton requestId={record.id} className="size-8" />
            <Button
              variant="ghost"
              size="sm"
              onClick={(event) => {
                event.stopPropagation()
                onInspect(record)
              }}
              className="ml-auto text-xs"
            >
              详情
            </Button>
          </div>
        </div>
      ))}
    </div>
  )
}
