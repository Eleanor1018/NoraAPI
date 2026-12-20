import { Badge } from '@/components/ui/badge'
import type { WorkerStatus } from '@/lib/api'

export function WorkerStatusBadges({ worker }: { worker: WorkerStatus; compact?: boolean }) {
  const state = !worker.healthy
    ? '异常'
    : worker.draining
      ? worker.busy
        ? '排空中'
        : '已排空'
      : worker.busy
        ? '执行中'
        : '空闲'
  const color = !worker.healthy
    ? 'bg-red-500'
    : worker.draining
      ? 'bg-amber-500'
      : worker.busy
        ? 'bg-blue-500'
        : 'bg-emerald-500'
  return (
    <Badge variant="outline" className="gap-1.5">
      <span className={`size-1.5 rounded-full ${color}`} />
      {state}
    </Badge>
  )
}
