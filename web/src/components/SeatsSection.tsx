import { Filter, X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { formatCount } from '@/lib/format'
import { cn } from '@/lib/utils'

interface SeatsSectionProps {
  seats: SeatStatus[]
  workers: WorkerStatus[]
  selectedSeat: string
  onSelectSeat: (seatId: string) => void
}

export function SeatsSection({
  seats,
  workers,
  selectedSeat,
  onSelectSeat,
}: SeatsSectionProps) {
  const totalActive = seats.reduce((sum, s) => sum + s.active, 0)
  const totalCapacity = seats.reduce((sum, s) => sum + s.capacity, 0)

  const workersBySeat = new Map<string, WorkerStatus[]>()
  for (const worker of workers) {
    const existing = workersBySeat.get(worker.seat)
    if (existing) {
      existing.push(worker)
    } else {
      workersBySeat.set(worker.seat, [worker])
    }
  }

  return (
    <section aria-label="席位并发容量" className="space-y-3.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2.5">
          <h2 className="text-base font-semibold tracking-tight text-on-surface">
            席位并发容量
          </h2>
          <Badge variant="tonal" className="tabular-nums">
            {formatCount(seats.length)} 个席位 · 活跃 {formatCount(totalActive)} /{' '}
            {formatCount(totalCapacity)}
          </Badge>
        </div>

        {selectedSeat !== 'all' ? (
          <Button
            variant="primaryTonal"
            size="sm"
            onClick={() => onSelectSeat('all')}
            className="h-8 gap-1.5 text-xs"
          >
            <Filter className="h-3 w-3" />
            <span>席位筛选：{selectedSeat}</span>
            <X className="h-3.5 w-3.5" />
          </Button>
        ) : seats.length > 0 ? (
          <span className="text-xs text-on-surface-variant">
            点击席位卡片可筛选对应实例
          </span>
        ) : null}
      </div>

      {seats.length === 0 ? (
        <div className="rounded-[20px] border border-dashed border-outline-variant bg-surface-container-low/65 px-5 py-7 text-center text-xs text-on-surface-variant">
          当前调度器未上报席位容量信息。
        </div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,340px),1fr))] gap-3.5">
          {seats.map((seat) => {
            const linked = workersBySeat.get(seat.id) ?? []
            const healthyCount = linked.filter((w) => w.healthy).length
            const drainingCount = linked.filter((w) => w.draining).length
            const isSelected = selectedSeat === seat.id

            const ratio =
              seat.capacity > 0 ? Math.min(1, seat.active / seat.capacity) : 0
            const percent = Math.round(ratio * 100)
            const isFull = seat.capacity > 0 && seat.active >= seat.capacity

            const statusBadge =
              seat.paused
                ? { label: '额度暂停', variant: 'warning' as const, bar: 'bg-warning' }
                : !linked.some((w) => w.healthy && !w.draining)
                ? { label: '无可用实例', variant: 'tonal' as const, bar: 'bg-outline' }
                : seat.capacity === 0
                ? { label: '无额度', variant: 'tonal' as const, bar: 'bg-outline' }
                : isFull
                  ? { label: '并发已满', variant: 'warning' as const, bar: 'bg-warning' }
                  : seat.active > 0
                    ? { label: '占用中', variant: 'info' as const, bar: 'bg-primary' }
                    : { label: '空闲可用', variant: 'success' as const, bar: 'bg-success' }

            return (
              <button
                key={seat.id}
                type="button"
                aria-pressed={isSelected}
                onClick={() => onSelectSeat(isSelected ? 'all' : seat.id)}
                className={cn(
                  'group flex cursor-pointer flex-col gap-3.5 rounded-[20px] border p-4.5 text-left transition-all duration-150 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/35',
                  isSelected
                    ? 'border-primary bg-primary-container/40 shadow-[0_4px_14px_rgba(23,87,120,0.1)]'
                    : 'border-outline-variant/65 bg-surface-container-lowest hover:border-outline/55 hover:bg-surface-container-low/60',
                )}
              >
                <span className="flex items-start justify-between gap-2">
                  <span className="min-w-0 space-y-0.5">
                    <span className="block truncate font-mono text-sm font-semibold text-on-surface">
                      {seat.id}
                    </span>
                    <span className="block text-[11px] text-on-surface-variant tabular-nums">
                      {linked.length > 0
                        ? `${formatCount(linked.length)} 个实例 · ${formatCount(healthyCount)} 健康${drainingCount > 0 ? ` · ${formatCount(drainingCount)} 排空` : ''}`
                        : '暂未关联实例'}
                    </span>
                  </span>

                  <span className="flex shrink-0 items-center gap-1.5">
                    {isSelected ? (
                      <Badge variant="default">已筛选</Badge>
                    ) : null}
                    <Badge variant={statusBadge.variant}>{statusBadge.label}</Badge>
                  </span>
                </span>

                <span className="block space-y-2">
                  <span className="flex items-baseline justify-between gap-2 tabular-nums">
                    <span className="text-xs text-on-surface-variant">
                      活跃并发
                    </span>
                    <span className="flex items-baseline gap-1.5">
                      <span className="text-lg font-semibold text-on-surface">
                        {formatCount(seat.active)}
                      </span>
                      <span className="text-xs text-on-surface-variant">
                        / {formatCount(seat.capacity)}
                      </span>
                      {seat.capacity > 0 ? (
                        <span className="ml-1 font-mono text-[11px] text-on-surface-variant">
                          ({percent}%)
                        </span>
                      ) : null}
                    </span>
                  </span>

                  <span className="block h-2 w-full overflow-hidden rounded-full bg-surface-container-high">
                    <span
                      className={cn(
                        'block h-full rounded-full transition-all duration-300',
                        statusBadge.bar,
                      )}
                      style={{
                        width: `${seat.active > 0 && seat.capacity > 0 ? Math.max(6, percent) : 0}%`,
                      }}
                    />
                  </span>
                </span>
              </button>
            )
          })}
        </div>
      )}
    </section>
  )
}
