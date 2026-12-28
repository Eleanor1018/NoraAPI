import { useCallback, useEffect, useMemo, useState } from 'react'
import { AlertCircle, RefreshCw, X } from 'lucide-react'
import { PerformanceStats } from '@/components/metrics/PerformanceStats'
import { RequestCards } from '@/components/requests/RequestCards'
import { RequestDetailSheet } from '@/components/requests/RequestDetailSheet'
import {
  RequestFilterBar,
  type FilterOption,
  type RequestFilterOptions,
} from '@/components/requests/RequestFilterBar'
import { RequestModelSummary } from '@/components/requests/RequestModelSummary'
import { RequestPagination } from '@/components/requests/RequestPagination'
import { RequestStats } from '@/components/requests/RequestStats'
import { RequestTable } from '@/components/requests/RequestTable'
import { TimeRangePicker } from '@/components/TimeRangePicker'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { GatewayConsoleState } from '@/hooks/useGatewayConsole'
import { useSyncedQuery } from '@/hooks/useSyncedQuery'
import type { GatewayStatus } from '@/lib/api'
import { formatCount } from '@/lib/format'
import {
  EMPTY_REQUEST_FILTERS,
  hasRequestFilters,
  type RequestFilters,
  type RequestPage,
  type RequestRecord,
  type RequestView,
} from '@/lib/requests'
import type { LogRange } from '@/lib/time-range'
import { cn } from '@/lib/utils'

interface RequestsSectionProps {
  initialRange: LogRange
  status: GatewayStatus
  syncedAt: Date | null
  queryRequests: GatewayConsoleState['queryRequests']
}

type Panel = 'records' | 'models'

const PANELS: Array<{ id: Panel; label: string }> = [
  { id: 'records', label: '请求记录' },
  { id: 'models', label: '按模型汇总' },
]

const compareNatural = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' }).compare

function toOptions(values: string[]): FilterOption[] {
  return Array.from(new Set(values.filter(Boolean)))
    .sort(compareNatural)
    .map((value) => ({ value, label: value }))
}

function buildFilterOptions(
  status: GatewayStatus,
  data: RequestPage | null,
  filters: RequestFilters,
): RequestFilterOptions {
  const items = data?.items ?? []
  const projects = new Map(status.projects.map(p => [p.id, p.name]))
  return {
    seats: toOptions([
      ...status.seats.map((seat) => seat.id),
      ...items.map((item) => item.seat),
      filters.seat,
    ]),
    models: toOptions([
      ...status.workers.flatMap((worker) => worker.models),
      ...(data?.by_model ?? []).map((item) => item.model),
      filters.model,
    ]),
    backends: toOptions([
      ...status.workers.map((worker) => worker.id),
      ...items.map((item) => item.backend),
      filters.backend,
    ]),
    keys: status.keys.map(key => ({
      value: key.id,
      label: [key.name || key.id, projects.get(key.project)].filter(Boolean).join(' · '),
    })),
  }
}

