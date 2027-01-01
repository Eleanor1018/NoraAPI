import { formatCount, formatRate } from '@/lib/format'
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

const SELECTION_LABELS: Record<string, string> = {
  affinity: '延续会话',
  priority: '优先级更高',
  weight: '加权轮询',
  load: '负载均衡',
  quota: '余量保护',
  latency: '近期首字更快',
  handoff: '工具结果回传',
  only: '唯一可用实例',
}

const AFFINITY_MISS_LABELS: Record<string, string> = {
  busy: '原实例繁忙',
  offline: '原实例离线或冷却中',
  draining: '原实例排空中',
  limited: '原实例受限流',
  changed: '原绑定已变更',
  blocked: '原实例账号不可用',
  capability: '原实例不支持所需工具',
}

export function formatSelection(value: string): string {
  return Object.hasOwn(SELECTION_LABELS, value) ? SELECTION_LABELS[value] : '未知'
}

export function formatAffinityMiss(value: string): string {
  return Object.hasOwn(AFFINITY_MISS_LABELS, value) ? AFFINITY_MISS_LABELS[value] : '未知'
}

const REASON_LABELS: Record<string, string> = {
  // Metrics report the outcome itself when a record carries no reason.
  ...OUTCOME_LABELS,
  length: '达到长度上限',
  max_tokens: '达到 Token 上限',
  max_output_tokens: '达到输出 Token 上限',
  content_filter: '内容被过滤',
  safety: '安全策略拦截',
  recitation: '引用内容拦截',
  refusal: '模型拒绝回答',
  prohibited_content: '内容违规',
  prompt_blocked: '输入被拦截',
  blocklist: '命中拦截列表',
  spii: '涉及敏感个人信息',
  image_safety: '图片被安全策略拦截',
  language: '语言不受支持',
  no_image: '未生成图片',
  other: '其他原因',
  pause_turn: '本轮已暂停',
  finish_error: '生成出错',
  insufficient_system_resource: '上游资源不足',
  aborted: '生成中止',
  malformed_function_call: '函数调用格式错误',
  unexpected_tool_call: '意外的工具调用',
  too_many_tool_calls: '工具调用次数超限',
  event_too_large: '流式事件过大',
  body_too_large: '响应体过大',
  empty_body: '响应体为空',
  invalid_json: '响应格式错误',
  unsupported_protocol: '协议不受支持',
  unknown_status: '未知响应状态',
  unknown_finish_reason: '未知结束原因',
  upstream_invalid_request: '上游判定请求无效',
  missing_terminal: '缺少结束事件',
  response_failed: '上游响应失败',
  response_incomplete: '上游响应未完成',
  response_cancelled: '上游响应已取消',
  stream_error: '流式传输错误',
  queue_full: '队列已满',
  queue_timeout: '排队超时',
  rate_limited: '网关限流',
  upstream_rate_limited: '上游限流',
  client_tools_unsupported: '当前入口或实例不支持此工具请求',
  runner_tool_blocked: '实例已拦截工具调用',
  empty_output: '无正文或工具调用',
  upstream_error: '上游错误',
  account_unavailable: '账号不可用',
  seat_paused: '席位已暂停',
  no_healthy_backend: '无健康后端',
  key_revoked: '密钥已吊销',
  key_expired: '密钥已过期',
  project_paused: '项目已暂停',
  key_concurrency: '密钥并发已满',
  key_rate_limited: '密钥请求频率超限',
  invalid_request: '请求无效',
  model_unavailable: '模型不可用',
  model_denied: '上游拒绝模型访问',
  quota_exhausted: '额度已用尽',
  upstream_busy: '上游繁忙',
  upstream_unavailable: '上游不可用',
  client_disconnected: '客户端已断开',
  deadline_exceeded: '请求超时',
  tool_calls: '工具调用',
  function_call: '函数调用',
  tool_use: '使用工具',
  stop_sequence: '命中停止序列',
  stop: '正常停止',
  done: '输出结束',
  message_stop: '消息结束',
  end_turn: '本轮结束',
}

export function formatReason(reason: string): string {
  return REASON_LABELS[reason] ?? (reason || '—')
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

export function formatCacheHitRate(ratio?: number | null): string {
  return formatRate(ratio == null ? null : ratio * 100)
}

export function formatLatency(ms?: number | null): string {
  if (ms == null) return '—'
  return ms < 1000 ? `${ms}ms` : `${Number((ms / 1000).toFixed(2))}s`
}

const tpsFormatter = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })

export function formatTps(tps?: number | null): string {
  if (tps == null) return '—'
  return tps > 0 && tps < 0.1 ? '<0.1' : tpsFormatter.format(tps)
}

export function formatDuration(ms: number | null): string {
  if (ms === null) return '—'
  if (ms < 60_000) return formatLatency(ms)
  const seconds = Math.floor(ms / 1000)
  return `${Math.floor(seconds / 60)}m ${seconds % 60}s`
}

export function getSummaryTokens(summary: RequestSummary) {
  const reported = (known: number, value: number) => (known > 0 || value > 0 ? value : null)
  return {
    total: reported(summary.known_usage, summary.total_tokens),
    input: reported(summary.known_input, summary.input_tokens),
    output: reported(summary.known_output, summary.output_tokens),
    cached: reported(summary.known_cached, summary.cached_tokens),
  }
}

export function getAverageDuration(summary: RequestSummary): number | null {
  return summary.requests > 0 ? summary.avg_duration_ms : null
}
