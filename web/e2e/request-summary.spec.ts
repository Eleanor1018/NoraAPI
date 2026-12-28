import { expect, test } from '@playwright/test'
import { formatCacheHitRate, formatLatency, formatTps } from '../src/lib/request-format'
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
