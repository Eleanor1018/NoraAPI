export type WorkerKind = 'runner' | 'api'
export type WorkerProtocol =
  | 'responses'
  | 'chat_completions'
  | 'anthropic'
  | 'gemini'
  | (string & {})
export type WorkerConnection = 'http' | 'reverse' | 'direct' | (string & {})
export type StorageMode = 'sqlite' | 'postgres' | 'memory'
export type RunnerProvider = 'codex' | 'claude' | 'gemini'
export type ApiProtocol = 'responses' | 'chat_completions' | 'anthropic' | 'gemini'

export interface WorkerStatus {
  id: string
  kind: WorkerKind
  protocol: WorkerProtocol
  connection: WorkerConnection
  provider: string
  model: string
  seat: string
  healthy: boolean
  draining: boolean
  busy: boolean
  active: number
  capacity: number
  rpm: number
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

export interface ApiKeyStatus {
  id: string
  name: string
  seat: string
  created_at: string
  revoked: boolean
}

export interface IssuedApiKey extends ApiKeyStatus {
  key: string
}

export interface GatewayStatus {
  storage: StorageMode | null
  workers: WorkerStatus[]
  pending: WorkerStatus[]
  queued: number
  queue_limit: number
  completed: number
  failed: number
  uptime_seconds: number
  seats: SeatStatus[]
  keys: ApiKeyStatus[]
}

export interface CreateSeatInput {
  id: string
  capacity: number
}

export interface CreateKeyInput {
  name: string
  seat: string
}

export interface CreateRunnerBackendInput {
  id: string
  seat: string
  model: string
  kind: 'runner'
  provider: RunnerProvider
  protocol: 'responses'
  connection: 'http' | 'reverse'
  url?: string
  secret: string
}

export interface CreateApiBackendInput {
  id: string
  seat: string
  model: string
  kind: 'api'
  provider: string
  protocol: ApiProtocol
  connection: 'direct'
  base_url: string
  secret: string
  upstream_model?: string
  capacity: number
  rpm?: number
}

export type CreateBackendInput = CreateRunnerBackendInput | CreateApiBackendInput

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

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export function toNonNegativeInt(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0
  return Math.max(0, Math.trunc(value))
}

export function toStringOrEmpty(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function parseKind(value: unknown): WorkerKind {
  if (typeof value === 'string' && value.trim().toLowerCase() === 'api') {
    return 'api'
  }
  return 'runner'
}

function parseProtocol(value: unknown): WorkerProtocol {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (trimmed.length > 0) return trimmed
  }
  return 'responses'
}

function parseConnection(value: unknown, kind: WorkerKind): WorkerConnection {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (trimmed.length > 0) return trimmed
  }
  return kind === 'api' ? 'direct' : 'http'
}

function parseWorker(raw: unknown): WorkerStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id).trim()
  if (!id) return null

  const kind = parseKind(raw.kind)
  const protocol = parseProtocol(raw.protocol)
  const connection = parseConnection(raw.connection, kind)

  const hasCapacity = typeof raw.capacity === 'number' && Number.isFinite(raw.capacity)
  const hasActive = typeof raw.active === 'number' && Number.isFinite(raw.active)
  const busyRaw = Boolean(raw.busy)
  const rawActive = hasActive ? Math.max(0, Math.trunc(raw.active as number)) : null
  const capacity = hasCapacity
    ? Math.max(0, Math.trunc(raw.capacity as number))
    : Math.max(1, rawActive ?? (busyRaw ? 1 : 0))
  const active = rawActive ?? (busyRaw ? capacity : 0)
  const busy = typeof raw.busy === 'boolean' ? raw.busy : capacity > 0 && active >= capacity

  const lastSeenRaw = raw.last_seen
  const lastSeen =
    typeof lastSeenRaw === 'string' && lastSeenRaw.trim().length > 0 ? lastSeenRaw.trim() : null

  return {
    id,
    kind,
    protocol,
    connection,
    provider: toStringOrEmpty(raw.provider),
    model: toStringOrEmpty(raw.model),
    seat: toStringOrEmpty(raw.seat),
    healthy: Boolean(raw.healthy),
    draining: Boolean(raw.draining),
    busy,
    active,
    capacity,
    rpm: toNonNegativeInt(raw.rpm),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    last_seen: lastSeen,
  }
}

