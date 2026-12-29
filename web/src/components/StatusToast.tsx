import { CheckCircle2, AlertCircle, X } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface ToastNotice {
  id: number
  message: string
  tone: 'success' | 'info' | 'error'
}

interface StatusToastProps {
  notice: ToastNotice | null
  onDismiss: () => void
}

export function StatusToast({ notice, onDismiss }: StatusToastProps) {
  // The live regions stay mounted: one that appears together with its text is often not announced.
  const card = notice && <ToastCard notice={notice} onDismiss={onDismiss} />
  const failed = notice?.tone === 'error'
  return (
    <div className="pointer-events-none fixed inset-x-4 bottom-5 z-40 flex justify-center sm:inset-x-auto sm:right-6 sm:justify-end">
      <div role="status" aria-live="polite">{!failed && card}</div>
      <div aria-live="assertive">{failed && card}</div>
    </div>
  )
}

function ToastCard({ notice, onDismiss }: { notice: ToastNotice; onDismiss: () => void }) {
  const Icon = notice.tone === 'error' ? AlertCircle : CheckCircle2
  return (
    <div className="pointer-events-auto flex max-w-md items-center gap-2.5 rounded-lg bg-foreground py-2.5 pr-2.5 pl-4 text-xs font-medium text-background shadow-[0_12px_32px_rgba(21,28,36,0.24)]">
      <Icon
        aria-hidden="true"
        className={cn(
          'h-4 w-4 shrink-0',
          notice.tone === 'success' ? 'text-[#87E0B5]' : notice.tone === 'error' ? 'text-[#FFB4AB]' : 'text-[#A9DBFA]',
        )}
      />
      <span className="leading-snug">{notice.message}</span>
      <button
        type="button"
        onClick={onDismiss}
        aria-label="关闭提示"
        className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded-full text-background/75 transition-colors hover:bg-white/15 focus-visible:outline-background hover:text-background"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  )
}
