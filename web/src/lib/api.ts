export interface WorkerStatus {
  id: string
  provider: string
  model: string
  seat: string
  healthy: boolean
  draining: boolean
  busy: boolean
  completed: number
  failed: number
  last_seen: string | null
}

export interface SeatStatus {
  paused: boolean
  id: string
  capacity: number
  active: number
}

export interface GatewayStatus {
  workers: WorkerStatus[]
  queued: number
  queue_limit: number
  completed: number
  failed: number
  uptime_seconds: number
  seats: SeatStatus[]
}

export type ApiErrorKind = 'auth' | 'network' | 'timeout' | 'http' | 'parse'

export class ApiError extends Error {
  readonly status: number | null
  readonly kind: ApiErrorKind
  readonly serverMessage: string | null

  constructor(
    message: string,
    options: {
      status?: number | null
      kind: ApiErrorKind
      serverMessage?: string | null
    },
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = options.status ?? null
    this.kind = options.kind
    this.serverMessage = options.serverMessage ?? null
  }
}

const REQUEST_TIMEOUT_MS = 12_000
const STATUS_ENDPOINT = '/admin/api/status'

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function toNonNegativeInt(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0
  return Math.max(0, Math.trunc(value))
}

function toStringOrEmpty(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function parseWorker(raw: unknown): WorkerStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id).trim()
  if (!id) return null

  const lastSeenRaw = raw.last_seen
  const lastSeen =
    typeof lastSeenRaw === 'string' && lastSeenRaw.trim().length > 0
      ? lastSeenRaw.trim()
      : null

  return {
    id,
    provider: toStringOrEmpty(raw.provider),
    model: toStringOrEmpty(raw.model),
    seat: toStringOrEmpty(raw.seat),
    healthy: Boolean(raw.healthy),
    draining: Boolean(raw.draining),
    busy: Boolean(raw.busy),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    last_seen: lastSeen,
  }
}

function parseSeat(raw: unknown): SeatStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id).trim()
  if (!id) return null

  return {
    id,
    paused: raw.paused === true,
    capacity: toNonNegativeInt(raw.capacity),
    active: toNonNegativeInt(raw.active),
  }
}

function parseGatewayStatus(raw: unknown): GatewayStatus {
  if (!isRecord(raw)) {
    throw new ApiError('控制面返回了无效的数据结构，请确认接口版本是否匹配。', {
      kind: 'parse',
    })
  }

  const hasCoreMetric =
    'workers' in raw ||
    'queued' in raw ||
    'queue_limit' in raw ||
    'uptime_seconds' in raw

  if (!hasCoreMetric) {
    throw new ApiError('控制面响应缺少预期状态字段，请检查网关反向代理配置。', {
      kind: 'parse',
    })
  }

  const workersRaw = Array.isArray(raw.workers) ? raw.workers : []
  const seatsRaw = Array.isArray(raw.seats) ? raw.seats : []

  const workers = workersRaw
    .map(parseWorker)
    .filter((item): item is WorkerStatus => item !== null)

  const seats = seatsRaw
    .map(parseSeat)
    .filter((item): item is SeatStatus => item !== null)

  return {
    workers,
    queued: toNonNegativeInt(raw.queued),
    queue_limit: toNonNegativeInt(raw.queue_limit),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    uptime_seconds: toNonNegativeInt(raw.uptime_seconds),
    seats,
  }
}

async function extractServerErrorMessage(response: Response): Promise<string | null> {
  try {
    const text = await response.text()
    if (!text.trim()) return null
    const parsed: unknown = JSON.parse(text)
    if (isRecord(parsed) && isRecord(parsed.error)) {
      const msg = parsed.error.message
      if (typeof msg === 'string' && msg.trim().length > 0) {
        return msg.trim()
      }
    }
    if (isRecord(parsed) && typeof parsed.message === 'string' && parsed.message.trim()) {
      return parsed.message.trim()
    }
    return null
  } catch {
    return null
  }
}

