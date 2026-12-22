import { formatCount } from '@/lib/format'
import type { RequestOutcome, RequestSummary } from '@/lib/requests'

export const OUTCOME_LABELS: Record<RequestOutcome, string> = {
  completed: '已完成',
  failed: '失败',
  incomplete: '未完成',
  cancelled: '已取消',
  rejected: '已拒绝',
}

const TRANSPORT_LABELS: Record<string, string> = {
  complete: '正常结束',
  eof: '连接提前结束',
  timeout: '超时',
  error: '传输错误',
  cancelled: '已取消',
  rejected: '已拒绝',
}

export function formatOutcome(outcome: string): string {
  return OUTCOME_LABELS[outcome as RequestOutcome] ?? (outcome || '—')
}

export function formatTransport(transport: string): string {
  return TRANSPORT_LABELS[transport] ?? (transport || '—')
}

export function formatRequestKind(kind: string): string {
  if (kind === 'api') return 'API'
  if (kind === 'runner') return 'Runner'
  return kind || '—'
}

export function formatRequestKey(keyId: string, keyNames: ReadonlyMap<string, string>): string {
  if (!keyId) return '静态密钥'
  return keyNames.get(keyId) || keyId
}

export function formatTokens(value: number | null): string {
  return value === null ? '—' : formatCount(value)
}

export function formatDuration(ms: number | null): string {
  if (ms === null) return '—'
  if (ms < 1000) return `${ms} 毫秒`
  if (ms < 60_000) return `${(Math.floor(ms / 10) / 100).toFixed(2)} 秒`
  const seconds = Math.floor(ms / 1000)
  return `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒`
}

export function getSummaryTokens(summary: RequestSummary) {
  // The API counts known totals only, so a zero component sum may just mean "never reported".
  const component = (value: number) => (value > 0 ? value : null)
  return {
    total: summary.known_usage > 0 ? summary.total_tokens : null,
    input: component(summary.input_tokens),
    output: component(summary.output_tokens),
    cached: component(summary.cached_tokens),
  }
}

export function getAverageDuration(summary: RequestSummary): number | null {
  return summary.requests > 0 ? summary.avg_duration_ms : null
}
