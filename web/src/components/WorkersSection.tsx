import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { ArrowDown, ArrowUp, ArrowUpDown, ChevronRight, Plus, Search, X } from 'lucide-react'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { FilterSelect } from './FilterSelect'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import type { SeatStatus, WorkerKind, WorkerStatus } from '@/lib/api'
import {
  formatCount,
  formatWorkerConnection,
  formatWorkerKind,
  formatWorkerLastSeenExact,
  formatWorkerLastSeenRelative,
  formatWorkerProtocol,
  formatWorkerRpm,
  isWorkerSchedulable,
} from '@/lib/format'
import { cn } from '@/lib/utils'

type KindFilter = '*' | WorkerKind
type StatusFilter = '*' | 'schedulable' | 'busy' | 'draining' | 'unhealthy'
type SortKey = 'priority' | 'id' | 'completed' | 'failed' | 'last_seen'

interface WorkersSectionProps {
  workers: WorkerStatus[]
  seats: SeatStatus[]
  pendingCount: number
  selectedSeat: string
  onSeatChange: (seat: string) => void
  onInspectWorker: (workerId: string) => void
  onRequestDrainAction: (worker: WorkerStatus, targetDraining: boolean) => void
  onOpenAddBackend: () => void
}

const SORT_OPTIONS = [
  { value: 'priority', label: '状态优先' },
  { value: 'id', label: '实例 ID' },
  { value: 'completed', label: '已完成' },
  { value: 'failed', label: '失败数' },
  { value: 'last_seen', label: '最近活动' },
]

// Counters stay available in the detail sheet when the table is too narrow for them.
const WIDE_ONLY = 'hidden @5xl/content:table-cell'

const compareNatural = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' }).compare
const priorityRank = (w: WorkerStatus) =>
  !w.healthy ? 0 : w.draining ? 1 : w.busy ? 2 : w.active > 0 ? 3 : 4
const parseSeen = (iso: string | null) => {
  const t = iso ? Date.parse(iso) : Number.NEGATIVE_INFINITY
  return Number.isNaN(t) ? Number.NEGATIVE_INFINITY : t
}
const uniqueSorted = (values: string[], extra?: string) => {
  const set = new Set(values.filter(Boolean))
  if (extra && extra !== '*') set.add(extra)
  return Array.from(set).sort(compareNatural)
}

function KindBadge({ worker }: { worker: WorkerStatus }) {
  const { kind } = worker
  return (
    <Badge
      variant="outline"
      className={cn(
        kind === 'api'
          ? 'border-sky-500/25 bg-sky-500/10 text-sky-700 dark:text-sky-300'
          : 'border-border/80 bg-muted/60 text-foreground/85',
      )}
    >
      {formatWorkerKind(kind)}
    </Badge>
  )
}

function billingLabel(worker: WorkerStatus) {
  if (worker.kind === 'api') return ''
  return worker.auth_mode === 'subscription' ? '订阅' : '按量'
}

function RequestCounts({ completed, failed }: { completed: number; failed: number }) {
  return (
    <>
      <span className="font-medium">{formatCount(completed)}</span>
      <span className="mx-1 text-muted-foreground">/</span>
      <span className={cn(failed > 0 ? 'font-medium text-destructive' : 'text-muted-foreground')}>
        {formatCount(failed)}
      </span>
    </>
  )
}

function SortHead({ active, ascending, className, onSort, children }: {
  active: boolean
  ascending?: boolean
  className?: string
  onSort: () => void
  children: ReactNode
}) {
  const Icon = !active ? ArrowUpDown : ascending ? ArrowUp : ArrowDown
  return (
    <TableHead className={className} aria-sort={!active ? 'none' : ascending ? 'ascending' : 'descending'}>
      <button
        type="button"
        onClick={onSort}
        className={cn(
          'inline-flex items-center gap-1 rounded-sm transition-colors hover:text-foreground',
          active && 'text-foreground',
        )}
      >
        <span>{children}</span>
        <Icon aria-hidden="true" className={cn('size-3', active ? 'text-primary' : 'text-muted-foreground/80')} />
      </button>
    </TableHead>
  )
}

