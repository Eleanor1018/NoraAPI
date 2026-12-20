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
  if (!notice) return null
  const Icon = notice.tone === 'error' ? AlertCircle : CheckCircle2

  return (
    <div
      role="status"
      aria-live="polite"
      className="pointer-events-none fixed inset-x-4 bottom-5 z-40 flex justify-center sm:inset-x-auto sm:right-6 sm:justify-end"
    >
      <div
        className={cn(
          'md3-rise-in pointer-events-auto flex max-w-md items-center gap-2.5 rounded-full bg-on-surface py-2.5 pr-2.5 pl-4 text-xs font-medium text-surface-container-lowest shadow-[0_12px_32px_rgba(21,28,36,0.24)]',
        )}
      >
        <Icon
          aria-hidden="true"
          className={cn(
            'h-4 w-4 shrink-0',
            notice.tone === 'success' ? 'text-[#87E0B5]' : 'text-[#A9DBFA]',
          )}
        />
        <span className="leading-snug">{notice.message}</span>
        <button
          type="button"
          onClick={onDismiss}
          aria-label="关闭提示"
          className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded-full text-surface-container-lowest/75 transition-colors hover:bg-white/15 hover:text-surface-container-lowest"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      </div>
    </div>
  )
}
