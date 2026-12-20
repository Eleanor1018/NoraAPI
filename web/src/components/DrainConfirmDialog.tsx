import { useEffect, useState } from 'react'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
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
        if (!open && !isSubmitting) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{isDrainingAction ? '排空实例' : '恢复调度'}</AlertDialogTitle>
          <AlertDialogDescription className="break-all">
            {worker?.id}
            {isDrainingAction && ((worker?.active ?? 0) > 0 || worker?.busy)
              ? ' · 当前请求将继续执行'
              : ''}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {submitError && (
          <p role="alert" className="text-sm text-destructive">
            {submitError}
          </p>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={isSubmitting}>取消</AlertDialogCancel>
          <Button onClick={handleConfirm} disabled={isSubmitting || !liveWorker}>
            {isSubmitting ? '处理中…' : isDrainingAction ? '确认排空' : '确认恢复'}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
