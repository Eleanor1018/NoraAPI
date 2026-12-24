interface UsageWindow {
  used: number
  minutes?: number
  resetsAt?: number
}

export interface RunnerAccount {
  login: 'unconfirmed' | 'verified' | 'login_required' | 'mismatch'
  checkedAt: number
  listed?: boolean
  allowed?: boolean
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
    resetsAt: positive('resets_at' in raw && raw.resets_at, 253402300799),
  }
}

export function parseAccount(raw: unknown): RunnerAccount | undefined {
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
  return {
    login,
    checkedAt,
    listed: typeof data.listed === 'boolean' ? data.listed : undefined,
    allowed: typeof data.allowed === 'boolean' ? data.allowed : undefined,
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
