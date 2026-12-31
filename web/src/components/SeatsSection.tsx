import { useState, type FormEvent } from 'react'
import { ChevronRight, Pencil, Plus } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { FieldError, fieldErrorProps, focusField, type FormError } from '@/components/ui/field-error'
import { Input } from '@/components/ui/input'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  ApiError,
  isAbortError,
  type CreateSeatInput,
  type SeatCapacityInput,
  type SeatStatus,
  type WorkerStatus,
} from '@/lib/api'
import { formatCount, isWorkerSeatPaused } from '@/lib/format'
import { cn } from '@/lib/utils'

const IDENTIFIER_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/

interface SeatsSectionProps {
  seats: SeatStatus[]
  workers: WorkerStatus[]
  onSelectSeat: (seatId: string) => void
  onCreateSeat: (input: CreateSeatInput) => Promise<void>
  onUpdateCapacity: (input: SeatCapacityInput) => Promise<void>
}

function getSeatState(seat: SeatStatus, linked: WorkerStatus[]) {
  if (seat.paused) {
    return linked.some((w) => !isWorkerSeatPaused(w, seat))
      ? { label: '部分暂停', variant: 'secondary' as const }
      : { label: '已暂停', variant: 'destructive' as const }
  }
  if (!linked.some((w) => w.healthy && !w.draining))
    return { label: '无可用实例', variant: 'outline' as const, muted: true }
  if (seat.capacity === 0) return { label: '无额度', variant: 'outline' as const, muted: true }
  if (seat.active >= seat.capacity) return { label: '已满', variant: 'default' as const }
  if (seat.active > 0) return { label: '占用中', variant: 'secondary' as const }
  return { label: '空闲', variant: 'outline' as const }
}

