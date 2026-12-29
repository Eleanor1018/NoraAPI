import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import type { GatewayStatus } from '@/lib/api'
import { formatCount, formatRate } from '@/lib/format'
import { cn } from '@/lib/utils'

export function resources(status: GatewayStatus) {
  return {
    active: status.seats.reduce((total, seat) => total + seat.active, 0),
    capacity: status.seats.reduce((total, seat) => total + seat.capacity, 0),
    paused: status.seats.filter((seat) => seat.paused).length,
    healthy: status.workers.filter((worker) => worker.healthy).length,
    draining: status.workers.filter((worker) => worker.draining).length,
  }
}

export function share(value: number, total: number) {
  return formatRate(total > 0 ? (value / total) * 100 : null)
}

const compact = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 })
const amount = (n: number) => (n < 100_000 ? formatCount(n) : compact.format(n))

type TileProps = {
  icon: LucideIcon
  label: string
  value: number | string | null
  limit?: number
  detail: ReactNode
  color?: 'violet' | 'teal' | 'rose' | 'amber'
  primary?: boolean
}

const colors = {
  violet: 'bg-secondary text-primary',
  teal: 'bg-chart-2/10 text-chart-2',
  rose: 'bg-chart-3/10 text-chart-3',
  amber: 'bg-chart-5/10 text-chart-5',
}

export function MetricTile({
  icon: Icon,
  label,
  value,
  limit,
  detail,
  color = 'violet',
  primary,
}: TileProps) {
  return (
    <div
      className={cn(
        'flex min-w-0 flex-col justify-between gap-2 rounded-[22px] border p-3.5 tabular-nums shadow-tile @md/content:p-5',
        primary ? 'border-primary/10 bg-secondary/75' : 'border-border/75 bg-card',
      )}
    >
      <div className="flex items-center justify-between gap-1">
        <span className="text-xs font-medium @md/content:text-sm">{label}</span>
        <span
          className={cn(
            'grid size-7 shrink-0 place-items-center rounded-xl @md/content:size-9',
            colors[color],
            primary && 'bg-primary text-primary-foreground',
          )}
        >
          <Icon className="size-4 @md/content:size-[18px]" strokeWidth={1.8} />
        </span>
      </div>
      <div
        className="break-words text-2xl font-semibold tracking-tight @md/content:text-3xl"
        title={typeof value === 'number' ? formatCount(value) : undefined}
      >
        {typeof value === 'number' ? amount(value) : (value ?? '—')}
        {limit !== undefined && (
          <span className="ml-1.5 text-sm font-medium text-muted-foreground" title={formatCount(limit)}>
            / {amount(limit)}
          </span>
        )}
      </div>
      <div className="flex flex-wrap gap-x-2.5 text-[11px] text-muted-foreground @md/content:text-xs">{detail}</div>
    </div>
  )
}
