import { parseChannel, type Channel, type ChannelAction, type ModelMapping } from './channels'
import { parseAccount, providerNames, requiresSubscription, type RunnerAccount } from './runner-account'

export type RunnerAuthMode = 'subscription' | 'api_key'
export type WorkerKind = 'runner' | 'api'
export type WorkerProtocol =
  | 'responses'
  | 'chat_completions'
  | 'anthropic'
  | 'gemini'
  | (string & {})
export type WorkerConnection = 'http' | 'reverse' | 'direct' | (string & {})
export type StorageMode = 'sqlite' | 'postgres' | 'memory'
export type RunnerProvider = 'codex' | 'claude' | 'gemini' | 'antigravity'
export type ApiProtocol = 'responses' | 'chat_completions' | 'anthropic' | 'gemini'

export interface WorkerScheduling {
  priority: number
  weight: number
  reserve_percent: number
}

export interface ModelCheck {
  status: 'passed' | 'denied' | 'failed'
  checked_at: string
  blocked: boolean
}

export interface WorkerStatus {
  scheduling: WorkerScheduling
  id: string
  kind: WorkerKind
  auth_mode: RunnerAuthMode
  protocol: WorkerProtocol
  connection: WorkerConnection
  provider: string
  model: string
  models: string[]
  seat: string
  healthy: boolean
  online: boolean
  account?: RunnerAccount
  model_checks?: Map<string, ModelCheck>
  runner_revision?: number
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
  managed: boolean
  paused: boolean
  paused_providers: string[]
  id: string
  capacity: number
  active: number
}

export interface ProjectStatus {
  id: string
  name: string
  seat: string
  paused: boolean
}

export type ProjectInput =
  | { seat: string; name: string }
  | { id: string; name?: string; paused?: boolean }

export interface KeyPolicyInput {
  models?: string[]
  all_models?: boolean
  expires_at?: string
  max_concurrency?: number
  rpm?: number
}

export interface ApiKeyStatus {
  project: string
  models: string[] | null
  expires_at: string
  expired: boolean
  active: number
  max_concurrency: number
  rpm: number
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
  channels: Channel[]
  storage: StorageMode | null
  workers: WorkerStatus[]
  pending: WorkerStatus[]
  queued: number
  queue_limit: number
  completed: number
  failed: number
  uptime_seconds: number
  seats: SeatStatus[]
  projects: ProjectStatus[]
  keys: ApiKeyStatus[]
}

export interface CreateSeatInput {
  id: string
  capacity: number
}

export interface SeatCapacityInput extends CreateSeatInput {
  expected_capacity: number
}

export interface CreateKeyInput extends KeyPolicyInput {
  project?: string
  name: string
  seat: string
}

export interface RegistrationUpdate {
  revision: number
  models?: string[]
  rotate_token?: true
}

export interface CreateRunnerBackendInput {
  id: string
  seat: string
  models: string[]
  kind: 'runner'
  provider: RunnerProvider
  auth_mode: RunnerAuthMode
  protocol: 'responses'
  connection: 'http' | 'reverse'
  url?: string
  secret: string
}

