import { useEffect, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

interface CopyRequestIdButtonProps {
  requestId: string
  className?: string
}

export function CopyRequestIdButton({ requestId, className }: CopyRequestIdButtonProps) {
  const [copiedId, setCopiedId] = useState<string | null>(null)
  const copied = copiedId === requestId

  useEffect(() => {
    if (copiedId === null) return
    const timerId = window.setTimeout(() => setCopiedId(null), 2000)
    return () => window.clearTimeout(timerId)
  }, [copiedId])

  if (!navigator.clipboard) return null

  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={copied ? '已复制请求 ID' : '复制请求 ID'}
      onClick={(event) => {
        event.stopPropagation()
        void navigator.clipboard.writeText(requestId).then(
          () => setCopiedId(requestId),
          () => setCopiedId(null),
        )
      }}
      className={cn('size-7 text-muted-foreground', className)}
    >
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
    </Button>
  )
}