export function RequestsSection({ initialRange, status, syncedAt, queryRequests }: RequestsSectionProps) {
  const [view, setView] = useState<RequestView>({
    filters: { ...EMPTY_REQUEST_FILTERS, range: initialRange },
    page: 0,
    pageSize: 25,
  })
  const [resetCount, setResetCount] = useState(0)
  const [panel, setPanel] = useState<Panel>('records')
  const [inspected, setInspected] = useState<RequestRecord | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)

  const { data, isStale, isLoading, error, reload } = useSyncedQuery(view, syncedAt, queryRequests)
  const { filters, page, pageSize } = view

  const patchFilters = useCallback((patch: Partial<RequestFilters>) => {
    setView((current) => ({ ...current, page: 0, filters: { ...current.filters, ...patch } }))
  }, [])

  const keyNames = useMemo(
    () => new Map(status.keys.map((key) => [key.id, key.name])),
    [status.keys],
  )
  const filterOptions = useMemo(
    () => buildFilterOptions(status, data, filters),
    [status, data, filters],
  )

  const pageCount = Math.max(1, Math.ceil((data?.total ?? 0) / pageSize))
  const pageOutOfRange = data !== null && !isStale && page >= pageCount

  useEffect(() => {
    if (pageOutOfRange) setView((current) => ({ ...current, page: pageCount - 1 }))
  }, [pageOutOfRange, pageCount])

  const inspect = (record: RequestRecord) => {
    setInspected(record)
    setDetailOpen(true)
  }

  const projectId = status.keys.find(k => k.id === inspected?.key_id)?.project
  const filtered = hasRequestFilters(filters)
  const emptyLabel = filtered ? '无匹配结果' : '暂无请求记录'

  return (
    <section aria-label="使用日志" className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <TimeRangePicker logs value={filters.range} onChange={(range) => patchFilters({ range })} />
        {data ? (
          <span className="text-xs text-muted-foreground tabular-nums">
            {formatCount(data.total)} 条 · 容量 {formatCount(data.capacity)}
          </span>
        ) : null}
        {data && data.dropped > 0 ? (
          <Badge
            variant="outline"
            className="border-amber-500/30 bg-amber-500/10 text-amber-800 tabular-nums dark:text-amber-300"
          >
            丢弃 {formatCount(data.dropped)}
          </Badge>
        ) : null}
        {filtered && (
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto h-8 px-2 text-xs text-muted-foreground"
            onClick={() => {
              setResetCount((n) => n + 1)
              patchFilters(EMPTY_REQUEST_FILTERS)
            }}
          >
            <X className="size-3.5" aria-hidden />
            重置
          </Button>
        )}
      </div>

      <RequestFilterBar
        key={resetCount}
        filters={filters}
        options={filterOptions}
        onChange={patchFilters}
      />

      {error ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
        >
          <div className="flex min-w-0 items-center gap-2">
            <AlertCircle className="size-4 shrink-0" />
            <span className="break-words">{error}</span>
          </div>
          <Button variant="outline" size="sm" onClick={reload} disabled={isLoading}>
            <RefreshCw className={cn('size-3.5', isLoading && 'animate-spin')} />
            重试
          </Button>
        </div>
      ) : null}

      {data ? (
        <div
          aria-busy={isStale}
          className={cn('space-y-4 transition-opacity', isStale && 'opacity-50')}
        >
          <RequestStats summary={data.summary} />
          <PerformanceStats summary={isStale ? undefined : data.summary} />

          <div className="space-y-3">
            <div
              role="group"
              aria-label="日志视图"
              className="inline-flex rounded-md bg-muted p-0.5"
            >
              {PANELS.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  aria-pressed={panel === item.id}
                  onClick={() => setPanel(item.id)}
                  className={cn(
                    'h-7 rounded-[5px] px-3 text-xs font-medium transition-colors',
                    panel === item.id
                      ? 'bg-background text-foreground shadow-xs'
                      : 'text-muted-foreground hover:text-foreground',
                  )}
                >
                  {item.label}
                </button>
              ))}
            </div>

            {panel === 'records' ? (
              <>
                <RequestTable
                  records={data.items}
                  keyNames={keyNames}
                  emptyLabel={emptyLabel}
                  onInspect={inspect}
                />
                <RequestCards
                  records={data.items}
                  keyNames={keyNames}
                  emptyLabel={emptyLabel}
                  onInspect={inspect}
                />
                {data.total > 0 ? (
                  <RequestPagination
                    page={page}
                    pageCount={pageCount}
                    pageSize={pageSize}
                    onPageChange={(nextPage) =>
                      setView((current) => ({ ...current, page: nextPage }))
                    }
                    onPageSizeChange={(nextSize) =>
                      setView((current) => ({ ...current, page: 0, pageSize: nextSize }))
                    }
                  />
                ) : null}
              </>
            ) : (
              <RequestModelSummary
                models={data.by_model}
                emptyLabel={emptyLabel}
                onSelectModel={(model) => {
                  patchFilters({ model })
                  setPanel('records')
                }}
              />
            )}
          </div>
        </div>
      ) : isLoading ? (
        <div
          role="status"
          className="rounded-md border border-border bg-card py-10 text-center text-sm text-muted-foreground"
        >
          加载中…
        </div>
      ) : null}

      <RequestDetailSheet
        open={detailOpen}
        record={inspected}
        projectName={status.projects.find(p => p.id === projectId)?.name}
        keyNames={keyNames}
        onClose={() => setDetailOpen(false)}
      />
    </section>
  )
}
