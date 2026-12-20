import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { WorkerStatusBadges } from '@/components/WorkerStatusBadges'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { computeSuccessRate, formatCount, formatExactTimestamp, formatRate } from '@/lib/format'

interface Props {
  workerId: string | null
  worker: WorkerStatus | null
  seat?: SeatStatus
  nowMs?: number
  onClose: () => void
  onRequestDrainAction: (worker: WorkerStatus, targetDraining: boolean) => void
}

export function WorkerDetailSheet({
  workerId,
  worker,
  seat,
  onClose,
  onRequestDrainAction,
}: Props) {
  const [copied, setCopied] = useState('')
  const rows = worker
    ? [
        ['模型', worker.model],
        ['提供方', worker.provider],
        ['席位', worker.seat],
        ['席位并发', seat?.paused ? '已暂停' : seat ? `${seat.active} / ${seat.capacity}` : '—'],
        ['已完成', formatCount(worker.completed)],
        ['失败', formatCount(worker.failed)],
        ['成功率', formatRate(computeSuccessRate(worker.completed, worker.failed))],
        ['最近心跳', formatExactTimestamp(worker.last_seen)],
      ]
    : []

  return (
    <Sheet
      open={workerId !== null}
      onOpenChange={(open) => {
        if (!open) {
          setCopied('')
          onClose()
        }
      }}
    >
      <SheetContent className="w-[94vw] gap-5 overflow-y-auto p-6 sm:max-w-md">
        <SheetHeader className="p-0">
          <SheetTitle>实例详情</SheetTitle>
          <SheetDescription className="sr-only">{workerId}</SheetDescription>
        </SheetHeader>
        {worker ? (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <span className="break-all font-mono text-sm">{worker.id}</span>
              {navigator.clipboard && (
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label="复制实例 ID"
                  onClick={() =>
                    void navigator.clipboard.writeText(worker.id).then(
                      () => setCopied(worker.id),
                      () => setCopied(''),
                    )
                  }
                >
                  {copied === worker.id ? <Check /> : <Copy />}
                </Button>
              )}
              <WorkerStatusBadges worker={worker} />
            </div>
            <dl className="divide-y text-sm">
              {rows.map(([label, value]) => (
                <div key={label} className="flex justify-between gap-4 py-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="break-all text-right tabular-nums">{value}</dd>
                </div>
              ))}
            </dl>
            <SheetFooter className="p-0">
              <Button onClick={() => onRequestDrainAction(worker, !worker.draining)}>
                {worker.draining ? '恢复调度' : '排空实例'}
              </Button>
            </SheetFooter>
          </>
        ) : (
          <p>实例已移除</p>
        )}
      </SheetContent>
    </Sheet>
  )
}