export interface CreateApiBackendInput {
  id: string
  seat: string
  kind: 'api'
  provider: string
  protocol: ApiProtocol
  connection: 'direct'
  base_url: string
  secret: string
  models: ModelMapping[]
  version?: number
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

function parseScheduling(raw: unknown, subscription: boolean): WorkerScheduling {
  const policy = isRecord(raw) ? raw : {}
  return {
    priority: toNonNegativeInt(policy.priority),
    weight: toNonNegativeInt(policy.weight) || 1,
    reserve_percent: subscription ? toNonNegativeInt(policy.reserve_percent) : 0,
  }
}

function parseModelCheck(raw: unknown): ModelCheck | undefined {
  if (!isRecord(raw)) return
  const { status, checked_at, blocked } = raw
  if (status !== 'passed' && status !== 'denied' && status !== 'failed') return
  if (typeof checked_at !== 'string' || !Number.isFinite(Date.parse(checked_at))) return
  if (typeof blocked !== 'boolean') return
  return { status, checked_at, blocked }
}

// An empty set advertises support. Older gateways omit the field entirely.
function parseModelChecks(raw: unknown, models: string[]) {
  if (!isRecord(raw)) return
  const checks = new Map<string, ModelCheck>()
  for (const model of models) {
    const check = parseModelCheck(raw[model])
    if (check) checks.set(model, check)
  }
  return checks
}

function parseWorker(raw: unknown): WorkerStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id).trim()
  if (!id) return null

  const kind = parseKind(raw.kind)
  const provider = toStringOrEmpty(raw.provider)
  const subscription =
    kind === 'runner' &&
    Object.hasOwn(providerNames, provider) &&
    (raw.auth_mode === 'subscription' || (requiresSubscription(provider) && !raw.auth_mode))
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

  const model = toStringOrEmpty(raw.model)
  const models = Array.isArray(raw.models) ? raw.models.filter((m): m is string => typeof m === 'string' && !!m) : []

  if (!models.length && model) models.push(model)
  return {
    id,
    kind,
    protocol,
    connection,
    provider,
    auth_mode: subscription ? 'subscription' : 'api_key',
    model,
    models,
    seat: toStringOrEmpty(raw.seat),
    healthy: Boolean(raw.healthy),
    online: Boolean(raw.online ?? raw.healthy),
    scheduling: parseScheduling(raw.scheduling, subscription),
    account: subscription ? parseAccount(raw.account, models) : undefined,
    runner_revision: subscription && Number.isSafeInteger(raw.runner_revision) && Number(raw.runner_revision) > 0
      ? Number(raw.runner_revision) : undefined,
    model_checks: subscription ? parseModelChecks(raw.model_checks, models) : undefined,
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
    managed: raw.managed === true,
    paused: raw.paused === true,
    paused_providers: Array.isArray(raw.paused_providers)
      ? raw.paused_providers.filter((p): p is string => typeof p === 'string' && p !== '')
      : [],
    capacity: toNonNegativeInt(raw.capacity),
    active: toNonNegativeInt(raw.active),
  }
}

