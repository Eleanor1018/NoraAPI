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
import { isAbortError } from '@/lib/api'

export interface PauseTarget {
  id: string
  provider?: string
  label: string
}

interface Props {
  target: PauseTarget | null
  onClose: () => void
  onConfirm: (target: PauseTarget) => Promise<void>
}

export function ResumeDialog({ target, onClose, onConfirm }: Props) {
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState(false)

  useEffect(() => setFailed(false), [target])

  async function confirm() {
    if (!target || busy) return
    setBusy(true)
    setFailed(false)
    try {
      await onConfirm(target)
      onClose()
    } catch (error) {
      if (isAbortError(error)) onClose()
      else setFailed(true)
    } finally {
      setBusy(false)
    }
  }

  return (
    <AlertDialog open={target !== null} onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>恢复调度</AlertDialogTitle>
          <AlertDialogDescription className="break-all">
            {target?.label}将重新接收请求。
          </AlertDialogDescription>
        </AlertDialogHeader>
        {failed && <p role="alert" className="text-sm text-destructive">恢复失败，请重试</p>}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>取消</AlertDialogCancel>
          <Button onClick={confirm} disabled={busy}>{busy ? '处理中…' : '确认恢复'}</Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
