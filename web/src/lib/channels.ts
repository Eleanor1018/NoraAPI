import type { ApiProtocol } from './api'

export interface ModelMapping {
  model: string
  upstream_model?: string
}

export interface Channel {
  id: string
  seat: string
  provider: string
  protocol: ApiProtocol
  capacity: number
  rpm: number
  active: number
  models: ModelMapping[]
  version: number
  state: 'preconfigured' | 'pending' | 'verified' | 'failed' | 'enabled' | 'disabled'
  check?: { model: string; at: string; passed: boolean }
}

export type ChatLimitField = 'max_completion_tokens' | 'max_tokens'

export type ChannelAction =
  | { action: 'test'; id: string; version: number; model: string; confirm_usage: true; token_limit_field?: ChatLimitField }
  | { action: 'enable' | 'disable'; id: string; version: number }

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

// Copy only display fields. Secrets and destinations are write-only.
export function parseChannel(value: unknown): Channel | null {
  if (!record(value)) return null
  const { id, seat, provider, protocol, capacity, rpm, active, version, state, check } = value
  if (
    typeof id !== 'string' || !id || typeof seat !== 'string' || typeof provider !== 'string' ||
    typeof capacity !== 'number' || typeof rpm !== 'number' || typeof active !== 'number' ||
    typeof version !== 'number' || !Number.isSafeInteger(version) || version < 0 ||
    (protocol !== 'responses' && protocol !== 'chat_completions' && protocol !== 'anthropic' && protocol !== 'gemini') ||
    (state !== 'preconfigured' && state !== 'pending' && state !== 'verified' && state !== 'failed' && state !== 'enabled' && state !== 'disabled') ||
    !Array.isArray(value.models) || value.models.length === 0
  ) return null
  const models: ModelMapping[] = []
  for (const item of value.models) {
    if (!record(item) || typeof item.model !== 'string' || !item.model) return null
    models.push({
      model: item.model,
      upstream_model: typeof item.upstream_model === 'string' ? item.upstream_model : undefined,
    })
  }
  const channel: Channel = { id, seat, provider, protocol, capacity, rpm, active, models, version, state }
  if (record(check) && typeof check.model === 'string' && typeof check.at === 'string') {
    channel.check = { model: check.model, at: check.at, passed: check.passed === true }
  }
  return channel
}
