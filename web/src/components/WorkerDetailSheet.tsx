import { useEffect, useRef, useState } from 'react'
import {
  Check,
  Clock,
  Copy,
  Cpu,
  Layers,
  PauseCircle,
  PlayCircle,
  Server,
} from 'lucide-react'
import {
  getWorkerDispatchSummary,
  WorkerStatusBadges,
} from '@/components/WorkerStatusBadges'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Separator } from '@/components/ui/separator'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import {
  computeSuccessRate,
  formatCount,
  formatExactTimestamp,
  formatRate,
  formatRelativeTime,
} from '@/lib/format'
import { cn } from '@/lib/utils'

interface WorkerDetailSheetProps {
  workerId: string | null
  worker: WorkerStatus | null
  seat: SeatStatus | undefined
  nowMs: number
  onClose: () => void
  onRequestDrainAction: (worker: WorkerStatus, targetDraining: boolean) => void
}

const summarySurfaceClasses: Record<
  'success' | 'info' | 'warning' | 'error' | 'tonal',
  string
> = {
  success: 'bg-success-container/75 text-on-success-container',
  info: 'bg-info-container/80 text-on-info-container',
  warning: 'bg-warning-container/85 text-on-warning-container',
  error: 'bg-error-container/90 text-on-error-container',
  tonal: 'bg-surface-container text-on-surface-variant',
}

