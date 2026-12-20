import { useMemo, useState } from 'react'
import {
  ArrowUpDown,
  ChevronRight,
  Cpu,
  PauseCircle,
  PlayCircle,
  RotateCcw,
  Search,
  Server,
  X,
} from 'lucide-react'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import {
  formatCount,
  formatExactTimestamp,
  formatRelativeTime,
} from '@/lib/format'
import { cn } from '@/lib/utils'

type StatusFilter = 'all' | 'schedulable' | 'busy' | 'draining' | 'unhealthy'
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

function getWorkerPriorityRank(worker: WorkerStatus): number {
  if (!worker.healthy) return 0
  if (worker.draining) return 1
  if (worker.busy) return 2
  return 3
}

function compareNatural(a: string, b: string): number {
  return a.localeCompare(b, 'zh-CN', { numeric: true, sensitivity: 'base' })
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
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const [providerFilter, setProviderFilter] = useState<string>('all')
  const [sortBy, setSortBy] = useState<SortKey>('priority')

  const providerOptions = useMemo(() => {
    const set = new Set<string>()
    for (const w of workers) {
      if (w.provider) set.add(w.provider)
    }
    if (providerFilter !== 'all') {
      set.add(providerFilter)
    }
    return Array.from(set).sort(compareNatural)
  }, [workers, providerFilter])

  const seatOptions = useMemo(() => {
    const set = new Set<string>()
    for (const s of seats) {
      if (s.id) set.add(s.id)
    }
    for (const w of workers) {
      if (w.seat) set.add(w.seat)
    }
    if (selectedSeat !== 'all') {
      set.add(selectedSeat)
    }
    return Array.from(set).sort(compareNatural)
  }, [seats, workers, selectedSeat])

  const available = useMemo(() => new Set(
    seats.filter((s) => !s.paused && s.active < s.capacity).map((s) => s.id),
  ), [seats])

  const statusCounts = useMemo(
    () => ({
      all: workers.length,
      schedulable: workers.filter((w) => w.healthy && !w.draining && !w.busy && available.has(w.seat)).length,
      busy: workers.filter((w) => w.busy).length,
      draining: workers.filter((w) => w.draining).length,
      unhealthy: workers.filter((w) => !w.healthy).length,
    }),
    [workers, available],
  )

  const filteredWorkers = useMemo(() => {
    const query = searchQuery.trim().toLowerCase()

    const matched = workers.filter((worker) => {
      if (selectedSeat !== 'all' && worker.seat !== selectedSeat) return false
      if (providerFilter !== 'all' && worker.provider !== providerFilter) return false

      if (statusFilter === 'schedulable' && !(worker.healthy && !worker.draining && !worker.busy && available.has(worker.seat))) {
        return false
      }
      if (statusFilter === 'busy' && !worker.busy) return false
      if (statusFilter === 'draining' && !worker.draining) return false
      if (statusFilter === 'unhealthy' && worker.healthy) return false

      if (query) {
        const haystack =
          `${worker.id} ${worker.provider} ${worker.model} ${worker.seat}`.toLowerCase()
        if (!haystack.includes(query)) return false
      }

      return true
    })

    return matched.sort((a, b) => {
      switch (sortBy) {
        case 'id':
          return compareNatural(a.id, b.id)
        case 'completed':
          return b.completed - a.completed || compareNatural(a.id, b.id)
        case 'failed':
          return b.failed - a.failed || compareNatural(a.id, b.id)
        case 'last_seen': {
          const aTime = a.last_seen ? Date.parse(a.last_seen) : Number.NEGATIVE_INFINITY
          const bTime = b.last_seen ? Date.parse(b.last_seen) : Number.NEGATIVE_INFINITY
          const aNorm = Number.isNaN(aTime) ? Number.NEGATIVE_INFINITY : aTime
          const bNorm = Number.isNaN(bTime) ? Number.NEGATIVE_INFINITY : bTime
          return bNorm - aNorm || compareNatural(a.id, b.id)
        }
        case 'priority':
        default:
          return (
            getWorkerPriorityRank(a) - getWorkerPriorityRank(b) ||
            compareNatural(a.id, b.id)
          )
      }
    })
  }, [workers, searchQuery, statusFilter, providerFilter, selectedSeat, sortBy, available])

  const hasActiveFilters =
    searchQuery.trim().length > 0 ||
    statusFilter !== 'all' ||
    providerFilter !== 'all' ||
    selectedSeat !== 'all'

  const resetAllFilters = () => {
    setSearchQuery('')
    setStatusFilter('all')
    setProviderFilter('all')
    onSeatChange('all')
  }

  const filterChips: Array<{ key: StatusFilter; label: string; count: number }> = [
    { key: 'all', label: '全部', count: statusCounts.all },
    { key: 'schedulable', label: '可调度', count: statusCounts.schedulable },
    { key: 'busy', label: '执行中', count: statusCounts.busy },
    { key: 'draining', label: '排空中', count: statusCounts.draining },
    { key: 'unhealthy', label: '异常', count: statusCounts.unhealthy },
  ]

  return (
    <section aria-label="工作实例列表" className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2.5">
          <h2 className="text-base font-semibold tracking-tight text-on-surface">
            工作实例
          </h2>
          <Badge variant="tonal" className="tabular-nums">
            显示 {formatCount(filteredWorkers.length)} / {formatCount(workers.length)}
          </Badge>
        </div>

        {hasActiveFilters ? (
          <Button
            variant="ghost"
            size="sm"
            onClick={resetAllFilters}
            className="h-8 gap-1.5 text-xs"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            重置筛选
          </Button>
        ) : null}
      </div>

      {/* Filter & Search Toolbar */}
      <Card className="overflow-hidden">
        <div className="space-y-3.5 border-b border-outline-variant/65 bg-surface-container-low/55 p-4 sm:p-5">
          <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
            <div className="relative flex-1 lg:max-w-md">
              <Search
                aria-hidden="true"
                className="pointer-events-none absolute top-1/2 left-3.5 h-4 w-4 -translate-y-1/2 text-on-surface-variant"
              />
              <Input
                type="text"
                inputMode="search"
                value={searchQuery}
                onChange={(event) => setSearchQuery(event.target.value)}
                placeholder="搜索实例 ID、提供方、模型或席位…"
                aria-label="搜索工作实例"
                className="h-10 rounded-full bg-surface-container-lowest pr-9 pl-9.5 text-xs sm:text-sm"
              />
              {searchQuery ? (
                <button
                  type="button"
                  onClick={() => setSearchQuery('')}
                  aria-label="清空搜索关键词"
                  className="absolute top-1/2 right-2 inline-flex h-6.5 w-6.5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full text-on-surface-variant transition-colors hover:bg-surface-container hover:text-on-surface"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              ) : null}
            </div>

            <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
              <Select value={providerFilter} onValueChange={setProviderFilter}>
                <SelectTrigger
                  aria-label="按提供方筛选"
                  className="h-9.5 sm:w-[144px]"
                >
                  <SelectValue placeholder="全部提供方" />
                </SelectTrigger>
                <SelectContent align="end">
                  <SelectItem value="all">全部提供方</SelectItem>
                  {providerOptions.map((provider) => (
                    <SelectItem key={provider} value={provider}>
                      {provider}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              <Select value={selectedSeat} onValueChange={onSeatChange}>
                <SelectTrigger
                  aria-label="按席位筛选"
                  className="h-9.5 sm:w-[144px]"
                >
                  <SelectValue placeholder="全部席位" />
                </SelectTrigger>
                <SelectContent align="end">
                  <SelectItem value="all">全部席位</SelectItem>
                  {seatOptions.map((seatId) => (
                    <SelectItem key={seatId} value={seatId}>
                      {seatId}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              <Select
                value={sortBy}
                onValueChange={(value) => setSortBy(value as SortKey)}
              >
                <SelectTrigger
                  aria-label="排序方式"
                  className="col-span-2 h-9.5 sm:col-span-1 sm:w-[152px]"
                >
                  <span className="flex items-center gap-1.5 truncate">
                    <ArrowUpDown className="h-3.5 w-3.5 shrink-0 text-on-surface-variant" />
                    <SelectValue />
                  </span>
                </SelectTrigger>
                <SelectContent align="end">
                  <SelectItem value="priority">按状态优先级</SelectItem>
                  <SelectItem value="id">按实例 ID</SelectItem>
                  <SelectItem value="completed">按已完成降序</SelectItem>
                  <SelectItem value="failed">按失败数降序</SelectItem>
                  <SelectItem value="last_seen">按最近心跳</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          {/* MD3 Tonal Status Filter Chips */}
          <div
            role="group"
            aria-label="按运行状态筛选"
            className="flex flex-wrap items-center gap-2"
          >
            {filterChips.map((chip) => {
              const active = statusFilter === chip.key
              return (
                <button
                  key={chip.key}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setStatusFilter(chip.key)}
                  className={cn(
                    'inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-full px-3.5 text-xs font-medium transition-all duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/35',
                    active
                      ? 'bg-primary text-primary-foreground shadow-[0_1px_2px_rgba(23,87,120,0.24)]'
                      : 'bg-surface-container-lowest text-on-surface-variant ring-1 ring-outline-variant/80 hover:bg-surface-container hover:text-on-surface',
                  )}
                >
                  <span>{chip.label}</span>
                  <span
                    className={cn(
                      'rounded-full px-1.5 py-0.5 text-[11px] leading-none tabular-nums',
                      active
                        ? 'bg-white/20 text-primary-foreground'
                        : 'bg-surface-container text-on-surface-variant',
                    )}
                  >
                    {formatCount(chip.count)}
                  </span>
                </button>
              )
            })}
          </div>
        </div>

        {/* Empty States */}
        {workers.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2.5 px-6 py-14 text-center">
            <span className="inline-flex h-12 w-12 items-center justify-center rounded-full bg-surface-container text-on-surface-variant">
              <Server className="h-5 w-5" />
            </span>
            <p className="text-sm font-medium text-on-surface">
              当前调度器暂无已注册的工作实例
            </p>
            <p className="max-w-sm text-xs leading-relaxed text-on-surface-variant">
              当常驻 CLI Pod 向网关完成实例注册后，将自动在此处显示其实时健康状态与调度统计。
            </p>
          </div>
        ) : filteredWorkers.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-3 px-6 py-12 text-center">
            <p className="text-sm font-medium text-on-surface">
              没有匹配当前筛选条件的实例
            </p>
            <Button variant="tonal" size="sm" onClick={resetAllFilters}>
              清除所有筛选条件
            </Button>
          </div>
        ) : (
          <>
            {/* Desktop Data Table */}
            <div className="hidden overflow-x-auto md:block">
              <table className="w-full border-collapse text-left">
                <thead>
                  <tr className="border-b border-outline-variant/65 bg-surface-container-low/35 text-[11px] font-medium tracking-wide text-on-surface-variant">
                    <th className="py-3 pr-3 pl-5">实例</th>
                    <th className="px-3 py-3">提供方 / 模型</th>
                    <th className="px-3 py-3">席位</th>
                    <th className="px-3 py-3">运行状态</th>
                    <th className="px-3 py-3 text-right">完成 / 失败</th>
                    <th className="px-3 py-3 text-right">最近心跳</th>
                    <th className="py-3 pr-5 pl-3 text-right">调度控制</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-outline-variant/55">
                  {filteredWorkers.map((worker) => (
                    <tr
                      key={worker.id}
                      onClick={() => onInspectWorker(worker.id)}
                      className={cn(
                        'group cursor-pointer transition-colors hover:bg-surface-container-low/70',
                        !worker.healthy && 'bg-error-container/15 hover:bg-error-container/25',
                      )}
                    >
                      <td className="py-3.5 pr-3 pl-5">
                        <div className="flex items-center gap-2.5">
                          <span
                            aria-hidden="true"
                            className={cn(
                              'h-2.5 w-2.5 shrink-0 rounded-full',
                              !worker.healthy
                                ? 'bg-error'
                                : worker.draining
                                  ? 'bg-warning'
                                  : worker.busy
                                    ? 'bg-info'
                                    : 'bg-success',
                            )}
                          />
                          <button
                            type="button"
                            onClick={(event) => {
                              event.stopPropagation()
                              onInspectWorker(worker.id)
                            }}
                            className="cursor-pointer font-mono text-sm font-semibold text-on-surface underline-offset-4 hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/35 rounded"
                          >
                            {worker.id}
                          </button>
                        </div>
                      </td>

                      <td className="px-3 py-3.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge variant="secondary" className="font-mono text-[11px]">
                            {worker.provider || '—'}
                          </Badge>
                          <span className="font-mono text-xs text-on-surface">
                            {worker.model || '—'}
                          </span>
                        </div>
                      </td>

                      <td className="px-3 py-3.5">
                        <span className="inline-flex items-center rounded-[10px] bg-surface-container-low px-2.5 py-1 font-mono text-xs text-on-surface-variant">
                          {worker.seat || '—'}
                        </span>
                      </td>

                      <td className="px-3 py-3.5">
                        <WorkerStatusBadges worker={worker} />
                      </td>

                      <td className="px-3 py-3.5 text-right tabular-nums">
                        <div className="inline-flex items-baseline gap-1.5 text-sm">
                          <span className="font-semibold text-on-surface">
                            {formatCount(worker.completed)}
                          </span>
                          <span className="text-on-surface-variant/60">/</span>
                          <span
                            className={cn(
                              'font-medium',
                              worker.failed > 0
                                ? 'text-on-error-container'
                                : 'text-on-surface-variant',
                            )}
                          >
                            {formatCount(worker.failed)}
                          </span>
                        </div>
                      </td>

                      <td className="px-3 py-3.5 text-right tabular-nums">
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <span
                              className={cn(
                                'text-xs',
                                worker.last_seen
                                  ? 'text-on-surface-variant'
                                  : 'text-on-surface-variant/65',
                              )}
                            >
                              {formatRelativeTime(worker.last_seen, nowMs)}
                            </span>
                          </TooltipTrigger>
                          <TooltipContent>
                            {formatExactTimestamp(worker.last_seen)}
                          </TooltipContent>
                        </Tooltip>
                      </td>

                      <td className="py-3.5 pr-5 pl-3 text-right">
                        <div
                          className="inline-flex items-center justify-end gap-1.5"
                          onClick={(event) => event.stopPropagation()}
                        >
                          {worker.draining ? (
                            <Button
                              variant="primaryTonal"
                              size="sm"
                              onClick={() => onRequestDrainAction(worker, false)}
                              className="h-8 gap-1.5 px-3 text-xs"
                            >
                              <PlayCircle className="h-3.5 w-3.5" />
                              恢复
                            </Button>
                          ) : (
                            <Button
                              variant="warningTonal"
                              size="sm"
                              onClick={() => onRequestDrainAction(worker, true)}
                              className="h-8 gap-1.5 px-3 text-xs"
                            >
                              <PauseCircle className="h-3.5 w-3.5" />
                              排空
                            </Button>
                          )}
                          <Button
                            variant="ghost"
                            size="iconSm"
                            onClick={() => onInspectWorker(worker.id)}
                            aria-label={`查看实例 ${worker.id} 详情`}
                            className="text-on-surface-variant group-hover:text-on-surface"
                          >
                            <ChevronRight className="h-4 w-4" />
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {/* Mobile Card List */}
            <div className="divide-y divide-outline-variant/60 md:hidden">
              {filteredWorkers.map((worker) => (
                <div
                  key={worker.id}
                  className={cn(
                    'space-y-3.5 p-4',
                    !worker.healthy && 'bg-error-container/15',
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 space-y-1.5">
                      <button
                        type="button"
                        onClick={() => onInspectWorker(worker.id)}
                        className="flex items-center gap-2 text-left"
                      >
                        <span
                          aria-hidden="true"
                          className={cn(
                            'h-2.5 w-2.5 shrink-0 rounded-full',
                            !worker.healthy
                              ? 'bg-error'
                              : worker.draining
                                ? 'bg-warning'
                                : worker.busy
                                  ? 'bg-info'
                                  : 'bg-success',
                          )}
                        />
                        <span className="truncate font-mono text-sm font-semibold text-on-surface">
                          {worker.id}
                        </span>
                      </button>
                      <WorkerStatusBadges worker={worker} compact />
                    </div>

                    <span className="shrink-0 text-[11px] text-on-surface-variant tabular-nums">
                      {formatRelativeTime(worker.last_seen, nowMs)}
                    </span>
                  </div>

                  <div className="grid grid-cols-2 gap-2 rounded-[14px] bg-surface-container-low/80 p-3 text-xs">
                    <div className="min-w-0 space-y-0.5">
                      <span className="flex items-center gap-1 text-[11px] text-on-surface-variant">
                        <Cpu className="h-3 w-3 shrink-0" />
                        提供方 / 模型
                      </span>
                      <p className="truncate font-mono font-medium text-on-surface">
                        {worker.provider || '—'} · {worker.model || '—'}
                      </p>
                    </div>

                    <div className="min-w-0 space-y-0.5">
                      <span className="block text-[11px] text-on-surface-variant">
                        所属席位
                      </span>
                      <p className="truncate font-mono font-medium text-on-surface">
                        {worker.seat || '—'}
                      </p>
                    </div>

                    <div className="space-y-0.5">
                      <span className="block text-[11px] text-on-surface-variant">
                        已完成
                      </span>
                      <p className="font-semibold text-on-surface tabular-nums">
                        {formatCount(worker.completed)}
                      </p>
                    </div>

                    <div className="space-y-0.5">
                      <span className="block text-[11px] text-on-surface-variant">
                        失败
                      </span>
                      <p
                        className={cn(
                          'font-semibold tabular-nums',
                          worker.failed > 0
                            ? 'text-on-error-container'
                            : 'text-on-surface',
                        )}
                      >
                        {formatCount(worker.failed)}
                      </p>
                    </div>
                  </div>

                  <div className="grid grid-cols-2 gap-2">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => onInspectWorker(worker.id)}
                      className="h-10"
                    >
                      查看详情
                    </Button>
                    {worker.draining ? (
                      <Button
                        variant="primaryTonal"
                        size="sm"
                        onClick={() => onRequestDrainAction(worker, false)}
                        className="h-10 gap-1.5"
                      >
                        <PlayCircle className="h-4 w-4" />
                        恢复调度
                      </Button>
                    ) : (
                      <Button
                        variant="warningTonal"
                        size="sm"
                        onClick={() => onRequestDrainAction(worker, true)}
                        className="h-10 gap-1.5"
                      >
                        <PauseCircle className="h-4 w-4" />
                        排空实例
                      </Button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </>
        )}
      </Card>
    </section>
  )
}
