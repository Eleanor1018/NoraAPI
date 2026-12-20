import { Badge } from '@/components/ui/badge'
import type { SeatStatus, WorkerStatus } from '@/lib/api'
import { cn } from '@/lib/utils'

export interface WorkerDispatchSummary {
  label: string
  detail: string
  tone: 'success' | 'info' | 'warning' | 'error' | 'tonal'
}

export function getWorkerDispatchSummary(
  worker: WorkerStatus,
  seat?: SeatStatus,
): WorkerDispatchSummary {
  if (!worker.healthy) {
    return {
      label: '健康检查异常',
      detail: worker.draining
        ? '实例处于异常且已开启排空，调度器不会分配新请求。'
        : '实例当前未通过健康检查，调度器已暂停向其派发新请求。',
      tone: 'error',
    }
  }

  if (worker.draining) {
    return worker.busy
      ? {
          label: '排空中 · 执行收尾',
          detail: '已停止接收新请求，当前正在处理的请求将继续完成而不被中断。',
          tone: 'warning',
        }
      : {
          label: '已排空 · 停止派活',
          detail: '实例已处于空闲并停止接收新请求，可随时恢复调度。',
          tone: 'warning',
        }
  }

  if (worker.busy) {
    return {
      label: '执行中 · 单并发占用',
      detail: '实例正在处理 1 条前台请求，完成后将重新回到可调度状态。',
      tone: 'info',
    }
  }

  if (seat?.paused) {
    return { label: '席位暂停', detail: '上游额度已耗尽，等待运维人员确认恢复。', tone: 'warning' }
  }

  if (seat && seat.capacity === 0) {
    return {
      label: '空闲 · 席位无并发额度',
      detail: `实例本身健康，但所属席位 ${seat.id} 当前配置并发上限为 0。`,
      tone: 'tonal',
    }
  }

  if (seat && seat.capacity > 0 && seat.active >= seat.capacity) {
    return {
      label: '空闲 · 所属席位并发已满',
      detail: `实例本身健康空闲，但席位 ${seat.id} 并发已满（${seat.active}/${seat.capacity}），需等待同席位请求释放额度。`,
      tone: 'warning',
    }
  }

  return {
    label: '健康就绪 · 可接收新请求',
    detail: '实例健康且处于空闲状态，调度器可立即向其分配兼容的新请求。',
    tone: 'success',
  }
}

interface WorkerStatusBadgesProps {
  worker: WorkerStatus
  compact?: boolean
}

export function WorkerStatusBadges({ worker, compact = false }: WorkerStatusBadgesProps) {
  return (
    <div className={cn('flex flex-wrap items-center gap-1.5', compact && 'gap-1')}>
      <Badge variant={worker.healthy ? 'success' : 'error'}>
        <span
          aria-hidden="true"
          className={cn(
            'h-1.5 w-1.5 rounded-full',
            worker.healthy ? 'bg-success' : 'bg-error',
          )}
        />
        {worker.healthy ? '健康' : '异常'}
      </Badge>

      <Badge variant={worker.busy ? 'info' : 'tonal'}>
        <span
          aria-hidden="true"
          className={cn(
            'h-1.5 w-1.5 rounded-full',
            worker.busy ? 'animate-pulse bg-info' : 'bg-on-surface-variant/55',
          )}
        />
        {worker.busy ? '执行中' : '空闲'}
      </Badge>

      {worker.draining ? (
        <Badge variant="warning">
          <span aria-hidden="true" className="h-1.5 w-1.5 rounded-full bg-warning" />
          排空中
        </Badge>
      ) : null}
    </div>
  )
}