function parseStorageMode(value: unknown): StorageMode | null {
  if (typeof value !== 'string') return null
  const normalized = value.trim().toLowerCase()
  if (normalized === 'sqlite' || normalized === 'postgres' || normalized === 'memory') {
    return normalized
  }
  return null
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

function parseApiKey(raw: unknown): ApiKeyStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id).trim()
  if (!id) return null

  return {
    id,
    name: toStringOrEmpty(raw.name).trim(),
    seat: toStringOrEmpty(raw.seat).trim(),
    created_at: toStringOrEmpty(raw.created_at).trim(),
    revoked: raw.revoked === true,
  }
}

function parseGatewayStatus(raw: unknown): GatewayStatus {
  if (!isRecord(raw)) {
    throw new ApiError('状态数据无效', {
      kind: 'parse',
    })
  }

  const hasCoreMetric =
    'workers' in raw || 'queued' in raw || 'queue_limit' in raw || 'uptime_seconds' in raw

  if (!hasCoreMetric) {
    throw new ApiError('状态数据不完整', {
      kind: 'parse',
    })
  }

  const workersRaw = Array.isArray(raw.workers) ? raw.workers : []
  const pendingRaw = Array.isArray(raw.pending) ? raw.pending : []
  const seatsRaw = Array.isArray(raw.seats) ? raw.seats : []
  const keysRaw = Array.isArray(raw.keys) ? raw.keys : []

  const workers = workersRaw.map(parseWorker).filter((item): item is WorkerStatus => item !== null)
  const pending = pendingRaw.map(parseWorker).filter((item): item is WorkerStatus => item !== null)
  const seats = seatsRaw.map(parseSeat).filter((item): item is SeatStatus => item !== null)
  const keys = keysRaw.map(parseApiKey).filter((item): item is ApiKeyStatus => item !== null)

  return {
    storage: parseStorageMode(raw.storage),
    workers,
    pending,
    queued: toNonNegativeInt(raw.queued),
    queue_limit: toNonNegativeInt(raw.queue_limit),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    uptime_seconds: toNonNegativeInt(raw.uptime_seconds),
    seats,
    keys,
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
  if (status === 400) {
    return `请求参数无效${detail}`
  }
  if (status === 401) {
    return `运维令牌认证失败或已失效${detail}`
  }
  if (status === 403) {
    return `当前令牌无权访问管理接口${detail}`
  }
  if (status === 404) {
    return `未找到资源${detail}`
  }
  if (status === 409) {
    return `资源已存在或状态冲突，请刷新后重试${detail}`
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
      credentials: 'omit',
      signal: controller.signal,
    })
  } catch (error) {
    if (timedOut) {
      throw new ApiError('连接超时', {
        kind: 'timeout',
      })
    }
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw error
    }
    throw new ApiError('无法连接到网关服务，请确认服务已启动且网络可达。', {
      kind: 'network',
    })
  } finally {
    window.clearTimeout(timerId)
    if (externalSignal) {
      externalSignal.removeEventListener('abort', onExternalAbort)
    }
  }
}

export type AuthMode = 'token' | 'account'

export async function fetchAuthMode(signal: AbortSignal): Promise<AuthMode> {
  const response = await fetchWithTimeout('/admin/api/auth', { cache: 'no-store' }, signal)
  if (!response.ok) throw new ApiError('无法获取登录方式', { kind: 'http' })
  const data: unknown = await response.json()
  if (!isRecord(data) || (data.mode !== 'account' && data.mode !== 'token')) {
    throw new ApiError('登录方式无效', { kind: 'parse' })
  }
  return data.mode
}

export async function signInAccount(account: string, password: string, signal: AbortSignal) {
  const response = await fetchWithTimeout(
    '/admin/api/login',
    {
      method: 'POST',
      cache: 'no-store',
      redirect: 'error',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ account, password }),
    },
    signal,
  )
  if (!response.ok) {
    const message = response.status === 401 ? '账号或密码错误' : formatHttpErrorMessage(response.status, null)
    throw new ApiError(message, { kind: 'http', status: response.status })
  }
  const data: unknown = await response.json()
  if (!isRecord(data) || typeof data.token !== 'string' || !data.token) {
    throw new ApiError('无法建立登录会话', { kind: 'parse' })
  }
  return data.token
}