function parseProject(raw: unknown): ProjectStatus | null {
  if (!isRecord(raw)) return null
  const id = toStringOrEmpty(raw.id)
  const seat = toStringOrEmpty(raw.seat)
  const name = toStringOrEmpty(raw.name)
  return id && seat && name ? { id, seat, name, paused: raw.paused === true } : null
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
    project: toStringOrEmpty(raw.project),
    models: raw.models == null ? null : Array.isArray(raw.models)
      ? raw.models.filter((m): m is string => typeof m === 'string') : [],
    expires_at: toStringOrEmpty(raw.expires_at),
    expired: raw.expired === true,
    active: toNonNegativeInt(raw.active),
    max_concurrency: toNonNegativeInt(raw.max_concurrency),
    rpm: toNonNegativeInt(raw.rpm),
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
  const projectsRaw = Array.isArray(raw.projects) ? raw.projects : []
  const keysRaw = Array.isArray(raw.keys) ? raw.keys : []

  const workers = workersRaw.map(parseWorker).filter((item): item is WorkerStatus => item !== null)
  const pending = pendingRaw.map(parseWorker).filter((item): item is WorkerStatus => item !== null)
  const seats = seatsRaw.map(parseSeat).filter((item): item is SeatStatus => item !== null)
  const keys = keysRaw.map(parseApiKey).filter((item): item is ApiKeyStatus => item !== null)

  return {
    channels: Array.isArray(raw.channels)
      ? raw.channels.map(parseChannel).filter((item): item is Channel => item !== null)
      : [],
    storage: parseStorageMode(raw.storage),
    workers,
    pending,
    queued: toNonNegativeInt(raw.queued),
    queue_limit: toNonNegativeInt(raw.queue_limit),
    completed: toNonNegativeInt(raw.completed),
    failed: toNonNegativeInt(raw.failed),
    uptime_seconds: toNonNegativeInt(raw.uptime_seconds),
    seats,
    projects: projectsRaw.map(parseProject).filter((p): p is ProjectStatus => p !== null),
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

async function checkAdminResponse(response: Response): Promise<void> {
  if (response.ok) return
  const { status } = response
  // An expired session must not wait for a proxy to finish its error body.
  if (status === 401) {
    discardBody(response)
    throw new ApiError(formatHttpErrorMessage(status, null), { status, kind: 'auth' })
  }
  const serverMessage = await extractServerErrorMessage(response)
  throw new ApiError(formatHttpErrorMessage(status, serverMessage), {
    status,
    kind: 'http',
    serverMessage,
  })
}

// Keep the deadline and external cancellation active until the response is consumed.
async function fetchWithTimeout<T>(
  url: string,
  init: RequestInit,
  signal: AbortSignal | undefined,
  read: (response: Response) => T | Promise<T>,
  timeoutMs = REQUEST_TIMEOUT_MS,
): Promise<T> {
  const deadline = AbortSignal.timeout(timeoutMs)
  const combined = signal ? AbortSignal.any([deadline, signal]) : deadline
  try {
    const response = await fetch(url, { ...init, credentials: 'omit', signal: combined })
    return await read(response)
  } catch (error) {
    if (signal?.aborted) throw new DOMException('Aborted', 'AbortError')
    if (error instanceof ApiError && error.kind === 'auth') throw error
    if (deadline.aborted) throw new ApiError('连接超时', { kind: 'timeout' })
    if (error instanceof ApiError) throw error
    if (error instanceof SyntaxError) throw new ApiError('响应数据无效', { kind: 'parse' })
    throw new ApiError('无法连接到网关服务', { kind: 'network' })
  }
}

export type AuthMode = 'token' | 'account'

export function fetchAuthMode(signal: AbortSignal): Promise<AuthMode> {
  return fetchWithTimeout('/admin/api/auth', { cache: 'no-store' }, signal, async (response) => {
    if (!response.ok) throw new ApiError('无法获取登录方式', { kind: 'http' })
    const data: unknown = await response.json()
    if (!isRecord(data) || (data.mode !== 'account' && data.mode !== 'token')) {
      throw new ApiError('登录方式无效', { kind: 'parse' })
    }
    return data.mode
  })
}

export function signInAccount(account: string, password: string, signal: AbortSignal) {
  return fetchWithTimeout(
    '/admin/api/login',
    {
      method: 'POST',
      cache: 'no-store',
      redirect: 'error',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ account, password }),
    },
    signal,
    async (response) => {
      if (!response.ok) {
        const message = response.status === 401 ? '账号或密码错误' : formatHttpErrorMessage(response.status, null)
        throw new ApiError(message, { kind: 'http', status: response.status })
      }
      const data: unknown = await response.json()
      if (!isRecord(data) || typeof data.token !== 'string' || !data.token) {
        throw new ApiError('无法建立登录会话', { kind: 'parse' })
      }
      return data.token
    },
  )
}

export function revokeSession(token: string) {
  return fetchWithTimeout(
    '/admin/api/logout',
    {
      method: 'POST',
      keepalive: true,
      redirect: 'error',
      headers: { Authorization: `Bearer ${token}` },
    },
    undefined,
    (response) => {
      if (!response.ok && response.status !== 401) throw new ApiError('退出登录失败', { kind: 'http' })
    },
  )
}

export async function fetchGatewayStatus(
  token: string,
  signal?: AbortSignal,
): Promise<GatewayStatus> {
  return parseGatewayStatus(await fetchAdminJson(token, STATUS_ENDPOINT, signal))
}

interface AdminRequest {
  method: 'GET' | 'POST' | 'PUT' | 'DELETE'
  signal?: AbortSignal
  body?: unknown
  timeoutMs?: number
}

