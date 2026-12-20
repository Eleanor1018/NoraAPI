import { useMemo, useState } from 'react'
import { ArrowUpDown, ChevronRight, Search, X } from 'lucide-react'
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
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { formatCount, formatExactTimestamp, formatRelativeTime } from '@/lib/format'
import { cn } from '@/lib/utils'

type StatusFilter = '*' | 'schedulable' | 'busy' | 'draining' | 'unhealthy'
type SortKey = 'priority' | 'id' | 'completed' | 'failed' | 'last_seen'

interface WorkersSectionProps {
  workers: WorkerStatus[]
  seats: SeatStatus[]
  nowMs: number
  selectedSeat: string
  onSeatChange: (seat: string) => void
  onInspectWorker: (workerId: string) => void
  onRequestDrainAction: (worker: WorkerStatus, targetDraining: boolean) => void
}

const SORT_OPTIONS = [
  { value: 'priority', label: '状态优先' },
  { value: 'id', label: '实例 ID' },
  { value: 'completed', label: '已完成' },
  { value: 'failed', label: '失败数' },
  { value: 'last_seen', label: '最近心跳' },
]

const compareNatural = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' }).compare
const priorityRank = (w: WorkerStatus) => (!w.healthy ? 0 : w.draining ? 1 : w.busy ? 2 : 3)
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
}: {
  value: string
  onValueChange: (value: string) => void
  label: string
  options: Array<{ value: string; label: string }>
  icon?: boolean
}) {
  return (
    <Select value={value} onValueChange={onValueChange}>
      <SelectTrigger size="sm" aria-label={label} className="w-full min-w-0 sm:w-[132px]">
        {icon && <ArrowUpDown className="size-3.5 text-muted-foreground" />}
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
  nowMs,
  selectedSeat,
  onSeatChange,
  onInspectWorker,
  onRequestDrainAction,
}: WorkersSectionProps) {
  const [searchQuery, setSearchQuery] = useState('')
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
  const availableSeats = useMemo(
    () => new Set(seats.filter((s) => !s.paused && s.active < s.capacity).map((s) => s.id)),
    [seats],
  )

  const counts = useMemo(
    () => ({
      all: workers.length,
      schedulable: workers.filter(
        (w) => w.healthy && !w.draining && !w.busy && availableSeats.has(w.seat),
      ).length,
      busy: workers.filter((w) => w.busy).length,
      draining: workers.filter((w) => w.draining).length,
      unhealthy: workers.filter((w) => !w.healthy).length,
    }),
    [workers, availableSeats],
  )

  const filteredWorkers = useMemo(() => {
    const q = searchQuery.trim().toLowerCase()
    const matched = workers.filter((w) => {
      if (selectedSeat !== '*' && w.seat !== selectedSeat) return false
      if (providerFilter !== '*' && w.provider !== providerFilter) return false
      if (
        statusFilter === 'schedulable' &&
        !(w.healthy && !w.draining && !w.busy && availableSeats.has(w.seat))
      )
        return false
      if (statusFilter === 'busy' && !w.busy) return false
      if (statusFilter === 'draining' && !w.draining) return false
      if (statusFilter === 'unhealthy' && w.healthy) return false
      return !q || `${w.id} ${w.provider} ${w.model} ${w.seat}`.toLowerCase().includes(q)
    })
    return matched.sort((a, b) => {
      if (sortBy === 'id') return compareNatural(a.id, b.id)
      if (sortBy === 'completed') return b.completed - a.completed || compareNatural(a.id, b.id)
      if (sortBy === 'failed') return b.failed - a.failed || compareNatural(a.id, b.id)
      if (sortBy === 'last_seen')
        return parseSeen(b.last_seen) - parseSeen(a.last_seen) || compareNatural(a.id, b.id)
      return priorityRank(a) - priorityRank(b) || compareNatural(a.id, b.id)
    })
  }, [workers, searchQuery, statusFilter, providerFilter, selectedSeat, sortBy, availableSeats])

  const hasFilters =
    Boolean(searchQuery.trim()) ||
    statusFilter !== '*' ||
    providerFilter !== '*' ||
    selectedSeat !== '*'
  const resetFilters = () => {
    setSearchQuery('')
    setStatusFilter('*')
    setProviderFilter('*')
    onSeatChange('*')
  }
  const emptyLabel = workers.length === 0 ? '暂无工作实例' : '无匹配结果'

  return (
    <section aria-label="工作实例列表" className="space-y-3">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="text-base font-semibold tracking-tight">工作实例</h2>
          <span className="text-xs text-muted-foreground tabular-nums">
            {formatCount(filteredWorkers.length)} / {formatCount(workers.length)}
          </span>
        </div>
        {hasFilters && (
          <Button
            variant="ghost"
            size="sm"
            onClick={resetFilters}
            className="h-7 px-2 text-xs text-muted-foreground"
          >
            <X className="size-3.5" />
            重置
          </Button>
        )}
      </div>

      <div className="flex flex-col gap-2 lg:flex-row lg:items-center lg:justify-between">
        <div className="relative w-full lg:max-w-xs">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            type="text"
            inputMode="search"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="搜索实例…"
            aria-label="搜索工作实例"
            className="h-8 pr-7 pl-8 text-sm"
          />
          {searchQuery && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              onClick={() => setSearchQuery('')}
              aria-label="清空搜索"
              className="absolute top-1/2 right-0.5 size-7 -translate-y-1/2 text-muted-foreground"
            >
              <X className="size-3.5" />
            </Button>
          )}
        </div>

        <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
          <FilterSelect
            value={statusFilter}
            onValueChange={(v) => setStatusFilter(v as StatusFilter)}
            label="状态筛选"
            options={[
              { value: '*', label: `全部 (${formatCount(counts.all)})` },
              { value: 'schedulable', label: `候选实例 (${formatCount(counts.schedulable)})` },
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
            options={SORT_OPTIONS}
          />
        </div>
      </div>

      <div className="hidden overflow-hidden rounded-md border border-border bg-card md:block">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/50 hover:bg-muted/50">
              <TableHead className="pl-3">
                <button
                  type="button"
                  onClick={() => setSortBy('id')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  实例
                  <ArrowUpDown className="size-3 text-muted-foreground" />
                </button>
              </TableHead>
              <TableHead>提供方 / 模型</TableHead>
              <TableHead>席位</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">
                <button
                  type="button"
                  onClick={() => setSortBy(sortBy === 'completed' ? 'failed' : 'completed')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  完成 / 失败
                  <ArrowUpDown className="size-3 text-muted-foreground" />
                </button>
              </TableHead>
              <TableHead className="text-right">
                <button
                  type="button"
                  onClick={() => setSortBy('last_seen')}
                  className="inline-flex items-center gap-1 hover:text-foreground"
                >
                  最近心跳
                  <ArrowUpDown className="size-3 text-muted-foreground" />
                </button>
              </TableHead>
              <TableHead className="pr-3 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {filteredWorkers.length === 0 ? (
              <TableRow>
                <TableCell colSpan={7} className="h-20 text-center text-sm text-muted-foreground">
                  {emptyLabel}
                </TableCell>
              </TableRow>
            ) : (
              filteredWorkers.map((worker) => (
                <TableRow
                  key={worker.id}
                  onClick={() => onInspectWorker(worker.id)}
                  className={cn(
                    'cursor-pointer',
                    !worker.healthy && 'bg-destructive/5 hover:bg-destructive/10',
                  )}
                >
                  <TableCell className="pl-3">
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation()
                        onInspectWorker(worker.id)
                      }}
                      className="font-mono text-sm font-medium text-foreground underline-offset-4 hover:underline"
                    >
                      {worker.id}
                    </button>
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-1.5">
                      <Badge variant="secondary" className="font-mono">
                        {worker.provider || '—'}
                      </Badge>
                      <span className="font-mono text-xs text-muted-foreground">
                        {worker.model || '—'}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">
                    {worker.seat || '—'}
                  </TableCell>
                  <TableCell>
                    <WorkerStatusBadges worker={worker} />
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    <RequestCounts completed={worker.completed} failed={worker.failed} />
                  </TableCell>
                  <TableCell
                    title={formatExactTimestamp(worker.last_seen)}
                    className="text-right text-xs text-muted-foreground tabular-nums"
                  >
                    {formatRelativeTime(worker.last_seen, nowMs)}
                  </TableCell>
                  <TableCell className="pr-3 text-right" onClick={(e) => e.stopPropagation()}>
                    <div className="inline-flex items-center justify-end gap-1">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => onRequestDrainAction(worker, !worker.draining)}
                        className="h-7 px-2.5 text-xs"
                      >
                        {worker.draining ? '恢复' : '排空'}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        onClick={() => onInspectWorker(worker.id)}
                        aria-label={`查看 ${worker.id}`}
                        className="size-7 text-muted-foreground"
                      >
                        <ChevronRight className="size-4" />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </div>

      <div className="space-y-2 md:hidden">
        {filteredWorkers.length === 0 ? (
          <div className="rounded-md border border-border bg-card py-10 text-center text-sm text-muted-foreground">
            {emptyLabel}
          </div>
        ) : (
          filteredWorkers.map((worker) => (
            <div
              key={worker.id}
              className={cn(
                'space-y-2 rounded-md border border-border bg-card p-3',
                !worker.healthy && 'border-destructive/40 bg-destructive/5',
              )}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 space-y-1">
                  <button
                    type="button"
                    onClick={() => onInspectWorker(worker.id)}
                    className="block max-w-full truncate font-mono text-sm font-medium text-foreground"
                  >
                    {worker.id}
                  </button>
                  <WorkerStatusBadges worker={worker} />
                </div>
                <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
                  {formatRelativeTime(worker.last_seen, nowMs)}
                </span>
              </div>
              <div className="grid grid-cols-2 gap-x-3 gap-y-1.5 border-t border-border pt-2 text-xs">
                <div className="min-w-0">
                  <span className="text-muted-foreground">提供方</span>
                  <p className="truncate font-mono">{worker.provider || '—'}</p>
                </div>
                <div className="min-w-0">
                  <span className="text-muted-foreground">模型</span>
                  <p className="truncate font-mono">{worker.model || '—'}</p>
                </div>
                <div className="min-w-0">
                  <span className="text-muted-foreground">席位</span>
                  <p className="truncate font-mono">{worker.seat || '—'}</p>
                </div>
                <div className="tabular-nums">
                  <span className="text-muted-foreground">完成 / 失败</span>
                  <p>
                    <RequestCounts completed={worker.completed} failed={worker.failed} />
                  </p>
                </div>
              </div>
              <div className="flex items-center justify-end gap-2 border-t border-border pt-2">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => onInspectWorker(worker.id)}
                  className="h-8 text-xs"
                >
                  详情
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onRequestDrainAction(worker, !worker.draining)}
                  className="h-8 text-xs"
                >
                  {worker.draining ? '恢复' : '排空'}
                </Button>
              </div>
            </div>
          ))
        )}
      </div>
    </section>
  )
}