function formatHttpErrorMessage(status: number, serverMessage: string | null): string {
  const detail = serverMessage ? `（${serverMessage}）` : ''
  if (status === 401) {
    return `运维令牌认证失败或已失效${detail}`
  }
  if (status === 403) {
    return `当前令牌无权访问控制面接口${detail}`
  }
  if (status === 404) {
    return `未找到目标资源或控制面接口${detail}`
  }
  if (status === 409) {
    return `当前实例状态冲突，请刷新后重试${detail}`
  }
  if (status === 429) {
    return `请求过于频繁，请稍后重试${detail}`
  }
  if (status >= 500) {
    return `网关服务返回异常（HTTP ${status}）${detail}`
  }
  return `请求失败（HTTP ${status}）${detail}`
}

async function fetchWithTimeout(
  url: string,
  init: RequestInit,
  externalSignal?: AbortSignal,
): Promise<Response> {
  const controller = new AbortController()
  let timedOut = false

  const onExternalAbort = () => {
    controller.abort()
  }

  if (externalSignal) {
    if (externalSignal.aborted) {
      controller.abort()
    } else {
      externalSignal.addEventListener('abort', onExternalAbort, { once: true })
    }
  }

  const timerId = window.setTimeout(() => {
    timedOut = true
    controller.abort()
  }, REQUEST_TIMEOUT_MS)

  try {
    return await fetch(url, {
      ...init,
      signal: controller.signal,
    })
  } catch (error) {
    if (timedOut) {
      throw new ApiError('连接网关控制面超时，请检查网络或服务负载。', {
        kind: 'timeout',
      })
    }
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw error
    }
    throw new ApiError('无法连接到网关控制面，请确认服务已启动且网络可达。', {
      kind: 'network',
    })
  } finally {
    window.clearTimeout(timerId)
    if (externalSignal) {
      externalSignal.removeEventListener('abort', onExternalAbort)
    }
  }
}

export async function fetchGatewayStatus(
  token: string,
  signal?: AbortSignal,
): Promise<GatewayStatus> {
  const response = await fetchWithTimeout(
    STATUS_ENDPOINT,
    {
      method: 'GET',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        Authorization: `Bearer ${token}`,
      },
    },
    signal,
  )

  if (!response.ok) {
    const serverMessage = await extractServerErrorMessage(response)
    throw new ApiError(formatHttpErrorMessage(response.status, serverMessage), {
      status: response.status,
      kind: response.status === 401 ? 'auth' : 'http',
      serverMessage,
    })
  }

  let data: unknown
  try {
    data = await response.json()
  } catch {
    throw new ApiError('控制面未返回有效的 JSON 状态数据，请检查 /admin/api/status 路由。', {
      status: response.status,
      kind: 'parse',
    })
  }

  return parseGatewayStatus(data)
}

export async function setWorkerDrain(
  token: string,
  workerId: string,
  draining: boolean,
  signal?: AbortSignal,
): Promise<void> {
  const endpoint = `/admin/api/workers/${encodeURIComponent(workerId)}/drain`

  const response = await fetchWithTimeout(
    endpoint,
    {
      method: 'PUT',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify({ draining }),
    },
    signal,
  )

  if (response.status === 204 || response.ok) {
    return
  }

  const serverMessage = await extractServerErrorMessage(response)
  throw new ApiError(formatHttpErrorMessage(response.status, serverMessage), {
    status: response.status,
    kind: response.status === 401 ? 'auth' : 'http',
    serverMessage,
  })
}

export async function resumeSeat(token: string, id: string, signal: AbortSignal) {
  const response = await fetchWithTimeout(
    `/admin/api/seats/${encodeURIComponent(id)}/resume`,
    { method: 'POST', headers: { Authorization: `Bearer ${token}` } }, signal,
  )
  if (!response.ok) {
    throw new ApiError(formatHttpErrorMessage(response.status, null), {
      status: response.status,
      kind: response.status === 401 ? 'auth' : 'http',
    })
  }
}

export function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}
