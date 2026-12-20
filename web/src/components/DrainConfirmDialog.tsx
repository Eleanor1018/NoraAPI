import { useEffect, useState } from 'react'
import {
  AlertCircle,
  Loader2,
  PauseCircle,
  PlayCircle,
} from 'lucide-react'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ApiError, type WorkerStatus } from '@/lib/api'

export interface DrainActionTarget {
  workerId: string
  targetDraining: boolean
  snapshot: WorkerStatus
}

interface DrainConfirmDialogProps {
  target: DrainActionTarget | null
  liveWorker: WorkerStatus | null
  onClose: () => void
  onConfirm: (workerId: string, targetDraining: boolean) => Promise<void>
}

export function DrainConfirmDialog({
  target,
  liveWorker,
  onClose,
  onConfirm,
}: DrainConfirmDialogProps) {
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)

  useEffect(() => {
    setSubmitError(null)
    setIsSubmitting(false)
  }, [target])

  const worker = liveWorker ?? target?.snapshot ?? null
  const isDrainingAction = target?.targetDraining ?? true

  const handleConfirm = async () => {
    if (!target || isSubmitting) return
    setIsSubmitting(true)
    setSubmitError(null)

    try {
      await onConfirm(target.workerId, target.targetDraining)
      onClose()
    } catch (error) {
      if (error instanceof ApiError) {
        if (error.kind === 'auth') {
          onClose()
          return
        }
        setSubmitError(error.message)
      } else {
        setSubmitError('提交排空状态变更失败，请稍后重试。')
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <AlertDialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open && !isSubmitting) {
          onClose()
        }
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <div className="mb-1 flex items-center gap-2.5">
            <span
              className={
                isDrainingAction
                  ? 'inline-flex h-10 w-10 items-center justify-center rounded-full bg-warning-container text-on-warning-container'
                  : 'inline-flex h-10 w-10 items-center justify-center rounded-full bg-primary-container text-on-primary-container'
              }
            >
              {isDrainingAction ? (
                <PauseCircle className="h-5 w-5" />
              ) : (
                <PlayCircle className="h-5 w-5" />
              )}
            </span>
            <Badge variant={isDrainingAction ? 'warning' : 'default'}>
              {isDrainingAction ? '停止新派活' : '恢复派活'}
            </Badge>
          </div>

          <AlertDialogTitle>
            {isDrainingAction
              ? `确认排空实例 ${target?.workerId ?? ''}？`
              : `确认恢复实例 ${target?.workerId ?? ''} 调度？`}
          </AlertDialogTitle>

          <AlertDialogDescription>
            {isDrainingAction
              ? '开启排空后，调度器将停止向该实例分配新请求，但不会中断其当前正在执行的请求。排空状态仅在当前调度器进程内生效。'
              : '解除排空后，当该实例健康且所属席位存在并发余量时，调度器将重新向其分配请求。'}
          </AlertDialogDescription>
        </AlertDialogHeader>

        {worker ? (
          <div className="space-y-2 rounded-[18px] bg-surface-container-low p-3.5 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-on-surface-variant">目标实例</span>
              <span className="font-mono font-semibold text-on-surface">
                {worker.id}
              </span>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-on-surface-variant">提供方 / 模型</span>
              <span className="font-mono text-on-surface">
                {worker.provider || '—'} · {worker.model || '—'}
              </span>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-on-surface-variant">所属席位</span>
              <span className="font-mono text-on-surface">
                {worker.seat || '—'}
              </span>
            </div>

            {isDrainingAction && worker.busy ? (
              <p className="mt-1 rounded-[12px] bg-info-container/80 px-3 py-2 text-on-info-container">
                该实例当前正在处理 1 条前台请求，排空后将等待该请求自然完成。
              </p>
            ) : null}

            {!isDrainingAction && !worker.healthy ? (
              <p className="mt-1 rounded-[12px] bg-error-container/85 px-3 py-2 text-on-error-container">
                提示：该实例目前处于健康异常状态。解除排空标记后，仍需待健康检查恢复正常才会重新接收请求。
              </p>
            ) : null}
          </div>
        ) : null}

        {submitError ? (
          <div
            role="alert"
            className="flex items-start gap-2.5 rounded-[16px] bg-error-container px-3.5 py-3 text-xs leading-relaxed text-on-error-container"
          >
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{submitError}</span>
          </div>
        ) : null}

        <AlertDialogFooter>
          <AlertDialogCancel disabled={isSubmitting}>取消</AlertDialogCancel>
          <Button
            variant={isDrainingAction ? 'warningTonal' : 'default'}
            disabled={isSubmitting}
            onClick={() => void handleConfirm()}
          >
            {isSubmitting ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" />
                正在提交…
              </>
            ) : isDrainingAction ? (
              '确认排空'
            ) : (
              '确认恢复'
            )}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