function adminRequest<T>(
  token: string,
  url: string,
  { method, signal, body, timeoutMs }: AdminRequest,
  read: (response: Response) => T | Promise<T>,
): Promise<T> {
  const headers = new Headers({ Accept: 'application/json', Authorization: `Bearer ${token}` })
  if (body !== undefined) headers.set('Content-Type', 'application/json')
  return fetchWithTimeout(
    url,
    { method, cache: 'no-store', redirect: 'error', headers, body: JSON.stringify(body) },
    signal,
    async (response) => {
      await checkAdminResponse(response)
      return read(response)
    },
    timeoutMs,
  )
}

function discardBody(response: Response) {
  void response.body?.cancel().catch(() => {})
}

export function fetchAdminJson(token: string, url: string, signal?: AbortSignal): Promise<unknown> {
  return adminRequest(token, url, { method: 'GET', signal }, (response) => response.json())
}

export function testWorkerModel(token: string, id: string, model: string, signal: AbortSignal, revision?: number) {
  const url = `/admin/api/workers/${encodeURIComponent(id)}/models/test`
  const body = { model, confirm_usage: true, revision }
  return adminRequest(token, url, { method: 'POST', body, signal, timeoutMs: 45_000 }, async response => {
    const check = parseModelCheck(await response.json())
    if (!check || response.status !== 200) throw new ApiError('未能确认试调结果', { kind: 'parse' })
    return check
  })
}

function registrationPath(id: string) {
  return `/admin/api/workers/${encodeURIComponent(id)}/registration`
}

export function updateRegistration(token: string, id: string, body: RegistrationUpdate, signal: AbortSignal) {
  return adminRequest(token, registrationPath(id), { method: 'PUT', body, signal }, async response => {
    const result: unknown = await response.json()
    if (!isRecord(result) || !Number.isSafeInteger(result.revision) || Number(result.revision) <= body.revision) {
      throw new ApiError('未能确认实例更新', { kind: 'parse' })
    }
    if (!body.rotate_token) return
    if (typeof result.token !== 'string' || !result.token) {
      throw new ApiError('未收到新的实例令牌', { kind: 'parse' })
    }
    return result.token
  })
}

export function retireRegistration(token: string, id: string, revision: number, signal: AbortSignal) {
  return adminRequest(token, registrationPath(id), { method: 'DELETE', body: { revision }, signal }, discardBody)
}

export function setWorkerScheduling(
  token: string,
  workerId: string,
  body: WorkerScheduling,
  signal: AbortSignal,
): Promise<void> {
  const url = `/admin/api/workers/${encodeURIComponent(workerId)}/scheduling`
  return adminRequest(token, url, { method: 'PUT', body, signal }, discardBody)
}

export function setWorkerDrain(
  token: string,
  workerId: string,
  draining: boolean,
  signal?: AbortSignal,
): Promise<void> {
  const url = `/admin/api/workers/${encodeURIComponent(workerId)}/drain`
  return adminRequest(token, url, { method: 'PUT', body: { draining }, signal }, discardBody)
}

export function activateWorker(
  token: string,
  workerId: string,
  signal?: AbortSignal,
): Promise<void> {
  const url = `/admin/api/workers/${encodeURIComponent(workerId)}/activate`
  return adminRequest(token, url, { method: 'POST', signal }, discardBody)
}

export function resumeSeat(token: string, id: string, signal: AbortSignal, provider?: string) {
  const query = provider ? `?provider=${encodeURIComponent(provider)}` : ''
  const url = `/admin/api/seats/${encodeURIComponent(id)}/resume${query}`
  return adminRequest(token, url, { method: 'POST', signal }, discardBody)
}

export function createSeat(
  token: string,
  input: CreateSeatInput,
  signal?: AbortSignal,
): Promise<void> {
  const body = { id: input.id, capacity: input.capacity }
  return adminRequest(token, '/admin/api/seats', { method: 'POST', body, signal }, discardBody)
}

export function setSeatCapacity(
  token: string,
  { id, capacity, expected_capacity }: SeatCapacityInput,
  signal: AbortSignal,
): Promise<void> {
  const url = `/admin/api/seats/${encodeURIComponent(id)}/capacity`
  return adminRequest(token, url, { method: 'PUT', body: { capacity, expected_capacity }, signal }, discardBody)
}

