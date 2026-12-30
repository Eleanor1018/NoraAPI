import {
  ApiError,
  fetchAdminJson,
  isRecord,
  toNonNegativeInt,
  toStringOrEmpty,
  type ApiProtocol,
} from '@/lib/api'
import { runnerDiagnostics, type DiagnosticRows } from './runner-diagnostics'
import { timeParams, type LogRange } from '@/lib/time-range'

export type RequestOutcome = 'completed' | 'failed' | 'incomplete' | 'cancelled' | 'rejected'

export interface RequestUsage {
  input_tokens: number | null
  output_tokens: number | null
  total_tokens: number | null
  cached_tokens: number | null
}

export interface RequestRecord {
  id: string
  started_at: string
  seat: string
  key_id: string
  model: string
  protocol: string
  provider: string
  backend: string
  kind: string
  stream: boolean
  status: number
  outcome: string
  transport: string
  reason: string
  queue_ms: number
  first_ms: number | null
  duration_ms: number
  candidates: number
  affinity?: boolean
  selection?: string
  affinity_miss?: string
  usage: RequestUsage
  diagnostics: DiagnosticRows
}

export interface RequestSummary {
  requests: number
  completed: number
  failed: number
  incomplete: number
  cancelled: number
  rejected: number
  known_usage: number
  known_input: number
  known_output: number
  known_cached: number
  input_tokens: number
  output_tokens: number
  total_tokens: number
  cached_tokens: number
  avg_duration_ms: number
  avg_first_ms: number | null
  // Older gateways omit these measurements. Missing samples are distinct from a measured zero.
  cache_hit_ratio?: number | null
  cache_samples?: number | null
  first_p50_ms?: number | null
  first_p95_ms?: number | null
  output_tps?: number | null
  tps_samples?: number | null
}

export interface ModelSummary extends RequestSummary {
  model: string
}

export interface RequestPage {
  items: RequestRecord[]
  total: number
  summary: RequestSummary
  by_model: ModelSummary[]
  capacity: number
  dropped: number
}

export interface RequestFilters {
  seat: string
  model: string
  backend: string
  protocol: '' | ApiProtocol
  outcome: '' | RequestOutcome
  requestId: string
  keyId: string
  range: LogRange
}

export interface RequestView {
  filters: RequestFilters
  page: number
  pageSize: number
}

export const EMPTY_REQUEST_FILTERS: RequestFilters = {
  seat: '',
  model: '',
  backend: '',
  protocol: '',
  outcome: '',
  requestId: '',
  keyId: '',
  range: 'all',
}

export function hasRequestFilters(filters: RequestFilters): boolean {
  const { range, ...fields } = filters
  return range !== 'all' || Object.values(fields).some(Boolean)
}

function buildRequestParams({ filters, page, pageSize }: RequestView): URLSearchParams {
  const params = timeParams(filters.range)
  params.set('limit', String(pageSize))
  params.set('offset', String(page * pageSize))
  const optional = {
    seat: filters.seat,
    model: filters.model,
    backend: filters.backend,
    protocol: filters.protocol,
    outcome: filters.outcome,
    request_id: filters.requestId,
    key_id: filters.keyId,
  }
  for (const [name, value] of Object.entries(optional)) {
    if (value) params.set(name, value)
  }
  return params
}

function toNullableInt(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? toNonNegativeInt(value) : null
}