export function SeatsSection({
  seats,
  workers,
  onSelectSeat,
  onCreateSeat,
  onUpdateCapacity,
}: SeatsSectionProps) {
  const [open, setOpen] = useState(false)
  const [editing, setEditing] = useState<SeatStatus | null>(null)
  const [conflict, setConflict] = useState('')
  const [seatId, setSeatId] = useState('')
  const [capacityInput, setCapacityInput] = useState('1')
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [formError, setFormError] = useState<FormError | null>(null)

  // Keep the original limit across polls. A new snapshot must never authorize
  // replacing a value the operator did not see when opening the form.
  const current = editing && seats.find((seat) => seat.id === editing.id)
  const changed =
    open && editing && !isSubmitting && (!current?.managed || current.capacity !== editing.capacity)
  const stale = conflict || (changed ? '席位状态已变更，请关闭后重新打开。' : '')
  const visibleError = stale ? { message: stale } : formError
  const disabled = isSubmitting || !!stale || !seatId.trim() || Number(capacityInput) === editing?.capacity

  const openForm = (seat: SeatStatus | null = null) => {
    setEditing(seat)
    setSeatId(seat?.id ?? '')
    setCapacityInput(String(seat?.capacity ?? 1))
    setFormError(null)
    setConflict('')
    setOpen(true)
  }

  const fail = (field: string, message: string) => {
    setFormError({ field, message })
    focusField(field)
  }

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (disabled) return

    const id = seatId.trim()
    if (!IDENTIFIER_PATTERN.test(id)) {
      fail('seat-id', '席位 ID 仅支持字母、数字及 ._-，且需以字母或数字开头')
      return
    }
    if (!editing && seats.some((s) => s.id === id)) {
      fail('seat-id', '席位已存在')
      return
    }
    const trimmedCapacity = capacityInput.trim()
    if (!/^\d+$/.test(trimmedCapacity)) {
      fail('seat-capacity', '并发上限需为正整数')
      return
    }
    const capacity = Number(trimmedCapacity)
    if (!Number.isSafeInteger(capacity) || capacity < 1 || capacity > 65536) {
      fail('seat-capacity', '并发上限需在 1 到 65536 之间')
      return
    }

    setIsSubmitting(true)
    setFormError(null)
    try {
      if (editing) {
        await onUpdateCapacity({ id: editing.id, capacity, expected_capacity: editing.capacity })
      } else {
        await onCreateSeat({ id, capacity })
      }
      setOpen(false)
    } catch (error) {
      if (isAbortError(error)) {
        setOpen(false)
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          setOpen(false)
          return
        }
        if (editing && error.status === 409) {
          setConflict('并发上限已变更，请重新打开后确认。')
          return
        }
        if (editing && error.status === 404) {
          setConflict('此席位已移除或不再允许修改。')
          return
        }
        setFormError({ message: error.message })
      } else {
        setFormError({ message: editing ? '调整并发上限失败，请稍后重试。' : '创建席位失败，请稍后重试。' })
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  const totalActive = seats.reduce((sum, s) => sum + s.active, 0)
  const totalCapacity = seats.reduce((sum, s) => sum + s.capacity, 0)
  const workersBySeat = new Map<string, WorkerStatus[]>()
  for (const w of workers) {
    const list = workersBySeat.get(w.seat)
    if (list) list.push(w)
    else workersBySeat.set(w.seat, [w])
  }

  return (
    <section aria-label="席位" className="space-y-3.5">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-muted-foreground tabular-nums">
          总并发 {formatCount(totalActive)} / {formatCount(totalCapacity)}
        </span>
        <Button size="sm" onClick={() => openForm()} className="h-9 px-4 text-xs">
          <Plus className="size-4" />
          新建席位
        </Button>
      </div>

      <div className="overflow-hidden rounded-2xl border border-border/80 bg-card shadow-panel">
        <Table>
          <TableHeader>
            <TableRow className="bg-muted/65 hover:bg-muted/65">
              <TableHead className="pl-5">席位</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">并发</TableHead>
              <TableHead className="pr-5 text-right">可用实例</TableHead>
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
                const state = getSeatState(seat, linked)
                const pct =
                  seat.capacity > 0
                    ? Math.min(100, Math.round((seat.active / seat.capacity) * 100))
                    : 0

                return (
                  <TableRow
                    key={seat.id}
                    onClick={() => onSelectSeat(seat.id)}
                    className="cursor-pointer"
                  >
                    <TableCell className="pl-5">
                      <button
                        type="button"
                        title="查看实例"
                        onClick={(e) => {
                          e.stopPropagation()
                          onSelectSeat(seat.id)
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
                        {seat.managed && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            title="调整并发上限"
                            aria-label={`调整 ${seat.id} 的并发上限`}
                            className="-my-1 size-8 text-primary"
                            onClick={(event) => {
                              event.stopPropagation()
                              openForm(seat)
                            }}
                          >
                            <Pencil className="size-3.5" />
                          </Button>
                        )}
                        <div className="hidden h-1.5 w-16 overflow-hidden rounded-full bg-muted sm:block">
                          <div
                            className={cn(
                              'h-full rounded-full',
                              seat.paused ? 'bg-amber-500' : 'bg-primary',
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
                    <TableCell className="pr-3 text-right tabular-nums">
                      <div className="inline-flex items-center gap-2">
                        <span>
                          {formatCount(available)}
                          <span className="text-xs text-muted-foreground">
                            {' '}
                            / {formatCount(linked.length)}
                          </span>
                        </span>
                        <ChevronRight aria-hidden="true" className="size-4 text-muted-foreground" />
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>

      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !isSubmitting) setOpen(false)
        }}
      >
        <DialogContent showCloseButton={!isSubmitting} className="max-h-[85svh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? '调整并发上限' : '新建席位'}</DialogTitle>
            <DialogDescription className={editing ? 'break-all' : 'sr-only'}>
              {editing ? `原上限为 ${formatCount(editing.capacity)}。调整不会中断正在处理的请求。` : '创建席位'}
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSubmit} className="space-y-4" noValidate>
            <div className="space-y-1.5">
              <label htmlFor="seat-id" className="text-sm font-medium">
                席位 ID
              </label>
              <Input
                {...fieldErrorProps('seat-id', visibleError)}
                value={seatId}
                onChange={(event) => {
                  setSeatId(event.target.value)
                  if (formError) setFormError(null)
                }}
                placeholder="例如 team-a"
                autoComplete="off"
                autoCorrect="off"
                autoCapitalize="off"
                spellCheck={false}
                disabled={isSubmitting || !!editing}
                className="font-mono"
              />
              <FieldError id="seat-id" error={visibleError} />
            </div>

            <div className="space-y-1.5">
              <label htmlFor="seat-capacity" className="text-sm font-medium">
                并发上限
              </label>
              <Input
                {...fieldErrorProps('seat-capacity', visibleError)}
                type="number"
                inputMode="numeric"
                min={1}
                max={65536}
                step={1}
                value={capacityInput}
                onChange={(event) => {
                  setCapacityInput(event.target.value)
                  if (formError) setFormError(null)
                }}
                disabled={isSubmitting || !!stale}
                className="tabular-nums"
              />
              <FieldError id="seat-capacity" error={visibleError} />
            </div>

            <FieldError error={visibleError} />

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setOpen(false)}
                disabled={isSubmitting}
              >
                取消
              </Button>
              <Button type="submit" disabled={disabled}>
                {editing ? (isSubmitting ? '保存中…' : '保存') : (isSubmitting ? '创建中…' : '创建')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  )
}
