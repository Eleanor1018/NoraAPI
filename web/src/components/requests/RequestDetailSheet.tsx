import { CopyRequestIdButton } from '@/components/requests/CopyRequestIdButton'
import { RequestOutcomeBadge } from '@/components/requests/RequestOutcomeBadge'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { formatCount, formatExactTimestamp, formatWorkerProtocol } from '@/lib/format'
import {
  formatAffinityMiss,
  formatDuration,
  formatReason,
  formatRequestKey,
  formatRequestKind,
  formatSelection,
  formatTokens,
  formatTransport,
} from '@/lib/request-format'
import type { RequestRecord } from '@/lib/requests'

interface RequestDetailSheetProps {
  open: boolean
  record: RequestRecord | null
  keyNames: ReadonlyMap<string, string>
  projectName?: string
  onClose: () => void
}

type DetailGroup = { title: string; rows: Array<[label: string, value: string]> }

function buildDetailGroups(
  record: RequestRecord,
  keyNames: ReadonlyMap<string, string>,
  projectName?: string,
): DetailGroup[] {
  const keyRows: DetailGroup['rows'] = [['密钥', formatRequestKey(record.key_id, keyNames)]]
  if (projectName) keyRows.unshift(['项目', projectName])
  if (record.key_id && keyNames.get(record.key_id)) keyRows.push(['密钥 ID', record.key_id])

  const dispatch: DetailGroup['rows'] = [
    ['后端', record.backend || '—'],
    ['后端类型', formatRequestKind(record.kind)],
    ['提供方', record.provider || '—'],
    ['候选后端', formatCount(record.candidates)],
  ]
  if (record.selection) dispatch.push(['选中原因', formatSelection(record.selection)])
  if (record.affinity != null) dispatch.push(['会话亲和', record.affinity ? '是' : '否'])
  if (!record.affinity && record.affinity_miss) {
    dispatch.push(['亲和未命中原因', formatAffinityMiss(record.affinity_miss)])
  }

  return [
    {
      title: '请求',
      rows: [
        ['开始时间', formatExactTimestamp(record.started_at || null)],
        ['模型', record.model || '—'],
        ['协议', formatWorkerProtocol(record.protocol)],
        ['响应方式', record.stream ? '流式' : '非流式'],
        ['席位', record.seat || '—'],
        ...keyRows,
      ],
    },
    {
      title: '调度',
      rows: dispatch,
    },
    {
      title: '结果',
      rows: [
        ['HTTP 状态', record.status > 0 ? String(record.status) : '—'],
        ['传输结果', formatTransport(record.transport)],
        ['原因', formatReason(record.reason)],
      ],
    },
    {
      title: '耗时',
      rows: [
        ['排队', formatDuration(record.queue_ms)],
        ['首字', formatDuration(record.first_ms)],
        ['总耗时', formatDuration(record.duration_ms)],
      ],
    },
    ...(record.diagnostics.length ? [{ title: 'Runner 诊断', rows: record.diagnostics }] : []),
    {
      title: 'Token 用量',
      rows: [
        ['输入', formatTokens(record.usage.input_tokens)],
        ['输出', formatTokens(record.usage.output_tokens)],
        ['缓存读取', formatTokens(record.usage.cached_tokens)],
        ['总量', formatTokens(record.usage.total_tokens)],
      ],
    },
  ]
}

export function RequestDetailSheet({ open, record, keyNames, projectName, onClose }: RequestDetailSheetProps) {
  return (
    <Sheet
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onClose()
      }}
    >
      <SheetContent className="w-[94vw] gap-5 overflow-y-auto p-6 sm:max-w-md">
        <SheetHeader className="p-0">
          <SheetTitle>请求详情</SheetTitle>
          <SheetDescription className="sr-only">{record?.id}</SheetDescription>
        </SheetHeader>

        {record ? (
          <>
            <div className="space-y-2">
              <div className="flex items-start gap-1">
                <span className="min-w-0 pt-1 font-mono text-sm break-all">{record.id}</span>
                <CopyRequestIdButton requestId={record.id} />
              </div>
              <RequestOutcomeBadge outcome={record.outcome} />
            </div>

            {buildDetailGroups(record, keyNames, projectName).map((group) => (
              <section key={group.title} className="space-y-1">
                <h3 className="text-xs font-medium text-muted-foreground">{group.title}</h3>
                <dl className="divide-y text-sm">
                  {group.rows.map(([label, value]) => (
                    <div key={label} className="flex justify-between gap-4 py-2">
                      <dt className="shrink-0 text-muted-foreground">{label}</dt>
                      <dd className="text-right break-all tabular-nums">{value}</dd>
                    </div>
                  ))}
                </dl>
              </section>
            ))}
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}
