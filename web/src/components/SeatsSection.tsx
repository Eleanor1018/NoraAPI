import { X } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { formatCount, isWorkerSeatPaused } from '@/lib/format'
import { cn } from '@/lib/utils'

interface SeatsSectionProps {
  seats: SeatStatus[]
  workers: WorkerStatus[]
  selectedSeat: string
  onSelectSeat: (seatId: string) => void
}

function getSeatState(seat: SeatStatus, linked: WorkerStatus[]) {
  const hasApi = linked.some((w) => w.kind === 'api')
  if (seat.paused) {
    return hasApi
      ? { label: 'Runner 已暂停', variant: 'secondary' as const }
      : { label: '已暂停', variant: 'destructive' as const }
  }
  if (!linked.some((w) => w.healthy && !w.draining))
    return { label: '无可用实例', variant: 'outline' as const, muted: true }
  if (seat.capacity === 0) return { label: '无额度', variant: 'outline' as const, muted: true }
  if (seat.active >= seat.capacity) return { label: '已满', variant: 'default' as const }
  if (seat.active > 0) return { label: '占用中', variant: 'secondary' as const }
  return { label: '空闲', variant: 'outline' as const }
}

export function SeatsSection({ seats, workers, selectedSeat, onSelectSeat }: SeatsSectionProps) {
  const totalActive = seats.reduce((sum, s) => sum + s.active, 0)
  const totalCapacity = seats.reduce((sum, s) => sum + s.capacity, 0)
  const workersBySeat = new Map<string, WorkerStatus[]>()
  for (const w of workers) {
    const list = workersBySeat.get(w.seat)
    if (list) list.push(w)
    else workersBySeat.set(w.seat, [w])
  }

  return (
    <section aria-label="席位" className="space-y-2.5">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="text-base font-semibold tracking-tight">席位</h2>
          <span className="text-xs text-muted-foreground tabular-nums">
            {formatCount(seats.length)} · 活跃 {formatCount(totalActive)} /{' '}
            {formatCount(totalCapacity)}
          </span>
        </div>
        {selectedSeat !== '*' && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => onSelectSeat('*')}
            className="h-7 px-2 text-xs text-muted-foreground"
          >
            <span className="font-mono">{selectedSeat}</span>
            <X className="size-3.5" />
          </Button>
        )}
      </div>

      <div className="overflow-hidden rounded-md border border-border bg-card">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/50 hover:bg-muted/50">
              <TableHead className="pl-3">席位</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">并发</TableHead>
              <TableHead className="pr-3 text-right">实例</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {seats.length === 0 ? (
              <TableRow>
                <TableCell colSpan={4} className="h-16 text-center text-sm text-muted-foreground">
                  暂无席位
                </TableCell>
              </TableRow>
            ) : (
              seats.map((seat) => {
                const linked = workersBySeat.get(seat.id) ?? []
                const available = linked.filter(
                  (w) => w.healthy && !w.draining && !isWorkerSeatPaused(w, seat),
                ).length
                const runners = linked.filter((w) => w.kind === 'runner').length
                const apis = linked.filter((w) => w.kind === 'api').length
                const draining = linked.filter((w) => w.draining).length
                const selected = selectedSeat === seat.id
                const state = getSeatState(seat, linked)
                const pct =
                  seat.capacity > 0
                    ? Math.min(100, Math.round((seat.active / seat.capacity) * 100))
                    : 0
                const toggle = () => onSelectSeat(selected ? '*' : seat.id)

                return (
                  <TableRow
                    key={seat.id}
                    data-state={selected ? 'selected' : undefined}
                    onClick={toggle}
                    className="cursor-pointer"
                  >
                    <TableCell className="pl-3">
                      <button
                        type="button"
                        aria-pressed={selected}
                        onClick={(e) => {
                          e.stopPropagation()
                          toggle()
                        }}
                        className="font-mono text-sm font-medium text-foreground underline-offset-4 hover:underline"
                      >
                        {seat.id}
                      </button>
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={state.variant}
                        className={cn(state.muted && 'text-muted-foreground')}
                      >
                        {state.label}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      <div className="inline-flex items-center justify-end gap-2">
                        <div className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-muted sm:block">
                          <div
                            className={cn(
                              'h-full rounded-full',
                              seat.paused ? 'bg-destructive' : 'bg-primary',
                            )}
                            style={{ width: `${pct}%` }}
                          />
                        </div>
                        <span className="font-medium">{formatCount(seat.active)}</span>
                        <span className="text-xs text-muted-foreground">
                          / {formatCount(seat.capacity)}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell className="pr-3 text-right text-xs text-muted-foreground tabular-nums">
                      {linked.length > 0 ? (
                        <>
                          {`${formatCount(available)}/${formatCount(linked.length)} 可用`}
                          {apis > 0
                            ? ` · ${runners > 0 ? `${formatCount(runners)} Runner · ` : ''}${formatCount(apis)} API`
                            : ''}
                          {draining > 0 ? ` · ${formatCount(draining)} 排空` : ''}
                        </>
                      ) : (
                        '0'
                      )}
                    </TableCell>
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>
    </section>
  )
}
