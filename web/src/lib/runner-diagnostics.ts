import { isRecord } from './api'
import { formatDuration } from './request-format'

const modes = { new: '新建', continue: '续聊', tool: '工具回传' }
const fallbacks = {
  no_scope: '无会话标识', no_checkpoint: '无检查点', history: '历史变更',
  tool_mismatch: '工具不匹配', disabled: '未启用复用',
}
const decisions = {
  text: '文本检查点', tool_wait: '等待工具回传', reasoning: '推理未闭合',
  compaction: '历史压缩', intermediate: '中间消息', unknown: '未知事件',
  tool_kind: '工具类型不兼容', tool_missing: '缺少工具', tool_identity: '工具不匹配',
  tool_id: '调用 ID 不匹配', tool_args: '参数不匹配', multiple: '多条消息',
  incomplete: '未完成', tool_rejected: '工具被拒', process_limit: '进程轮换', untracked: '未跟踪',
}
const events = { message: '消息', reasoning: '推理', tool: '工具' }
const emptyCauses = {
  no_message: '无助手消息', empty_message: '最终消息为空',
  final_without_delta: '仅有结束消息', ambiguous: '未能确认最终消息',
}

function label(labels: Record<string, string>, code: unknown) {
  return typeof code === 'string' && Object.hasOwn(labels, code) ? labels[code] : undefined
}

function elapsed(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
}

function formatOffset(us: number) {
  return us < 1000 ? us + 'μs' : formatDuration(Number((us / 1000).toFixed(2)))
}

export type DiagnosticRows = [string, string][]

// Only display known categories. Timing offsets are nested in CLI wait time.
export function runnerDiagnostics(record: Record<string, unknown>): DiagnosticRows {
  const rows: DiagnosticRows = []
  if (elapsed(record.dispatch_ms)) rows.push(['接入至派发', formatDuration(record.dispatch_ms)])
  const cause = label(emptyCauses, record.empty_cause)
  if (cause) rows.push(['空回复原因', cause])

  const p = record.runner_path
  if (!isRecord(p)) return rows
  const mode = label(modes, p.mode)
  const fallback = label(fallbacks, p.fallback)
  const decision = label(decisions, p.decision)
  const event = label(events, p.first_event)
  if (typeof p.process_reused === 'boolean') rows.push(['CLI 进程', p.process_reused ? '已复用' : '新建'])
  if (mode) rows.push(['线程', mode])
  if (fallback) rows.push(['重建原因', fallback])
  if (decision) rows.push(['续接判定', decision])
  if (p.final_only === true) rows.push(['正文来源', '完整结束消息'])
  if (elapsed(p.first_ms)) rows.push(['Runner 首输出', formatDuration(p.first_ms)])
  if (elapsed(p.startup_ms)) rows.push(['进程准备', formatDuration(p.startup_ms)])
  if (elapsed(p.verify_ms)) rows.push(['身份核验', formatDuration(p.verify_ms)])
  if (elapsed(p.prepare_ms)) rows.push(['线程准备', formatDuration(p.prepare_ms)])
  if (elapsed(p.wait_ms)) {
    rows.push(['CLI 等待', formatDuration(p.wait_ms)])
    if (elapsed(p.start_ack_us) && p.start_ack_us > 0 && p.mode !== 'tool') {
      rows.push(['等待至启动确认', formatOffset(p.start_ack_us)])
    }
    if (event && elapsed(p.first_event_us) && p.first_event_us > 0) {
      rows.push([`等待至首事件（${event}）`, formatOffset(p.first_event_us)])
    }
  }
  return rows
}
