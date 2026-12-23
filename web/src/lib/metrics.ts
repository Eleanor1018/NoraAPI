import { ApiError, fetchAdminJson, isRecord, type GatewayStatus } from '@/lib/api'
import type { RequestSummary, ModelSummary } from '@/lib/requests'

export type MetricsWindow = '15m' | '1h' | '24h'

export interface Latency {
  samples: number
  p50_ms: number | null
  p95_ms: number | null
  p99_ms: number | null
}

export interface MetricBucket {
  start: string
  requests: number
  completed: number
  failed: number
  rejected: number
  incomplete: number
  cancelled: number
  total_tokens: number
  known_usage: number
  p95_ms: number | null
  first_p95_ms: number | null
}

export interface Metrics {
  since: string
  until: string
  capacity: number
  limited: boolean
  dropped: number
  summary: RequestSummary
  last_minute: RequestSummary
  by_model: ModelSummary[]
  buckets: MetricBucket[]
  duration: Latency
  first: Latency
  queue: Latency
  reasons: { reason: string; count: number }[]
  dispatched: number
  affinity_hits: number
}

export interface PanelProps {
  status: GatewayStatus
  metrics: Metrics | null
  window: MetricsWindow
  onNavigate: (route: 'workers' | 'seats' | 'requests' | 'keys' | 'operations') => void
  onInspect: (id: string) => void
}

const count = (value: unknown) => typeof value === 'number' && Number.isInteger(value) && value >= 0
const optional = (value: unknown) => value === null || count(value)
const date = (value: unknown) => typeof value === 'string' && Number.isFinite(Date.parse(value))

function isLatency(value: unknown): value is Latency {
  return (
    isRecord(value) &&
    count(value.samples) &&
    [value.p50_ms, value.p95_ms, value.p99_ms].every(value.samples === 0 ? (v) => v === null : count)
  )
}

function hasCounts(value: Record<string, unknown>) {
  return [
    value.requests,
    value.completed,
    value.failed,
    value.rejected,
    value.cancelled,
    value.incomplete,
    value.total_tokens,
    value.known_usage,
  ].every(count)
}

function isSummary(value: unknown): value is RequestSummary {
  return (
    isRecord(value) &&
    hasCounts(value) &&
    optional(value.avg_first_ms) &&
    [
      value.known_input,
      value.known_output,
      value.known_cached,
      value.input_tokens,
      value.output_tokens,
      value.cached_tokens,
      value.avg_duration_ms,
    ].every(count)
  )
}

// Reject partial snapshots instead of turning missing measurements into healthy zeroes.
function isMetrics(value: unknown, window: MetricsWindow): value is Metrics {
  return (
    isRecord(value) &&
    date(value.since) &&
    date(value.until) &&
    typeof value.limited === 'boolean' &&
    count(value.capacity) &&
    count(value.dropped) &&
    count(value.dispatched) &&
    count(value.affinity_hits) &&
    isSummary(value.summary) &&
    isSummary(value.last_minute) &&
    isLatency(value.duration) &&
    isLatency(value.first) &&
    isLatency(value.queue) &&
    Array.isArray(value.by_model) &&
    value.by_model.every((m) => typeof m?.model === 'string' && isSummary(m)) &&
    Array.isArray(value.reasons) &&
    value.reasons.every((r) => typeof r?.reason === 'string' && count(r.count)) &&
    Array.isArray(value.buckets) &&
    value.buckets.length === (window === '24h' ? 24 : 30) &&
    value.buckets.every(
      (b) => isRecord(b) && date(b.start) && hasCounts(b) && optional(b.p95_ms) && optional(b.first_p95_ms),
    )
  )
}

export async function fetchMetrics(token: string, window: MetricsWindow, signal: AbortSignal) {
  const data = await fetchAdminJson(token, `/admin/api/metrics?window=${window}`, signal)
  if (!isMetrics(data, window)) throw new ApiError('统计数据无效', { kind: 'parse' })
  return data
}
