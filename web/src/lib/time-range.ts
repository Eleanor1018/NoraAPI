export const windowMinutes = { '15m': 15, '1h': 60, '24h': 1440, '7d': 10080 }
export type RelativeWindow = keyof typeof windowMinutes

// Local YYYY-MM-DDTHH:mm. Only log queries allow an empty boundary.
export interface FixedRange {
  since: string
  until: string
}

export type MetricsWindow = Exclude<RelativeWindow, '7d'> | FixedRange
export type LogRange = MetricsWindow | '7d' | 'all'

export function formatLocalTime(date: Date, precision: 'minute' | 'second' = 'minute') {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, precision === 'second' ? 19 : 16)
}

// Date silently advances local times skipped by DST. Require an exact round trip.
export function parseLocalTime(value: string) {
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return
  const precision = value.length === 16 ? 'minute' : 'second'
  return formatLocalTime(date, precision) === value ? date : undefined
}

export function timeParams(range: LogRange) {
  const params = new URLSearchParams()
  if (typeof range === 'string') {
    if (range !== 'all') params.set('window', range)
  } else {
    if (range.since) params.set('since', new Date(range.since).toISOString())
    if (range.until) params.set('until', new Date(range.until).toISOString())
  }
  return params
}
