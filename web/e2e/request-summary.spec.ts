import { expect, test } from '@playwright/test'
import { formatCacheHitRate, formatLatency, formatTps } from '../src/lib/request-format'
import { runnerDiagnostics } from '../src/lib/runner-diagnostics'
import { parseSummary } from '../src/lib/requests'

test('missing or invalid measurements remain distinct from zero', () => {
  for (const raw of [
    {},
    { cache_hit_ratio: null, first_p50_ms: null, first_p95_ms: null, output_tps: null },
    { cache_hit_ratio: 1.1, first_p50_ms: -1, first_p95_ms: '500', output_tps: Infinity },
  ]) {
    const summary = parseSummary(raw)
    expect(formatCacheHitRate(summary.cache_hit_ratio)).toBe('—')
    expect(formatLatency(summary.first_p50_ms)).toBe('—')
    expect(formatLatency(summary.first_p95_ms)).toBe('—')
    expect(formatTps(summary.output_tps)).toBe('—')
    expect(summary.cache_samples).toBeNull()
    expect(summary.tps_samples).toBeNull()
  }
  const zero = parseSummary({ cache_hit_ratio: 0, cache_samples: 7, first_p50_ms: 0, tps_samples: 0 })
  expect(formatCacheHitRate(zero.cache_hit_ratio)).toBe('0%')
  expect(zero.cache_samples).toBe(7)
  expect(formatLatency(zero.first_p50_ms)).toBe('0ms')
  expect(zero.tps_samples).toBe(0)
})

test('preserves fractional cache and streaming rates and uses compact latency units', () => {
  const raw = {
    cache_hit_ratio: 0.657,
    cache_samples: 60,
    first_p50_ms: 123,
    first_p95_ms: 1320,
    output_tps: 34.56,
    tps_samples: 8,
  }
  expect(parseSummary(raw)).toMatchObject(raw)
  expect(formatCacheHitRate(raw.cache_hit_ratio)).toBe('65.7%')
  expect(formatCacheHitRate(1)).toBe('100%')
  expect(formatCacheHitRate(0.0001)).toBe('<0.1%')
  expect(formatLatency(raw.first_p50_ms)).toBe('123ms')
  expect(formatLatency(raw.first_p95_ms)).toBe('1.32s')
  expect(formatTps(raw.output_tps)).toBe('34.6')
  expect(formatTps(0.02)).toBe('<0.1')
})

test('Runner diagnostics preserve observed zeros and drop absent or unsafe details', () => {
  expect(runnerDiagnostics({})).toEqual([])
  expect(runnerDiagnostics({
    dispatch_ms: null, empty_cause: 'untrusted detail',
    runner_path: { wait_ms: -1, startup_ms: null, first_ms: '300', mode: 'constructor', decision: 'private' },
  })).toEqual([])
  expect(runnerDiagnostics({ dispatch_ms: 1, empty_cause: 'empty_message' }))
    .toEqual([['接入至派发', '1ms'], ['空回复原因', '最终消息为空']])
  expect(runnerDiagnostics({ runner_path: {
    process_reused: true, mode: 'tool', decision: 'text', startup_ms: 0, wait_ms: 1800,
    first_event: 'message', first_event_us: 756900, start_ack_us: 1000,
  } })).toEqual([
    ['CLI 进程', '已复用'], ['线程', '工具回传'], ['续接判定', '文本检查点'],
    ['进程准备', '0ms'], ['CLI 等待', '1.8s'], ['等待至首事件（消息）', '756.9ms'],
  ])
})