export function WorkerDetailSheet({
  workerId,
  worker,
  seat,
  nowMs,
  onClose,
  onRequestDrainAction,
}: WorkerDetailSheetProps) {
  const [copied, setCopied] = useState(false)
  const copyTimerRef = useRef<number | null>(null)

  useEffect(() => {
    setCopied(false)
    if (copyTimerRef.current !== null) {
      window.clearTimeout(copyTimerRef.current)
      copyTimerRef.current = null
    }
  }, [workerId])

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
    }
  }, [])

  const handleCopyId = async (id: string) => {
    try {
      await navigator.clipboard.writeText(id)
      setCopied(true)
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current)
      }
      copyTimerRef.current = window.setTimeout(() => {
        setCopied(false)
        copyTimerRef.current = null
      }, 1800)
    } catch {
      // Clipboard API may be unavailable in restricted contexts; fail silently.
    }
  }

  const dispatchSummary = worker ? getWorkerDispatchSummary(worker, seat) : null
  const successRate = worker
    ? computeSuccessRate(worker.completed, worker.failed)
    : null
  const seatRatio =
    seat && seat.capacity > 0 ? Math.min(1, seat.active / seat.capacity) : 0

  return (
    <Sheet open={workerId !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent side="responsive">
        <SheetHeader>
          <div className="flex items-center gap-2">
            <SheetTitle className="truncate font-mono text-lg">
              {worker ? worker.id : (workerId ?? '实例详情')}
            </SheetTitle>
            {worker ? (
              <Button
                variant="ghost"
                size="iconSm"
                onClick={() => void handleCopyId(worker.id)}
                aria-label="复制实例 ID"
                className="h-7.5 w-7.5 shrink-0"
              >
                {copied ? (
                  <Check className="h-3.5 w-3.5 text-success" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
              </Button>
            ) : null}
          </div>
          <SheetDescription>
            常驻 CLI 工作实例实时状态与进程级统计
          </SheetDescription>
        </SheetHeader>

        {worker && dispatchSummary ? (
          <>
            <div className="flex-1 space-y-5 overflow-y-auto px-6 pb-6">
              <WorkerStatusBadges worker={worker} />

              <div
                className={cn(
                  'rounded-[18px] px-4 py-3.5 space-y-1',
                  summarySurfaceClasses[dispatchSummary.tone],
                )}
              >
                <p className="text-xs font-semibold">{dispatchSummary.label}</p>
                <p className="text-xs leading-relaxed opacity-90">
                  {dispatchSummary.detail}
                </p>
              </div>

              {/* Execution Metrics */}
              <div className="space-y-2.5">
                <h4 className="text-xs font-medium text-on-surface-variant">
                  本进程请求统计
                </h4>
                <div className="grid grid-cols-3 gap-2.5">
                  <div className="rounded-[16px] bg-surface-container-low p-3.5">
                    <span className="block text-[11px] text-on-surface-variant">
                      已完成
                    </span>
                    <span className="mt-1 block text-xl font-semibold text-on-surface tabular-nums">
                      {formatCount(worker.completed)}
                    </span>
                  </div>

                  <div
                    className={cn(
                      'rounded-[16px] p-3.5',
                      worker.failed > 0
                        ? 'bg-error-container/55'
                        : 'bg-surface-container-low',
                    )}
                  >
                    <span className="block text-[11px] text-on-surface-variant">
                      失败
                    </span>
                    <span
                      className={cn(
                        'mt-1 block text-xl font-semibold tabular-nums',
                        worker.failed > 0
                          ? 'text-on-error-container'
                          : 'text-on-surface',
                      )}
                    >
                      {formatCount(worker.failed)}
                    </span>
                  </div>

                  <div className="rounded-[16px] bg-surface-container-low p-3.5">
                    <span className="block text-[11px] text-on-surface-variant">
                      成功率
                    </span>
                    <span className="mt-1 block text-xl font-semibold text-on-surface tabular-nums">
                      {formatRate(successRate)}
                    </span>
                  </div>
                </div>
              </div>

              <Separator />

              {/* Instance Identity & Seat Binding */}
              <div className="space-y-3">
                <h4 className="text-xs font-medium text-on-surface-variant">
                  实例属性与席位归属
                </h4>

                <dl className="space-y-2.5 text-xs">
                  <div className="flex items-center justify-between gap-3 rounded-[14px] bg-surface-container-low/75 px-3.5 py-2.5">
                    <dt className="flex items-center gap-1.5 text-on-surface-variant">
                      <Server className="h-3.5 w-3.5" />
                      提供方
                    </dt>
                    <dd className="font-mono font-medium text-on-surface">
                      {worker.provider || '—'}
                    </dd>
                  </div>

                  <div className="flex items-center justify-between gap-3 rounded-[14px] bg-surface-container-low/75 px-3.5 py-2.5">
                    <dt className="flex items-center gap-1.5 text-on-surface-variant">
                      <Cpu className="h-3.5 w-3.5" />
                      模型
                    </dt>
                    <dd className="font-mono font-medium text-on-surface">
                      {worker.model || '—'}
                    </dd>
                  </div>

                  <div className="space-y-2 rounded-[14px] bg-surface-container-low/75 px-3.5 py-3">
                    <div className="flex items-center justify-between gap-3">
                      <dt className="flex items-center gap-1.5 text-on-surface-variant">
                        <Layers className="h-3.5 w-3.5" />
                        所属席位
                      </dt>
                      <dd className="flex items-center gap-2 font-mono font-medium text-on-surface">
                        <span>{worker.seat || '—'}</span>
                        {seat ? (
                          <Badge variant="outline" className="font-mono text-[11px] tabular-nums">
                            {formatCount(seat.active)} / {formatCount(seat.capacity)}
                          </Badge>
                        ) : null}
                      </dd>
                    </div>
                    {seat ? (
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-container-high">
                        <div
                          className={cn(
                            'h-full rounded-full transition-all duration-300',
                            seat.capacity > 0 && seat.active >= seat.capacity
                              ? 'bg-warning'
                              : 'bg-primary',
                          )}
                          style={{
                            width: `${seat.active > 0 && seat.capacity > 0 ? Math.max(6, Math.round(seatRatio * 100)) : 0}%`,
                          }}
                        />
                      </div>
                    ) : null}
                  </div>

                  <div className="space-y-1 rounded-[14px] bg-surface-container-low/75 px-3.5 py-2.5">
                    <div className="flex items-center justify-between gap-3">
                      <dt className="flex items-center gap-1.5 text-on-surface-variant">
                        <Clock className="h-3.5 w-3.5" />
                        最近心跳
                      </dt>
                      <dd className="font-medium text-on-surface tabular-nums">
                        {formatRelativeTime(worker.last_seen, nowMs)}
                      </dd>
                    </div>
                    <p className="text-right font-mono text-[11px] text-on-surface-variant tabular-nums">
                      {formatExactTimestamp(worker.last_seen)}
                    </p>
                  </div>
                </dl>
              </div>

              <div className="rounded-[16px] border border-outline-variant/65 bg-surface-container-low/45 px-3.5 py-3 text-[11px] leading-relaxed text-on-surface-variant">
                排空控制仅作用于当前调度器进程：开启排空后将停止向此实例派发新请求，但不会中断其当前正在执行的请求。控制面不展示提示词、平台密钥或实例凭据。
              </div>
            </div>

            <SheetFooter>
              <Button variant="ghost" onClick={onClose}>
                关闭
              </Button>
              {worker.draining ? (
                <Button
                  variant="default"
                  onClick={() => onRequestDrainAction(worker, false)}
                >
                  <PlayCircle className="h-4 w-4" />
                  恢复调度
                </Button>
              ) : (
                <Button
                  variant="warningTonal"
                  onClick={() => onRequestDrainAction(worker, true)}
                >
                  <PauseCircle className="h-4 w-4" />
                  排空实例
                </Button>
              )}
            </SheetFooter>
          </>
        ) : (
          <>
            <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 py-12 text-center">
              <p className="text-sm font-medium text-on-surface">
                该实例已不在当前调度器列表中
              </p>
              <p className="text-xs text-on-surface-variant">
                可能已下线或被调度器移除，请返回列表查看最新状态。
              </p>
            </div>
            <SheetFooter>
              <Button variant="tonal" onClick={onClose}>
                返回列表
              </Button>
            </SheetFooter>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}
