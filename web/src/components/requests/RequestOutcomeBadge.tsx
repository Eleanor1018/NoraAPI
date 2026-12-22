import { Badge } from '@/components/ui/badge'
import { formatOutcome } from '@/lib/request-format'
import { cn } from '@/lib/utils'

const DOT_CLASSES: Record<string, string> = {
  completed: 'bg-emerald-500',
  failed: 'bg-destructive',
  incomplete: 'bg-amber-500',
  cancelled: 'bg-muted-foreground',
  rejected: 'bg-orange-500',
}

export function RequestOutcomeBadge({ outcome }: { outcome: string }) {
  return (
    <Badge
      variant="outline"
      className={cn('gap-1.5', outcome === 'failed' && 'border-destructive/30 text-destructive')}
    >
      <span
        aria-hidden="true"
        className={cn('size-1.5 rounded-full', DOT_CLASSES[outcome] ?? 'bg-muted-foreground')}
      />
      {formatOutcome(outcome)}
    </Badge>
  )
}
