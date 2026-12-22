import { useMemo, useState } from 'react'
import { ArrowUpDown, ChevronRight, Plus, Search, X } from 'lucide-react'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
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
  nowMs: number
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

function FilterSelect({
  value,
  onValueChange,
  label,
  options,
  icon,
  className,
}: {
  value: string
  onValueChange: (value: string) => void
  label: string
  options: Array<{ value: string; label: string }>
  icon?: boolean
  className?: string
}) {
  return (
    <Select value={value} onValueChange={onValueChange}>
      <SelectTrigger
        size="sm"
        aria-label={label}
        className={cn(
          'h-9 w-full min-w-0 rounded-full px-3 text-xs sm:w-[130px]',
          className,
        )}
      >
        {icon && <ArrowUpDown className="size-3.5 shrink-0 text-primary/70" />}
        <SelectValue />
      </SelectTrigger>
      <SelectContent align="end">
        {options.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function KindBadge({ kind }: { kind: WorkerKind }) {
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

export function WorkersSection({
  workers,
  seats,
  pendingCount,
  nowMs,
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
        `${w.id} ${w.provider} ${w.model} ${w.seat} ${w.kind} ${w.protocol} ${w.connection}`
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
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <h2 className="truncate text-base font-semibold tracking-[-0.015em] text-foreground sm:text-[1.0625rem]">
            工作实例
          </h2>
          <span className="inline-flex h-5 shrink-0 items-center rounded-full bg-muted px-2 text-xs font-medium text-muted-foreground tabular-nums">
            {formatCount(filteredWorkers.length)} / {formatCount(workers.length)}
          </span>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {hasFilters && (
            <Button
              variant="ghost"
              size="sm"
              onClick={resetFilters}
              className="h-8 px-2.5 text-xs text-muted-foreground hover:text-accent-foreground"
            >
              <X className="size-3.5" />
              重置
            </Button>
          )}
          <Button
            variant="default"
            size="sm"
            onClick={onOpenAddBackend}
            className="h-9 gap-1.5 px-3.5 text-xs font-medium sm:px-4"
          >
            <Plus className="size-3.5" />
            添加后端
            {pendingCount > 0 ? (
              <span
                aria-hidden="true"
                className="ml-0.5 inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-primary-foreground/20 px-1.5 text-[11px] leading-none font-semibold text-primary-foreground tabular-nums"
              >
                {formatCount(pendingCount)}
              </span>
            ) : null}
          </Button>
        </div>
      </div>

      <div className="flex flex-col gap-2.5 xl:flex-row xl:items-center xl:justify-between">
        <div className="relative w-full xl:max-w-[260px]">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            type="text"
            inputMode="search"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="搜索实例…"
            aria-label="搜索工作实例"
            className="h-9 rounded-full pr-8 pl-9 text-sm"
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

        <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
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
            value={statusFilter}
            onValueChange={(v) => setStatusFilter(v as StatusFilter)}
            label="状态筛选"
            options={[
              { value: '*', label: `全部 (${formatCount(counts.all)})` },
              { value: 'schedulable', label: `可调度 (${formatCount(counts.schedulable)})` },
              { value: 'busy', label: `执行中 (${formatCount(counts.busy)})` },
              { value: 'draining', label: `排空中 (${formatCount(counts.draining)})` },
              { value: 'unhealthy', label: `异常 (${formatCount(counts.unhealthy)})` },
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
          <FilterSelect
            value={sortBy}
            onValueChange={(v) => setSortBy(v as SortKey)}
            label="排序方式"
            icon
            className="col-span-2 sm:col-span-1"
            options={SORT_OPTIONS}
          />
        </div>
      </div>

      <div className="hidden overflow-hidden rounded-2xl border border-border/80 bg-card shadow-[0_1px_2px_rgba(67,33,120,0.03),0_8px_24px_-12px_rgba(67,33,120,0.08)] md:block">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead className="pl-5">
                <button
                  type="button"
                  onClick={() => setSortBy('id')}
                  className="inline-flex items-center gap-1 transition-colors hover:text-foreground"
                >
                  实例
                  <ArrowUpDown className="size-3 text-muted-foreground/80" />
                </button>
              </TableHead>
              <TableHead>类型</TableHead>
              <TableHead>提供方 / 模型</TableHead>
              <TableHead>席位</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">并发</TableHead>
              <TableHead className="text-right">
                <button
                  type="button"
                  onClick={() => setSortBy(sortBy === 'completed' ? 'failed' : 'completed')}
                  className="inline-flex items-center gap-1 transition-colors hover:text-foreground"
                >
                  完成 / 失败
                  <ArrowUpDown className="size-3 text-muted-foreground/80" />
                </button>
              </TableHead>
              <TableHead className="text-right">
                <button
                  type="button"
                  onClick={() => setSortBy('last_seen')}
                  className="inline-flex items-center gap-1 transition-colors hover:text-foreground"
                >
                  最近活动
                  <ArrowUpDown className="size-3 text-muted-foreground/80" />
                </button>
              </TableHead>
              <TableHead className="pr-5 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {filteredWorkers.length === 0 ? (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={9} className="h-24 text-center text-sm text-muted-foreground">
                  {emptyLabel}
                </TableCell>
              </TableRow>
            ) : (
              filteredWorkers.map((worker) => {
                const seatPaused = Boolean(seatMap.get(worker.seat)?.paused)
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
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-1.5">
                        <KindBadge kind={worker.kind} />
                        <span className="text-xs text-muted-foreground">
                          {formatWorkerConnection(worker.connection)}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="space-y-1">
                        <div className="flex items-center gap-1.5">
                          <Badge variant="secondary" className="bg-secondary/80 font-mono text-[11px]">
                            {worker.provider || '—'}
                          </Badge>
                          <span className="font-mono text-xs text-foreground">
                            {worker.model || '—'}
                          </span>
                        </div>
                        <div className="text-[11px] text-muted-foreground">
                          {formatWorkerProtocol(worker.protocol)}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">
                      {worker.seat || '—'}
                    </TableCell>
                    <TableCell>
                      <WorkerStatusBadges worker={worker} seatPaused={seatPaused} />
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
                    <TableCell className="text-right tabular-nums">
                      <RequestCounts completed={worker.completed} failed={worker.failed} />
                    </TableCell>
                    <TableCell
                      title={formatWorkerLastSeenExact(worker)}
                      className="text-right text-xs text-muted-foreground tabular-nums"
                    >
                      {formatWorkerLastSeenRelative(worker, nowMs)}
                    </TableCell>
                    <TableCell className="pr-5 text-right" onClick={(e) => e.stopPropagation()}>
                      <div className="inline-flex items-center justify-end gap-1.5">
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => onRequestDrainAction(worker, !worker.draining)}
                          className="h-8 px-3 text-xs"
                        >
                          {worker.draining ? '恢复' : '排空'}
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          onClick={() => onInspectWorker(worker.id)}
                          aria-label={`查看 ${worker.id}`}
                          className="size-8 text-muted-foreground hover:text-primary"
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

      <div className="space-y-3 md:hidden">
        {filteredWorkers.length === 0 ? (
          <div className="rounded-2xl border border-border/80 bg-card py-12 text-center text-sm text-muted-foreground shadow-[0_1px_2px_rgba(67,33,120,0.03),0_8px_24px_-12px_rgba(67,33,120,0.08)]">
            {emptyLabel}
          </div>
        ) : (
          filteredWorkers.map((worker) => {
            const seatPaused = Boolean(seatMap.get(worker.seat)?.paused)
            return (
              <div
                key={worker.id}
                className={cn(
                  'space-y-3 rounded-2xl border border-border/80 bg-card p-4 shadow-[0_1px_2px_rgba(67,33,120,0.03),0_6px_18px_-10px_rgba(67,33,120,0.07)]',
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
                      <WorkerStatusBadges worker={worker} seatPaused={seatPaused} />
                      <KindBadge kind={worker.kind} />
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
                    <p className="mt-0.5 truncate font-mono">{worker.model || '—'}</p>
                  </div>
                  <div className="min-w-0">
                    <span className="text-muted-foreground">连接 / 协议</span>
                    <p className="mt-0.5 truncate">
                      {formatWorkerConnection(worker.connection)} ·{' '}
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
                      {worker.rpm > 0 ? ` · ${formatWorkerRpm(worker.rpm)}` : ''}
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
                    onClick={() => onInspectWorker(worker.id)}
                    className="h-8 px-3 text-xs"
                  >
                    详情
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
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