export async function revokeSession(token: string) {
  const res = await fetchWithTimeout('/admin/api/logout', {
    method: 'POST',
    keepalive: true,
    redirect: 'error',
    headers: { Authorization: `Bearer ${token}` },
  })
  if (!res.ok && res.status !== 401) throw new ApiError('退出登录失败', { kind: 'http' })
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
    throw new ApiError('状态数据无效', {
      status: response.status,
      kind: 'parse',
    })
  }

  return parseGatewayStatus(data)
}

export async function fetchAdminJson(
  token: string,
  url: string,
  signal?: AbortSignal,
): Promise<unknown> {
  const response = await fetchWithTimeout(
    url,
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

  try {
    return await response.json()
  } catch (error) {
    if (isAbortError(error)) throw error
    throw new ApiError('响应数据无效', {
      status: response.status,
      kind: 'parse',
    })
  }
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

export async function activateWorker(
  token: string,
  workerId: string,
  signal?: AbortSignal,
): Promise<void> {
  const endpoint = `/admin/api/workers/${encodeURIComponent(workerId)}/activate`

  const response = await fetchWithTimeout(
    endpoint,
    {
      method: 'POST',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        Authorization: `Bearer ${token}`,
      },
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
    {
      method: 'POST',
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
}

export async function createSeat(
  token: string,
  input: CreateSeatInput,
  signal?: AbortSignal,
): Promise<void> {
  const response = await fetchWithTimeout(
    '/admin/api/seats',
    {
      method: 'POST',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify({
        id: input.id,
        capacity: input.capacity,
      }),
    },
    signal,
  )

  if (response.status === 201 || response.status === 204 || response.ok) {
    return
  }

  const serverMessage = await extractServerErrorMessage(response)
  throw new ApiError(formatHttpErrorMessage(response.status, serverMessage), {
    status: response.status,
    kind: response.status === 401 ? 'auth' : 'http',
    serverMessage,
  })
}

export async function createApiKey(
  token: string,
  input: CreateKeyInput,
  signal?: AbortSignal,
): Promise<IssuedApiKey> {
  const response = await fetchWithTimeout(
    '/admin/api/keys',
    {
      method: 'POST',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify({
        name: input.name,
        seat: input.seat,
      }),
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
    throw new ApiError('密钥响应无效', {
      status: response.status,
      kind: 'parse',
    })
  }

  const meta = parseApiKey(data)
  const rawKey = isRecord(data) ? toStringOrEmpty(data.key).trim() : ''
  if (!meta || !rawKey) {
    throw new ApiError('密钥响应不完整', {
      status: response.status,
      kind: 'parse',
    })
  }

  return {
    ...meta,
    key: rawKey,
  }
}

export async function revokeApiKey(
  token: string,
  id: string,
  signal?: AbortSignal,
): Promise<void> {
  const response = await fetchWithTimeout(
    `/admin/api/keys/${encodeURIComponent(id)}`,
    {
      method: 'DELETE',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        Authorization: `Bearer ${token}`,
      },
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

export async function createBackend(
  token: string,
  input: CreateBackendInput,
  signal?: AbortSignal,
): Promise<{ id: string }> {
  const payload: Record<string, unknown> =
    input.kind === 'runner'
      ? {
          id: input.id,
          seat: input.seat,
          model: input.model,
          kind: 'runner',
          provider: input.provider,
          protocol: 'responses',
          connection: input.connection,
          ...(input.connection === 'http' && input.url ? { url: input.url } : {}),
          secret: input.secret,
        }
      : {
          id: input.id,
          seat: input.seat,
          model: input.model,
          kind: 'api',
          provider: input.provider,
          protocol: input.protocol,
          connection: 'direct',
          base_url: input.base_url,
          secret: input.secret,
          capacity: input.capacity,
          ...(input.upstream_model ? { upstream_model: input.upstream_model } : {}),
          ...(input.rpm !== undefined ? { rpm: input.rpm } : {}),
        }

  const response = await fetchWithTimeout(
    '/admin/api/backends',
    {
      method: 'POST',
      cache: 'no-store',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
      },
      body: JSON.stringify(payload),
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

  try {
    const data: unknown = await response.json()
    if (isRecord(data)) {
      const createdId = toStringOrEmpty(data.id).trim()
      if (createdId) return { id: createdId }
    }
  } catch {
    // Allow empty body on 201/204 if backend omits JSON.
  }

  return { id: input.id }
}

export function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}
