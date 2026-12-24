import { accountIssue } from '@/lib/runner-account'
import { Badge } from '@/components/ui/badge'
import type { WorkerStatus } from '@/lib/api'

export function WorkerStatusBadges({
  worker,
  seatPaused = false,
  loadOnly = false,
}: {
  worker: WorkerStatus
  seatPaused?: boolean
  loadOnly?: boolean
}) {
  const paused = worker.kind === 'runner' && seatPaused
  const hasActive = worker.active > 0 || worker.busy
  const state = !worker.healthy
    ? accountIssue(worker.account) ?? '异常'
    : worker.draining
      ? hasActive
        ? '排空中'
        : '已排空'
      : paused
        ? '席位暂停'
        : worker.busy
          ? worker.capacity > 1
            ? '已满'
            : '执行中'
          : worker.active > 0
            ? '执行中'
            : worker.kind === 'api' && !loadOnly
              ? '可调度'
              : '空闲'
  const color = !worker.healthy
    ? 'bg-red-500'
    : worker.draining || paused
      ? 'bg-amber-500'
      : hasActive
        ? 'bg-blue-500'
        : 'bg-emerald-500'
  return (
    <Badge variant="outline" className="gap-1.5">
      <span className={`size-1.5 rounded-full ${color}`} />
      {state}
    </Badge>
  )
}
