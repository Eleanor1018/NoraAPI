import type {
  SeatStatus,
  StorageMode,
  WorkerConnection,
  WorkerKind,
  WorkerProtocol,
  WorkerStatus,
} from '@/lib/api'

const numberFormatter = new Intl.NumberFormat('zh-CN')

const dateTimeFormatter = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

const clockFormatter = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

export function formatCount(value: number): string {
  if (!Number.isFinite(value)) return '0'
  return numberFormatter.format(Math.max(0, Math.trunc(value)))
}

export function formatUptime(totalSeconds: number): string {
  const safe = Math.max(0, Math.floor(Number.isFinite(totalSeconds) ? totalSeconds : 0))
  const days = Math.floor(safe / 86400)
  const hours = Math.floor((safe % 86400) / 3600)
  const minutes = Math.floor((safe % 3600) / 60)
  const seconds = safe % 60

  if (days > 0) {
    return hours > 0 ? `${days} 天 ${hours} 小时` : `${days} 天`
  }
  if (hours > 0) {
    return minutes > 0 ? `${hours} 小时 ${minutes} 分` : `${hours} 小时`
  }
  if (minutes > 0) {
    return seconds > 0 ? `${minutes} 分 ${seconds} 秒` : `${minutes} 分钟`
  }
  return `${seconds} 秒`
}

export function formatRelativeTime(iso: string | null, nowMs: number = Date.now()): string {
  if (!iso) return '尚无心跳'
  const parsed = Date.parse(iso)
  if (Number.isNaN(parsed)) return '时间格式无效'

  const diffSec = Math.floor((nowMs - parsed) / 1000)
  if (diffSec < -30) {
    return formatExactTimestamp(iso)
  }
  if (diffSec < 5) return '刚刚'
  if (diffSec < 60) return `${diffSec} 秒前`

  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`

  const diffHour = Math.floor(diffMin / 60)
  if (diffHour < 24) return `${diffHour} 小时前`

  const diffDay = Math.floor(diffHour / 24)
  return `${diffDay} 天前`
}

export function formatSyncRelative(syncedAt: Date | null, nowMs: number): string {
  if (!syncedAt) return '未同步'
  const diffSec = Math.max(0, Math.floor((nowMs - syncedAt.getTime()) / 1000))
  if (diffSec < 3) return '刚刚更新'
  if (diffSec < 60) return `${diffSec} 秒前`
  const diffMin = Math.floor(diffSec / 60)
  if (diffMin < 60) return `${diffMin} 分钟前`
  return clockFormatter.format(syncedAt)
}

export function formatExactTimestamp(iso: string | null): string {
  if (!iso) return '尚无记录'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return iso
  return dateTimeFormatter.format(date)
}

export function formatClockTime(date: Date | null): string {
  if (!date) return '--:--:--'
  return clockFormatter.format(date)
}

export function computeSuccessRate(completed: number, failed: number): number | null {
  const total = completed + failed
  if (total <= 0) return null
  return (completed / total) * 100
}

export function formatRate(rate: number | null): string {
  if (rate === null) return '—'
  if (rate === 100) return '100%'
  if (rate === 0) return '0%'
  if (rate > 99.9 && rate < 100) return '>99.9%'
  if (rate > 0 && rate < 0.1) return '<0.1%'
  return `${rate.toFixed(1)}%`
}

export function formatWorkerKind(kind: WorkerKind): string {
  return kind === 'api' ? 'API' : 'Runner'
}

export function formatWorkerProtocol(protocol: WorkerProtocol): string {
  if (protocol === 'responses') return 'Responses'
  if (protocol === 'chat_completions') return 'Chat Completions'
  if (protocol === 'anthropic') return 'Claude Messages'
  if (protocol === 'gemini') return 'Gemini'
  return protocol || '—'
}

export function formatStorageMode(storage: StorageMode): string {
  if (storage === 'sqlite') return 'SQLite'
  if (storage === 'postgres') return 'PostgreSQL'
  return '内存'
}

export function formatWorkerConnection(connection: WorkerConnection): string {
  if (connection === 'http') return 'HTTP'
  if (connection === 'reverse') return '反向连接'
  if (connection === 'direct') return '直连'
  return connection || '—'
}

export function formatWorkerRpm(rpm: number): string {
  return rpm > 0 ? `${formatCount(rpm)} RPM` : '不限'
}

export function formatWorkerLastSeenRelative(
  worker: Pick<WorkerStatus, 'kind' | 'last_seen'>,
  nowMs: number = Date.now(),
): string {
  if (!worker.last_seen) {
    return worker.kind === 'api' ? '尚无请求' : '尚无心跳'
  }
  return formatRelativeTime(worker.last_seen, nowMs)
}

export function formatWorkerLastSeenExact(
  worker: Pick<WorkerStatus, 'kind' | 'last_seen'>,
): string {
  if (!worker.last_seen) {
    return worker.kind === 'api' ? '尚无请求' : '尚无心跳'
  }
  return formatExactTimestamp(worker.last_seen)
}

export function isWorkerSeatPaused(
  worker: Pick<WorkerStatus, 'kind'>,
  seat?: Pick<SeatStatus, 'paused'>,
): boolean {
  return worker.kind === 'runner' && Boolean(seat?.paused)
}

export function getWorkerFreeSlots(
  worker: Pick<WorkerStatus, 'kind' | 'healthy' | 'draining' | 'busy' | 'active' | 'capacity'>,
  seat?: Pick<SeatStatus, 'paused'>,
): number {
  if (!worker.healthy || worker.draining || worker.busy) return 0
  if (isWorkerSeatPaused(worker, seat)) return 0
  return Math.max(0, worker.capacity - worker.active)
}

export function isWorkerSchedulable(
  worker: Pick<WorkerStatus, 'kind' | 'healthy' | 'draining' | 'busy' | 'active' | 'capacity'>,
  seat?: Pick<SeatStatus, 'paused' | 'active' | 'capacity'>,
): boolean {
  if (getWorkerFreeSlots(worker, seat) <= 0) return false
  if (seat && seat.active >= seat.capacity) return false
  return true
}