export function saveProject(token: string, input: ProjectInput, signal: AbortSignal): Promise<string> {
  if ('id' in input) {
    const { id, ...body } = input
    const url = `/admin/api/projects/${encodeURIComponent(id)}`
    return adminRequest(token, url, { method: 'PUT', body, signal }, response => {
      discardBody(response)
      return id
    })
  }
  const request = { method: 'POST', body: input, signal } as const
  return adminRequest(token, '/admin/api/projects', request, async response => {
    const project = parseProject(await response.json())
    if (!project) throw new ApiError('项目响应不完整', { kind: 'parse' })
    return project.id
  })
}

export function updateKeyPolicy(
  token: string, id: string, input: KeyPolicyInput, signal: AbortSignal,
): Promise<void> {
  const url = `/admin/api/keys/${encodeURIComponent(id)}`
  return adminRequest(token, url, { method: 'PUT', body: input, signal }, discardBody)
}

export function createApiKey(
  token: string,
  input: CreateKeyInput,
  signal?: AbortSignal,
): Promise<IssuedApiKey> {
  return adminRequest(token, '/admin/api/keys', { method: 'POST', body: input, signal }, async (response) => {
    const data: unknown = await response.json()
    const meta = parseApiKey(data)
    const rawKey = isRecord(data) ? toStringOrEmpty(data.key).trim() : ''
    if (!meta || !rawKey) {
      throw new ApiError('密钥响应不完整', { status: response.status, kind: 'parse' })
    }
    return { ...meta, key: rawKey }
  })
}

export function revokeApiKey(
  token: string,
  id: string,
  signal?: AbortSignal,
): Promise<void> {
  const url = `/admin/api/keys/${encodeURIComponent(id)}`
  return adminRequest(token, url, { method: 'DELETE', signal }, discardBody)
}

export function createBackend(
  token: string,
  input: CreateBackendInput,
  signal?: AbortSignal,
): Promise<{ id: string }> {
  if (input.kind === 'api') {
    const { id, seat, provider, protocol, capacity, rpm, base_url, secret, version } = input
    const models = input.models
    const body = { id, seat, provider, protocol, capacity, rpm, base_url, secret, models, version }
    const path = version ? `/admin/api/channels/${encodeURIComponent(id)}` : '/admin/api/channels'
    return adminRequest(token, path, { method: version ? 'PUT' : 'POST', body, signal }, readChannel)
  }
  const payload = {
    id: input.id,
    seat: input.seat,
    ...(input.models.length === 1
      ? { model: input.models[0] }
      : { models: input.models.map(model => ({ model })) }),
    kind: 'runner',
    auth_mode: input.auth_mode,
    provider: input.provider,
    protocol: 'responses',
    connection: input.connection,
    ...(input.connection === 'http' && input.url ? { url: input.url } : {}),
    secret: input.secret,
  }

  const options = { method: 'POST', body: payload, signal } as const
  return adminRequest(token, '/admin/api/backends', options, async (response) => {
    // A successful 201/204 may omit the body. Never swallow a read timeout.
    const text = await response.text()
    const data: unknown = text.trim() ? JSON.parse(text) : null
    const id = isRecord(data) ? toStringOrEmpty(data.id).trim() : ''
    return { id: id || input.id }
  })
}

async function readChannel(response: Response): Promise<Channel> {
  const channel = parseChannel(await response.json())
  if (!channel) throw new ApiError('渠道响应无效', { kind: 'parse' })
  return channel
}

export function changeChannel(token: string, input: ChannelAction, signal: AbortSignal) {
  const { id, action, ...body } = input
  const path = `/admin/api/channels/${encodeURIComponent(id)}/${action}`
  const timeoutMs = action === 'test' ? 45_000 : undefined
  return adminRequest(token, path, { method: 'POST', body, signal, timeoutMs }, readChannel)
}

export function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError'
}
