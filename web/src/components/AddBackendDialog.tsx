import { useEffect, useState } from 'react'
import { Check } from 'lucide-react'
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
import { ApiError, isAbortError, type WorkerStatus } from '@/lib/api'
import {
  formatCount,
  formatWorkerConnection,
  formatWorkerKind,
  formatWorkerProtocol,
  formatWorkerRpm,
} from '@/lib/format'
import { cn } from '@/lib/utils'

interface AddBackendDialogProps {
  open: boolean
  pending: WorkerStatus[]
  onClose: () => void
  onActivate: (workerId: string) => Promise<void>
}

export function AddBackendDialog({
  open,
  pending,
  onClose,
  onActivate,
}: AddBackendDialogProps) {
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      setSelectedId(null)
      setIsSubmitting(false)
      setSubmitError(null)
    }
  }, [open])

  const selectedWorker = pending.find((w) => w.id === selectedId) ?? null

  const handleConfirm = async () => {
    if (!selectedWorker || isSubmitting) return
    setIsSubmitting(true)
    setSubmitError(null)

    try {
      await onActivate(selectedWorker.id)
      onClose()
    } catch (error) {
      if (isAbortError(error)) {
        onClose()
        return
      }
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          onClose()
          return
        }
        setSubmitError(error.message)
      } else {
        setSubmitError('接入后端失败，请稍后重试。')
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen && !isSubmitting) onClose()
      }}
    >
      <DialogContent showCloseButton={!isSubmitting} className="max-h-[85svh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>添加后端</DialogTitle>
          <DialogDescription className="sr-only">选择待接入后端</DialogDescription>
        </DialogHeader>

        {pending.length === 0 ? (
          <div className="rounded-md border border-dashed border-border py-8 text-center text-sm text-muted-foreground">
            暂无待接入后端
          </div>
        ) : (
          <div
            role="radiogroup"
            aria-label="待接入后端"
            className="max-h-[50svh] space-y-2 overflow-y-auto"
          >
            {pending.map((item) => {
              const selected = selectedWorker?.id === item.id
              return (
                <button
                  key={item.id}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  disabled={isSubmitting}
                  onClick={() => {
                    setSelectedId(item.id)
                    setSubmitError(null)
                  }}
                  className={cn(
                    'flex w-full flex-col gap-2 rounded-md border p-3 text-left transition-colors',
                    selected
                      ? 'border-primary bg-accent/60'
                      : 'border-border bg-card hover:bg-muted/50',
                  )}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        aria-hidden="true"
                        className={cn(
                          'flex size-4 shrink-0 items-center justify-center rounded-full border',
                          selected
                            ? 'border-primary bg-primary text-primary-foreground'
                            : 'border-muted-foreground/40',
                        )}
                      >
                        {selected ? <Check className="size-3" /> : null}
                      </span>
                      <span className="truncate font-mono text-sm font-medium text-foreground">
                        {item.id}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Badge
                        variant="outline"
                        className={cn(
                          item.kind === 'api' &&
                            'border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-300',
                        )}
                      >
                        {formatWorkerKind(item.kind)}
                      </Badge>
                      <span className="text-xs text-muted-foreground">
                        {formatWorkerConnection(item.connection)}
                      </span>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1 pl-6 text-xs text-muted-foreground">
                    <Badge variant="secondary" className="font-mono">
                      {item.provider || '—'}
                    </Badge>
                    <span className="font-mono text-foreground">{item.model || '—'}</span>
                    <span>·</span>
                    <span>{formatWorkerProtocol(item.protocol)}</span>
                    <span>·</span>
                    <span className="tabular-nums">并发 {formatCount(item.capacity)}</span>
                    {item.rpm > 0 ? (
                      <>
                        <span>·</span>
                        <span className="tabular-nums">{formatWorkerRpm(item.rpm)}</span>
                      </>
                    ) : null}
                    {item.seat ? (
                      <>
                        <span>·</span>
                        <span className="font-mono">{item.seat}</span>
                      </>
                    ) : null}
                  </div>
                </button>
              )
            })}
          </div>
        )}

        {submitError ? (
          <p role="alert" className="text-sm text-destructive">
            {submitError}
          </p>
        ) : null}

        <DialogFooter>
          {pending.length === 0 ? (
            <Button variant="outline" onClick={onClose}>
              关闭
            </Button>
          ) : (
            <>
              <Button variant="outline" onClick={onClose} disabled={isSubmitting}>
                取消
              </Button>
              <Button onClick={handleConfirm} disabled={isSubmitting || !selectedWorker}>
                {isSubmitting ? '接入中…' : '确认添加'}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
