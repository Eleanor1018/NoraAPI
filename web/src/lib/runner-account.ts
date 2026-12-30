import type { RunnerProvider, WorkerStatus } from './api'

export const IDENTIFIER_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/

export function parseModelNames(value: string) {
  return value.split(/[,，]/).map(name => name.trim())
}

export function modelInputError(names: string[]) {
  if (names.some(name => !IDENTIFIER_PATTERN.test(name))) {
    return '公开模型仅支持字母、数字及 ._-，且需以字母或数字开头'
  }
  if (names.length > 32 || new Set(names).size !== names.length) {
    return '最多添加 32 个模型，名称不能重复'
  }
}

export const providerNames = {
  codex: 'Codex',
  claude: 'Claude Code',
  gemini: 'Gemini CLI',
  antigravity: 'Antigravity CLI',
} satisfies Record<RunnerProvider, string>

export function providerName(id: string) {
  return Object.hasOwn(providerNames, id) ? providerNames[id as RunnerProvider] : id
}

export function requiresSubscription(provider: string) {
  return provider === 'codex' || provider === 'antigravity'
}

const plans = new Map([
  ['free', 'Free'],
  ['go', 'Go'],
  ['plus', 'Plus'],
  ['pro', 'Pro'],
  ['prolite', 'Pro Lite'],
  ['promax', 'Pro Max'],
  ['max', 'Max'],
  ['team', 'Team'],
  ['business', 'Business'],
  ['enterprise', 'Enterprise'],
  ['edu', 'Edu'],
  ['edu_plus', 'Edu Plus'],
  ['edu_pro', 'Edu Pro'],
  ['self_serve_business_prolite', 'Business Pro Lite'],
  ['self_serve_business_usage_based', 'Business 按量'],
  ['ent26', 'ENT26'],
  ['hc_consumption', 'HC Consumption'],
  ['law', 'Law'],
  ['finserv', 'FinServ'],
  ['enterprise_cbp_automation', 'Enterprise CBP Automation'],
  ['enterprise_cbp_usage_based', 'Enterprise CBP 按量'],
  ['sci', 'Sci'],
  ['sci_plus', 'Sci Plus'],
])

interface UsageWindow {
  used: number
  minutes?: number
  resetsAt?: number
  observedAt?: number
}

export interface RunnerAccount {
  login: 'unconfirmed' | 'verified' | 'login_required' | 'mismatch'
  plan?: string
  checkedAt: number
  listed?: boolean
  modelListings: Map<string, boolean>
  allowed?: boolean
  restartRequired: boolean
  limited: boolean
  primary?: UsageWindow
  secondary?: UsageWindow
}

function positive(value: unknown, max: number) {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 && value <= max
    ? value
    : undefined
}

function parseWindow(raw: unknown): UsageWindow | undefined {
  if (!raw || typeof raw !== 'object' || !('used_percent' in raw)) return
  const used = raw.used_percent
  if (typeof used !== 'number' || !Number.isInteger(used) || used < 0 || used > 100) return
  return {
    used,
    minutes: positive('minutes' in raw && raw.minutes, 5256000),
    observedAt: positive('observed_at' in raw && raw.observed_at, 253402300799),
    resetsAt: positive('resets_at' in raw && raw.resets_at, 253402300799),
  }
}

export function parseAccount(raw: unknown, models: string[]): RunnerAccount | undefined {
  if (!raw || typeof raw !== 'object') return
  const data = raw as Record<string, unknown>
  const { login } = data
  const checkedAt = positive(data.checked_at, 253402300799)
  if (
    !checkedAt ||
    (login !== 'unconfirmed' &&
      login !== 'verified' &&
      login !== 'login_required' &&
      login !== 'mismatch')
  )
    return
  const modelListings = new Map<string, boolean>()
  const listings = data.model_listings
  if (listings && typeof listings === 'object') {
    for (const [model, listed] of Object.entries(listings)) {
      if (models.includes(model) && typeof listed === 'boolean') modelListings.set(model, listed)
    }
  }
  return {
    login,
    modelListings,
    plan: typeof data.plan === 'string' ? plans.get(data.plan) : undefined,
    checkedAt,
    listed: typeof data.listed === 'boolean' ? data.listed : undefined,
    allowed: typeof data.allowed === 'boolean' ? data.allowed : undefined,
    restartRequired: data.restart_required === true,
    limited: data.limited === true || data.allowed === false,
    primary: parseWindow(data.primary),
    secondary: parseWindow(data.secondary),
  }
}

export function accountIssue(account?: RunnerAccount) {
  if (account?.login === 'login_required') return '需登录'
  if (account?.login === 'mismatch') return '账号不符'
  if (account?.limited) return account.allowed === false ? '额度受限' : '额度待复核'
  return null
}

export function loginLabel(account?: RunnerAccount) {
  if (account?.login === 'verified') return '已核验'
  if (account?.login === 'unconfirmed') return '待核验'
  return accountIssue(account) ?? '未知'
}

// Both timestamps come from the deployment, independent of the browser clock.
export function isAccountStale(worker: WorkerStatus) {
  if (!worker.account) return false
  const age = Date.parse(worker.last_seen ?? '') - worker.account.checkedAt * 1000
  return !Number.isFinite(age) || age > 300_000 || age < -60_000
}