function parseRequestRecord(raw: unknown): RequestRecord | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id)
  if (!id) return null
  const usage = isRecord(raw.usage) ? raw.usage : {}

  return {
    id,
    started_at: toStringOrEmpty(raw.started_at),
    seat: toStringOrEmpty(raw.seat),
    key_id: toStringOrEmpty(raw.key_id),
    model: toStringOrEmpty(raw.model),
    protocol: toStringOrEmpty(raw.protocol),
    provider: toStringOrEmpty(raw.provider),
    backend: toStringOrEmpty(raw.backend),
    kind: toStringOrEmpty(raw.kind),
    stream: raw.stream === true,
    status: toNonNegativeInt(raw.status),
    outcome: toStringOrEmpty(raw.outcome),
    transport: toStringOrEmpty(raw.transport),
    reason: toStringOrEmpty(raw.reason),
    queue_ms: toNonNegativeInt(raw.queue_ms),
    first_ms: toNullableInt(raw.first_ms),
    duration_ms: toNonNegativeInt(raw.duration_ms),
    candidates: toNonNegativeInt(raw.candidates),
    affinity: typeof raw.affinity === 'boolean' ? raw.affinity : undefined,
    selection: toStringOrEmpty(raw.selection) || undefined,
    affinity_miss: toStringOrEmpty(raw.affinity_miss) || undefined,
    diagnostics: runnerDiagnostics(raw),
    usage: {
      input_tokens: toNullableInt(usage.input_tokens),
      output_tokens: toNullableInt(usage.output_tokens),
      total_tokens: toNullableInt(usage.total_tokens),
      cached_tokens: toNullableInt(usage.cached_tokens),
    },
  }
}

export function isMeasurement(value: unknown, max = Number.MAX_VALUE): value is number {
  return typeof value === 'number' && value >= 0 && value <= max
}

function measurementCount(value: unknown) {
  return isMeasurement(value) && Number.isInteger(value) ? value : null
}

export function parseSummary(raw: Record<string, unknown>): RequestSummary {
  return {
    requests: toNonNegativeInt(raw.requests),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    incomplete: toNonNegativeInt(raw.incomplete),
    cancelled: toNonNegativeInt(raw.cancelled),
    rejected: toNonNegativeInt(raw.rejected),
    known_usage: toNonNegativeInt(raw.known_usage),
    known_input: toNonNegativeInt(raw.known_input),
    known_output: toNonNegativeInt(raw.known_output),
    known_cached: toNonNegativeInt(raw.known_cached),
    input_tokens: toNonNegativeInt(raw.input_tokens),
    output_tokens: toNonNegativeInt(raw.output_tokens),
    total_tokens: toNonNegativeInt(raw.total_tokens),
    cached_tokens: toNonNegativeInt(raw.cached_tokens),
    avg_duration_ms: toNonNegativeInt(raw.avg_duration_ms),
    avg_first_ms: toNullableInt(raw.avg_first_ms),
    cache_hit_ratio: isMeasurement(raw.cache_hit_ratio, 1) ? raw.cache_hit_ratio : null,
    cache_samples: measurementCount(raw.cache_samples),
    first_p50_ms: measurementCount(raw.first_p50_ms),
    first_p95_ms: measurementCount(raw.first_p95_ms),
    output_tps: isMeasurement(raw.output_tps) ? raw.output_tps : null,
    tps_samples: measurementCount(raw.tps_samples),
  }
}

function parseRequestPage(raw: unknown): RequestPage {
  if (!isRecord(raw) || !Array.isArray(raw.items) || !isRecord(raw.summary)) {
    throw new ApiError('使用日志数据无效', { kind: 'parse' })
  }
  const byModel = Array.isArray(raw.by_model) ? raw.by_model : []

  return {
    items: raw.items
      .map(parseRequestRecord)
      .filter((item): item is RequestRecord => item !== null),
    total: toNonNegativeInt(raw.total),
    summary: parseSummary(raw.summary),
    by_model: byModel
      .filter(isRecord)
      .map((item) => ({ ...parseSummary(item), model: toStringOrEmpty(item.model) })),
    capacity: toNonNegativeInt(raw.capacity),
    dropped: toNonNegativeInt(raw.dropped),
  }
}

export async function fetchRequestPage(
  token: string,
  view: RequestView,
  signal: AbortSignal,
): Promise<RequestPage> {
  const data = await fetchAdminJson(token, `/admin/api/requests?${buildRequestParams(view)}`, signal)
  return parseRequestPage(data)
}
