import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import type { ModelTrial } from '@/components/RunnerModels'
import { RunnerAccountCard } from '@/components/RunnerAccountCard'
import { WorkerRegistration, type RegistrationActions } from '@/components/WorkerRegistration'
import { WorkerSchedulingCard } from '@/components/WorkerSchedulingCard'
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
import type { SeatStatus, WorkerScheduling, WorkerStatus } from '@/lib/api'
import {
  computeSuccessRate,
  formatCount,
  formatRate,
  formatWorkerConnection,
  formatWorkerKind,
  formatWorkerLastSeenExact,
  formatWorkerProtocol,
  formatWorkerRpm,
  isWorkerSeatPaused,
} from '@/lib/format'

interface Props extends RegistrationActions {
  workerId: string | null
  worker: WorkerStatus | null
  seat?: SeatStatus
  onClose: () => void
  onTestModel: ModelTrial['onTest']
  onSaveScheduling: (id: string, policy: WorkerScheduling) => Promise<void>
  onRequestDrainAction: (worker: WorkerStatus, targetDraining: boolean) => void
}

export function WorkerDetailSheet({
  workerId,
  worker,
  seat,
  onClose,
  onTestModel,
  updateRegistration,
  retireRegistration,
  onSaveScheduling,
  onRequestDrainAction,
}: Props) {
  const [copied, setCopied] = useState('')
  const seatPausedForWorker = worker ? isWorkerSeatPaused(worker, seat) : false
  const rows = worker
    ? [
        ['类型', formatWorkerKind(worker.kind)],
        ['连接', formatWorkerConnection(worker.connection)],
        ...(worker.kind === 'runner'
          ? [['认证方式', worker.auth_mode === 'subscription' ? '订阅登录' : 'API Key']]
          : []),
        ['协议', formatWorkerProtocol(worker.protocol)],
        ['提供方', worker.provider || '—'],
        // Avoid duplicating the account card’s model list.
        ...(worker.auth_mode === 'subscription' && (worker.model_checks || worker.models.length > 1)
          ? []
          : [['模型', worker.models.join('、') || '—']]),
        ['并发', `${formatCount(worker.active)} / ${formatCount(worker.capacity)}`],
        ...(worker.rpm > 0 ? [['速率上限', formatWorkerRpm(worker.rpm)]] : []),
        ['席位', worker.seat || '—'],
        [
          '席位并发',
          seatPausedForWorker
            ? '已暂停'
            : seat
              ? `${formatCount(seat.active)} / ${formatCount(seat.capacity)}`
              : '—',
        ],
        ['完成 / 失败', `${formatCount(worker.completed)} / ${formatCount(worker.failed)}`],
        ['成功率', formatRate(computeSuccessRate(worker.completed, worker.failed))],
        [worker.kind === 'api' ? '最近请求' : '最近心跳', formatWorkerLastSeenExact(worker)],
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
              <WorkerStatusBadges worker={worker} seat={seat} />
            </div>
            <RunnerAccountCard worker={worker} trial={{ onTest: onTestModel, paused: seatPausedForWorker }} />
            <WorkerSchedulingCard key={worker.id} worker={worker} onSave={onSaveScheduling} />
            <dl className="divide-y text-sm">
              {rows.map(([label, value]) => (
                <div key={label} className="flex justify-between gap-4 py-2.5">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="break-all text-right tabular-nums">{value}</dd>
                </div>
              ))}
            </dl>
            {worker.runner_revision && (
              <WorkerRegistration
                key={worker.id}
                worker={worker}
                updateRegistration={updateRegistration}
                retireRegistration={retireRegistration}
                onRetired={onClose}
              />
            )}
            <SheetFooter className="sticky -bottom-6 -mx-6 -mb-6 border-t bg-card px-6 py-4">
              <Button variant={worker.draining ? 'default' : 'outline'} onClick={() => onRequestDrainAction(worker, !worker.draining)}>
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