export function WorkersSection({
  workers,
  seats,
  pendingCount,
  selectedSeat,
  onSeatChange,
  onInspectWorker,
  onRequestDrainAction,
  onOpenAddBackend,
}: WorkersSectionProps) {
  const [searchQuery, setSearchQuery] = useState('')
  const [kindFilter, setKindFilter] = useState<KindFilter>('*')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('*')
  const [providerFilter, setProviderFilter] = useState('*')
  const [sortBy, setSortBy] = useState<SortKey>('priority')

  // Only the instance list renders live relative heartbeat times.
  const [nowMs, setNowMs] = useState(Date.now)
  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') setNowMs(Date.now())
    }, 1000)
    return () => window.clearInterval(timer)
  }, [])

  const providerOptions = useMemo(
    () =>
      uniqueSorted(
        workers.map((w) => w.provider),
        providerFilter,
      ),
    [workers, providerFilter],
  )
  const seatOptions = useMemo(
    () => uniqueSorted([...seats.map((s) => s.id), ...workers.map((w) => w.seat)], selectedSeat),
    [seats, workers, selectedSeat],
  )
  const seatMap = useMemo(() => new Map(seats.map((s) => [s.id, s])), [seats])

  const kindCounts = useMemo(
    () => ({
      runner: workers.filter((w) => w.kind === 'runner').length,
      api: workers.filter((w) => w.kind === 'api').length,
    }),
    [workers],
  )

  const counts = useMemo(
    () => ({
      all: workers.length,
      schedulable: workers.filter((w) => isWorkerSchedulable(w, seatMap.get(w.seat))).length,
      busy: workers.filter((w) => w.active > 0 || w.busy).length,
      draining: workers.filter((w) => w.draining).length,
      unhealthy: workers.filter((w) => !w.healthy).length,
    }),
    [workers, seatMap],
  )

  const filteredWorkers = useMemo(() => {
    const q = searchQuery.trim().toLowerCase()
    const matched = workers.filter((w) => {
      if (kindFilter !== '*' && w.kind !== kindFilter) return false
      if (selectedSeat !== '*' && w.seat !== selectedSeat) return false
      if (providerFilter !== '*' && w.provider !== providerFilter) return false
      if (statusFilter === 'schedulable' && !isWorkerSchedulable(w, seatMap.get(w.seat)))
        return false
      if (statusFilter === 'busy' && !(w.active > 0 || w.busy)) return false
      if (statusFilter === 'draining' && !w.draining) return false
      if (statusFilter === 'unhealthy' && w.healthy) return false
      return (
        !q ||
        `${w.id} ${w.provider} ${w.models.join(' ')} ${w.seat} ${w.kind} ${w.protocol} ${w.connection}`
          .toLowerCase()
          .includes(q)
      )
    })
    return matched.sort((a, b) => {
      if (sortBy === 'id') return compareNatural(a.id, b.id)
      if (sortBy === 'completed') return b.completed - a.completed || compareNatural(a.id, b.id)
      if (sortBy === 'failed') return b.failed - a.failed || compareNatural(a.id, b.id)
      if (sortBy === 'last_seen')
        return parseSeen(b.last_seen) - parseSeen(a.last_seen) || compareNatural(a.id, b.id)
      return priorityRank(a) - priorityRank(b) || compareNatural(a.id, b.id)
    })
  }, [workers, searchQuery, kindFilter, statusFilter, providerFilter, selectedSeat, sortBy, seatMap])

  const hasFilters =
    Boolean(searchQuery.trim()) ||
    kindFilter !== '*' ||
    statusFilter !== '*' ||
    providerFilter !== '*' ||
    selectedSeat !== '*'
  const resetFilters = () => {
    setSearchQuery('')
    setKindFilter('*')
    setStatusFilter('*')
    setProviderFilter('*')
    onSeatChange('*')
  }
  const emptyLabel = workers.length === 0 ? '暂无工作实例' : '无匹配结果'

  return (
    <section aria-label="工作实例列表" className="space-y-3.5">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-0 flex-1 @3xl/content:max-w-[260px]">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            type="text"
            inputMode="search"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="搜索实例、席位或模型"
            aria-label="搜索工作实例"
            className="rounded-full pr-8 pl-9"
          />
          {searchQuery && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              onClick={() => setSearchQuery('')}
              aria-label="清空搜索"
              className="absolute top-1/2 right-1 size-7 -translate-y-1/2 text-muted-foreground"
            >
              <X className="size-3.5" />
            </Button>
          )}
        </div>
        <Button size="sm" onClick={onOpenAddBackend} className="ml-auto h-9 px-4 text-xs">
          <Plus className="size-4" />
          添加后端
          {pendingCount > 0 ? (
            <span
              aria-hidden="true"
              className="inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-primary-foreground/20 px-1.5 text-[11px] leading-none font-semibold tabular-nums"
            >
              {formatCount(pendingCount)}
            </span>
          ) : null}
        </Button>
      </div>

      <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
        <FilterSelect
          value={statusFilter}
          onValueChange={(v) => setStatusFilter(v as StatusFilter)}
          label="状态筛选"
          options={[
            { value: '*', label: '全部状态' },
            { value: 'schedulable', label: `可调度 (${formatCount(counts.schedulable)})` },
            { value: 'busy', label: `执行中 (${formatCount(counts.busy)})` },
            { value: 'draining', label: `排空 (${formatCount(counts.draining)})` },
            { value: 'unhealthy', label: `异常 (${formatCount(counts.unhealthy)})` },
          ]}
        />
        <FilterSelect
          value={kindFilter}
          onValueChange={(v) => setKindFilter(v as KindFilter)}
          label="类型筛选"
          options={[
            { value: '*', label: '全部类型' },
            { value: 'runner', label: `Runner (${formatCount(kindCounts.runner)})` },
            { value: 'api', label: `API (${formatCount(kindCounts.api)})` },
          ]}
        />
        <FilterSelect
          value={providerFilter}
          onValueChange={setProviderFilter}
          label="提供方筛选"
          options={[
            { value: '*', label: '全部提供方' },
            ...providerOptions.map((p) => ({ value: p, label: p })),
          ]}
        />
        <FilterSelect
          value={selectedSeat}
          onValueChange={onSeatChange}
          label="席位筛选"
          options={[
            { value: '*', label: '全部席位' },
            ...seatOptions.map((s) => ({ value: s, label: s })),
          ]}
        />
        {hasFilters && (
          <>
            <Button
              variant="ghost"
              size="sm"
              onClick={resetFilters}
              className="px-2.5 text-xs text-muted-foreground"
            >
              <X className="size-3.5" />
              重置
            </Button>
            <span className="self-center text-xs text-muted-foreground tabular-nums">
              {formatCount(filteredWorkers.length)} / {formatCount(workers.length)}
            </span>
          </>
        )}
        <FilterSelect
          value={sortBy}
          onValueChange={(v) => setSortBy(v as SortKey)}
          label="排序方式"
          icon
          className="col-span-2 sm:ml-auto"
          options={SORT_OPTIONS}
        />
      </div>

      <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel @3xl/content:block">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <SortHead className="pl-5" active={sortBy === 'id'} ascending onSort={() => setSortBy('id')}>
                实例 / 席位
              </SortHead>
              <TableHead>类型</TableHead>
              <TableHead>模型 / 提供方</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">并发</TableHead>
              <SortHead
                className={cn(WIDE_ONLY, 'text-right')}
                active={sortBy === 'completed' || sortBy === 'failed'}
                onSort={() => setSortBy(sortBy === 'completed' ? 'failed' : 'completed')}
              >
                <span className={cn(sortBy === 'failed' && 'font-normal')}>完成</span> /{' '}
                <span className={cn(sortBy === 'completed' && 'font-normal')}>失败</span>
                {sortBy === 'completed' && <span className="sr-only">，按完成数排序</span>}
                {sortBy === 'failed' && <span className="sr-only">，按失败数排序</span>}
              </SortHead>
              <SortHead
                className={cn(WIDE_ONLY, 'text-right')}
                active={sortBy === 'last_seen'}
                onSort={() => setSortBy('last_seen')}
              >
                最近活动
              </SortHead>
              <TableHead className="pr-5 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {filteredWorkers.length === 0 ? (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={8} className="h-24 text-center text-sm text-muted-foreground">
                  {emptyLabel}
                </TableCell>
              </TableRow>
            ) : (
              filteredWorkers.map((worker) => {
                return (
                  <TableRow
                    key={worker.id}
                    onClick={() => onInspectWorker(worker.id)}
                    className={cn(
                      'cursor-pointer',
                      !worker.healthy && 'bg-destructive/[0.04] hover:bg-destructive/[0.08]',
                    )}
                  >
                    <TableCell className="pl-5">
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation()
                          onInspectWorker(worker.id)
                        }}
                        className="font-mono text-[13px] font-semibold text-foreground underline-offset-4 transition-colors hover:text-primary hover:underline"
                      >
                        {worker.id}
                      </button>
                      <div className="mt-1 font-mono text-xs text-muted-foreground">
                        {worker.seat || '—'}
                      </div>
                    </TableCell>
                    <TableCell>
                      <KindBadge worker={worker} />
                      <div className="mt-1 flex gap-2 text-xs text-muted-foreground">
                        {billingLabel(worker) && <span>{billingLabel(worker)}</span>}
                        <span>{formatWorkerConnection(worker.connection)}</span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <div
                        className="max-w-[160px] truncate font-mono text-xs @5xl/content:max-w-[260px]"
                        title={worker.models.join('、')}
                      >
                        {worker.models.join('、') || '—'}
                      </div>
                      <div className="mt-1 flex gap-2 text-xs text-muted-foreground">
                        <span>{worker.provider || '—'}</span>
                        <span>{formatWorkerProtocol(worker.protocol)}</span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <WorkerStatusBadges worker={worker} seat={seatMap.get(worker.seat)} />
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <div
                        className={cn(
                          'font-medium',
                          worker.busy && 'text-indigo-600 dark:text-indigo-400',
                        )}
                      >
                        {formatCount(worker.active)}
                        <span className="font-normal text-muted-foreground">
                          {' '}
                          / {formatCount(worker.capacity)}
                        </span>
                      </div>
                      {worker.rpm > 0 ? (
                        <div className="text-[11px] text-muted-foreground">
                          {formatWorkerRpm(worker.rpm)}
                        </div>
                      ) : null}
                    </TableCell>
                    <TableCell className={cn(WIDE_ONLY, 'text-right tabular-nums')}>
                      <RequestCounts completed={worker.completed} failed={worker.failed} />
                    </TableCell>
                    <TableCell
                      title={formatWorkerLastSeenExact(worker)}
                      className={cn(WIDE_ONLY, 'text-right text-xs text-muted-foreground tabular-nums')}
                    >
                      {formatWorkerLastSeenRelative(worker, nowMs)}
                    </TableCell>
                    <TableCell className="pr-5 text-right" onClick={(e) => e.stopPropagation()}>
                      <div className="inline-flex items-center justify-end gap-1.5">
                        <Button
                          variant="outline"
                          size="sm"
                          aria-label={`${worker.draining ? '恢复' : '排空'} ${worker.id}`}
                    onClick={() => onRequestDrainAction(worker, !worker.draining)}
                          className="h-8 px-3 text-xs"
                        >
                          {worker.draining ? '恢复' : '排空'}
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          onClick={() => onInspectWorker(worker.id)}
                          aria-label={`查看 ${worker.id} 详情`}
                          className="hidden size-8 text-muted-foreground hover:text-primary @5xl/content:inline-flex"
                        >
                          <ChevronRight className="size-4" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>

      <div className="space-y-3 @3xl/content:hidden">
        {filteredWorkers.length === 0 ? (
          <div className="rounded-2xl border border-border/80 bg-card py-12 text-center text-sm text-muted-foreground shadow-panel">
            {emptyLabel}
          </div>
        ) : (
          filteredWorkers.map((worker) => {
            return (
              <div
                key={worker.id}
                className={cn(
                  'space-y-3 rounded-2xl border border-border/80 bg-card p-4 shadow-tile',
                  !worker.healthy && 'border-destructive/35 bg-destructive/[0.04]',
                )}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0 space-y-1.5">
                    <button
                      type="button"
                      onClick={() => onInspectWorker(worker.id)}
                      className="block max-w-full truncate font-mono text-sm font-semibold text-foreground"
                    >
                      {worker.id}
                    </button>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <WorkerStatusBadges worker={worker} seat={seatMap.get(worker.seat)} />
                      <KindBadge worker={worker} />
                      {billingLabel(worker) && (
                        <span className="text-xs text-muted-foreground">{billingLabel(worker)}</span>
                      )}
                    </div>
                  </div>
                  <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                    {formatWorkerLastSeenRelative(worker, nowMs)}
                  </span>
                </div>
                <div className="grid grid-cols-2 gap-x-3 gap-y-2 border-t border-border/65 pt-3 text-xs">
                  <div className="min-w-0">
                    <span className="text-muted-foreground">提供方</span>
                    <p className="mt-0.5 truncate font-mono">{worker.provider || '—'}</p>
                  </div>
                  <div className="min-w-0">
                    <span className="text-muted-foreground">模型</span>
                    <p className="mt-0.5 truncate font-mono">{worker.models.join('、') || '—'}</p>
                  </div>
                  <div className="min-w-0">
                    <span className="text-muted-foreground">连接 / 协议</span>
                    <p className="mt-0.5 truncate">
                      {formatWorkerConnection(worker.connection)} /{' '}
                      {formatWorkerProtocol(worker.protocol)}
                    </p>
                  </div>
                  <div className="min-w-0 tabular-nums">
                    <span className="text-muted-foreground">并发</span>
                    <p className="mt-0.5 truncate">
                      <span className="font-medium">{formatCount(worker.active)}</span>
                      <span className="text-muted-foreground">
                        {' '}
                        / {formatCount(worker.capacity)}
                      </span>
                      {worker.rpm > 0 && (
                        <span className="ml-2 text-muted-foreground">{formatWorkerRpm(worker.rpm)}</span>
                      )}
                    </p>
                  </div>
                  <div className="min-w-0">
                    <span className="text-muted-foreground">席位</span>
                    <p className="mt-0.5 truncate font-mono">{worker.seat || '—'}</p>
                  </div>
                  <div className="tabular-nums">
                    <span className="text-muted-foreground">完成 / 失败</span>
                    <p className="mt-0.5">
                      <RequestCounts completed={worker.completed} failed={worker.failed} />
                    </p>
                  </div>
                </div>
                <div className="flex items-center justify-end gap-2 border-t border-border/65 pt-2.5">
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={`查看 ${worker.id} 详情`}
                    onClick={() => onInspectWorker(worker.id)}
                    className="h-8 px-3 text-xs"
                  >
                    详情
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    aria-label={`${worker.draining ? '恢复' : '排空'} ${worker.id}`}
                    onClick={() => onRequestDrainAction(worker, !worker.draining)}
                    className="h-8 px-3 text-xs"
                  >
                    {worker.draining ? '恢复' : '排空'}
                  </Button>
                </div>
              </div>
            )
          })
        )}
      </div>
    </section>
  )
}
