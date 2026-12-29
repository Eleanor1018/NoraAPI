import { expect, test, type Page } from '@playwright/test'
import { formatRate } from '../src/lib/format'
import { formatReason } from '../src/lib/request-format'

const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Requires the loopback demo')

const endpoint = '/admin/api/metrics'
async function connect(page: Page) {
  await page.goto('/admin/')
  await page.getByPlaceholder('运维令牌').fill(token!)
  await page.getByRole('button', { name: '连接控制台' }).click()
}

function picker(page: Page) {
  return page.getByRole('button', { name: '统计时段' })
}

async function selectWindow(page: Page, label: string) {
  await picker(page).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: '近 ' + label }).click()
  await dialog.getByRole('button', { name: '确定' }).click()
  await expect(dialog).toBeHidden()
}

for (const width of [1440, 768, 390, 320]) {
  test(`dashboard and operations at ${width}px`, async ({ page, request }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    const auth = { headers: { Authorization: `Bearer ${token}` } }
    const key = await request.post('/admin/api/keys', {
      ...auth,
      data: { seat: 'demo-seat', name: 'metrics-test' },
    })
    expect(key.status()).toBe(201)
    const client = await key.json()
    try {
      const headers = { Authorization: `Bearer ${client.key}` }
      const status = await (await request.get('/admin/api/status', auth)).json()
      if (status.pending?.some((item: { id: string }) => item.id === 'demo-api')) {
        expect((await request.post('/admin/api/workers/demo-api/activate', auth)).status()).toBe(204)
      }
      const ok = await request.post('/v1/chat/completions', {
        headers,
        data: { model: 'demo-chat', messages: [{ role: 'user', content: 'private-metrics-input' }] },
      })
      expect(ok.status()).toBe(200)
      const denied = await request.post('/v1/responses', {
        headers,
        data: { model: 'unknown', input: 'private-metrics-input' },
      })
      expect(denied.status()).toBe(404)
    } finally {
      await request.delete(`/admin/api/keys/${client.id}`, auth)
    }
    await page.setViewportSize({ width, height: 920 })
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const snapshot = async (name: string) => {
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
      if (process.env.SNAPSHOT_DIR)
        await page.screenshot({
          path: `${process.env.SNAPSHOT_DIR}/${name}-${width}.png`,
          fullPage: true,
          animations: 'disabled',
        })
    }
    // Deliberately skew the browser's wall clock beyond the selected window.
    await page.clock.setFixedTime(new Date(Date.now() + 60 * 60_000))
    const first = page.waitForResponse('**/admin/api/metrics?window=1h')
    await connect(page)
    const data = await (await first).json()
    expect(data.summary.known_usage).toBeGreaterThan(0)
    expect(data.summary.rejected).toBeGreaterThan(0)
    expect(data.summary).toEqual(
      (await (await request.get('/admin/api/requests?window=1h&limit=1', auth)).json()).summary,
    )
    await expect(page.getByText('demo-chat', { exact: true })).toBeVisible()
    await expect(
      page.getByRole('group', { name: '用量趋势' }).locator('svg.recharts-surface').first(),
    ).toBeVisible()
    await snapshot('overview')
    await button('Token').click()
    await expect(page.getByText('已上报 Token')).toBeVisible()
    for (const [label, range] of [
      ['24 小时', '24h'],
      ['15 分钟', '15m'],
    ]) {
      const ready = page.waitForResponse(`**${endpoint}?window=${range}`)
      await selectWindow(page, label)
      expect((await ready).ok()).toBe(true)
      await expect(picker(page)).toContainText('近 ' + label)
    }
    if (width < 768) await button('切换侧栏').click()
    await button('运维监控').click()
    await expect(page).toHaveURL(/#\/operations$/)
    await expect(page.getByRole('table', { name: '延迟分布' })).toContainText('P99')
    await expect(page.getByText('模型不可用', { exact: true })).toBeVisible()
    await expect(picker(page)).toContainText('近 15 分钟')
    await expect(
      page.getByRole('group', { name: 'P95 延迟趋势' }).locator('svg.recharts-surface').first(),
    ).toBeVisible()
    const title = page.getByRole('heading', { level: 1, name: '运维监控' })
    await expect(title).toBeInViewport()
    expect(await title.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    await snapshot('operations')
    await page.getByRole('button', { name: /demo-codex-0/ }).click()
    await expect(page.getByRole('heading', { name: '实例详情' })).toBeVisible()
    await page.keyboard.press('Escape')
    const log = page.waitForResponse('**/admin/api/requests?*')
    await button('查看日志').click()
    const response = await log
    const params = new URL(response.url()).searchParams
    expect(params.get('window')).toBe('15m')
    expect(params.has('since') || params.has('until')).toBe(false)
    expect((await response.json()).summary.requests).toBeGreaterThan(0)
    await expect(page.getByRole('button', { name: '时间筛选' })).toContainText('近 15 分钟')
    await expect(page.locator('body')).not.toContainText('private-metrics-input')
    expect(errors).toEqual([])
  })
}

test('unavailable snapshots retry without inventing values or crossing windows', async ({ page }) => {
  let fail = true
  await page.route('**/admin/api/metrics?*', async (route) => {
    if (fail) return route.fulfill({ status: 200, json: { summary: { requests: 1000 } } })
    const res = await route.fetch()
    await route.fulfill({ response: res, json: { ...(await res.json()), limited: true, dropped: 7 } })
  })
  await connect(page)
  await expect(page.getByRole('alert')).toContainText('统计加载失败')
  await expect(page.getByText('1,000', { exact: true })).toHaveCount(0)
  fail = false
  await page.getByRole('button', { name: '重试' }).click()
  await expect(page.getByText(/7 条记录未保存/)).toBeVisible()
  await expect(page.getByText(/最近 4,096 条/)).toBeVisible()
  fail = true
  await selectWindow(page, '24 小时')
  await expect(page.getByRole('alert')).toContainText('统计加载失败')
  await expect(page.getByText(/7 条记录未保存/)).toHaveCount(0)
})

test('expired metrics session returns to sign-in', async ({ page }) => {
  await page.route('**/admin/api/metrics?*', (route) => route.fulfill({ status: 401 }))
  await connect(page)
  await expect(page.getByText('登录已过期')).toBeVisible()
  await expect(page.getByPlaceholder('运维令牌')).toHaveValue('')
  await expect(page.getByLabel('网关概览')).toHaveCount(0)
})

test('a 401 with a stalled body signs out immediately and preserves the operations route', async ({ page }) => {
  await connect(page)
  await page.getByRole('button', { name: '运维监控', exact: true }).click()
  await expect(page.getByText('RPM', { exact: false })).toBeVisible()
  await page.evaluate(() => {
    // Headers arrive, then the proxy never finishes its error page.
    const original = window.fetch
    window.fetch = async (input, init) => {
      if (!String(input).startsWith('/admin/api/metrics?')) return original(input, init)
      window.fetch = original
      return new Response(new ReadableStream(), { status: 401 })
    }
  })
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  await expect(page.getByText('登录已过期')).toBeVisible()
  await expect(page.getByRole('table', { name: '延迟分布' })).toHaveCount(0)
  const input = page.getByPlaceholder('运维令牌')
  await expect(input).toHaveValue('')
  await input.fill(token!)
  await page.getByRole('button', { name: '连接控制台' }).click()
  await expect(page).toHaveURL(/#\/operations$/)
  await expect(page.getByText('RPM', { exact: false })).toBeVisible()
})

async function connectWithMetrics(page: Page, requests: (range: string) => number | null) {
  await page.route(`**${endpoint}?window=*`, async (route) => {
    const count = requests(new URL(route.request().url()).searchParams.get('window')!)
    if (count === null) return route.fulfill({ status: 503 })
    const response = await route.fetch()
    const json = await response.json()
    json.summary.requests = count
    await route.fulfill({ response, json })
  })
  await connect(page)
  await expect(page.getByRole('combobox', { name: '自动刷新间隔' })).toHaveCount(0)
  await expect(page.getByText(/^(刚刚更新|运行 \d)/)).toHaveCount(0)
  await expect(page.getByText('11,111', { exact: true })).toBeVisible()
}

test('failed manual refresh keeps the snapshot until retry succeeds', async ({ page }) => {
  let count: number | null = 11111
  await connectWithMetrics(page, () => count)
  count = null
  await page.getByRole('button', { name: '刷新', exact: true }).click()
  const warning = page.getByRole('alert').filter({ hasText: '统计未更新' })
  await expect(warning).toBeVisible()
  await expect(page.getByText('11,111', { exact: true })).toBeVisible()

  count = 22222
  await warning.getByRole('button', { name: '重试' }).click()
  await expect(page.getByText('22,222', { exact: true })).toBeVisible()
  await expect(warning).toHaveCount(0)
  await expect(page.getByText('11,111', { exact: true })).toHaveCount(0)
})

test('switching windows hides the previous snapshot and ignores late results', async ({ page }) => {
  await connectWithMetrics(page, (range) => range === '1h' ? 11111 : range === '24h' ? 24242 : 15151)
  // Pause after reading the body so aborting fetch cannot prevent this late result.
  const gate = await page.evaluateHandle((path) => {
    const started = Promise.withResolvers<void>()
    const held = Promise.withResolvers<void>()
    const read = Response.prototype.json
    Response.prototype.json = async function () {
      const data = await read.call(this)
      if (this.url.endsWith(path)) {
        Response.prototype.json = read
        started.resolve()
        await held.promise
      }
      return data
    }
    return { started: started.promise, release: held.resolve }
  }, `${endpoint}?window=24h`)
  await selectWindow(page, '24 小时')
  await gate.evaluate((g) => g.started)
  await expect(page.getByText('11,111', { exact: true })).toHaveCount(0)

  await selectWindow(page, '15 分钟')
  const current = page.getByText('15,151', { exact: true })
  await expect(current).toBeVisible()
  await gate.evaluate((g) => {
    g.release()
    return new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())))
  })
  await expect(picker(page)).toContainText('近 15 分钟')
  await expect(current).toBeVisible()
  await expect(page.getByText('24,242', { exact: true })).toHaveCount(0)
})

test('legacy summaries do not infer performance from unpaired token counts or averages', async ({ page }) => {
  await page.route(`**${endpoint}?*`, async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    const summary = json.summary
    for (const key of ['cache_hit_ratio', 'cache_samples', 'first_p50_ms', 'first_p95_ms', 'output_tps', 'tps_samples']) {
      delete summary[key]
    }
    Object.assign(summary, { requests: 2, completed: 2, input_tokens: 890, cached_tokens: 450, avg_first_ms: 135 })
    await route.fulfill({ response, json })
  })
  await connect(page)
  await expect(page.getByText('已完成 2', { exact: true })).toBeVisible()
  const stats = page.getByRole('group', { name: '请求性能' })
  await expect(stats.getByRole('button')).toContainText(['—', '—', '—', '—'])
  await expect(page.getByRole('alert')).toHaveCount(0)
})

for (const width of [1440, 320]) {
  test.describe(`performance at ${width}px`, () => {
    test.use({ viewport: { width, height: 920 }, hasTouch: width === 320 })

    test('uses the full filtered summary and distinguishes a model with no cache hits', async ({ page }) => {
      const overall = {
        requests: 80, cache_hit_ratio: 0.624, cache_samples: 71,
        first_p50_ms: 650, first_p95_ms: 1250, output_tps: 53.78, tps_samples: 63,
      }
      const filtered = {
        model: 'luna-test', requests: 29, cache_hit_ratio: 0, cache_samples: 25,
        first_p50_ms: 0, first_p95_ms: 939, output_tps: 27.21, tps_samples: 23,
      }
      await page.route(/\/admin\/api\/(metrics|requests)\?/, async (route) => {
        const response = await route.fetch()
        const json = await response.json()
        const model = new URL(route.request().url()).searchParams.get('model')
        Object.assign(json.summary, model === filtered.model ? filtered : overall)
        json.by_model = [{ ...json.summary, ...filtered }]
        if (json.first) json.first = { samples: 73, p50_ms: 650, p95_ms: 1250, p99_ms: 3000 }
        else json.total = json.summary.requests
        await route.fulfill({ response, json })
      })
      const stats = page.getByRole('group', { name: '请求性能' })
      const verify = async (values: string[]) => {
        await expect(stats.getByRole('button')).toContainText(values)
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
      }
      const hint = async (label: string, text: string) => {
        const trigger = stats.getByRole('button', { name: new RegExp(label) })
        if (width === 320) await trigger.tap()
        else await trigger.hover()
        await expect(page.getByRole('tooltip')).toContainText(text)
        await page.keyboard.press('Escape')
        await expect(page.getByRole('tooltip')).toBeHidden()
      }
      const totals = ['62.4%', '650ms', '1.25s', '53.8']
      await connect(page)
      await verify(totals)
      await hint('缓存命中率', '71 个样本')
      await hint('首字 P95', '73 个样本')
      if (width === 320) await page.getByRole('button', { name: '切换侧栏' }).click()
      await page.getByRole('button', { name: '运维监控', exact: true }).click()
      // First-token percentiles live in the latency table on this page.
      await expect(stats.getByRole('button')).toHaveCount(3)
      await verify(['62.4%', '53.8', '会话亲和'])
      await hint('输出 TPS', '63 个样本，估算')
      await page.getByRole('button', { name: '查看日志' }).click()
      await verify(totals)
      await page.getByRole('button', { name: '按模型汇总' }).click()
      const model = page.getByRole('button', { name: filtered.model, exact: true })
      const row = page.getByRole(width === 320 ? 'article' : 'row', { name: /luna-test/ })
      await expect(row).toContainText('27.2')
      await expect(row).toContainText('939ms')
      if (process.env.SNAPSHOT_DIR) await page.screenshot({
        path: `${process.env.SNAPSHOT_DIR}/performance-${width}.png`, fullPage: true, animations: 'disabled',
      })
      await model.click()
      await verify(['0%', '0ms', '939ms', '27.2'])
      await hint('输出 TPS', '23 个样本，估算')
    })
  })
}

test('rounded proportions cannot claim a perfect or empty result', () => {
  expect(formatRate(null)).toBe('—')
  expect(formatRate(0)).toBe('0%')
  expect(formatRate(100)).toBe('100%')
  expect(formatRate(4095 / 4096 * 100)).toBe('>99.9%')
  expect(formatRate(1 / 4096 * 100)).toBe('<0.1%')
  expect(formatRate(99.9)).toBe('99.9%')
  expect(formatRate(0.1)).toBe('0.1%')
  expect(formatRate(58.43)).toBe('58.4%')
})

test('a missing dashboard bundle leaves the console navigation and session intact', async ({ page }) => {
  let blocked = false
  await page.route('**/assets/Dashboard-*.js', (route) => {
    blocked = true
    return route.fulfill({ status: 404 })
  })
  await page.goto('/admin/#/requests')
  await page.getByPlaceholder('运维令牌').fill(token!)
  await page.getByRole('button', { name: '连接控制台' }).click()
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  await button('概览').click()
  const error = page.getByRole('alert')
  await expect(error).toBeVisible()
  expect(blocked).toBe(true)
  await expect(error.getByRole('button')).toBeVisible()
  await button('使用日志').click()
  await expect(page.getByRole('button', { name: '时间筛选' })).toBeVisible()
  await expect(page.getByPlaceholder('运维令牌')).toHaveCount(0)
  await page.unroute('**/assets/Dashboard-*.js')
  await button('运维监控').click()
  await error.getByRole('button').click()
  await expect(page.getByPlaceholder('运维令牌')).toBeVisible()
  await page.getByPlaceholder('运维令牌').fill(token!)
  await button('连接控制台').click()
  await expect(page.getByRole('table', { name: '延迟分布' })).toBeVisible()
})

test('operations and logs translate finish reasons and distinguish who rejected a request', () => {
  for (const reason of [
    'length', 'max_tokens', 'max_output_tokens', 'content_filter', 'prompt_blocked',
    'malformed_function_call', 'pause_turn', 'invalid_json', 'unknown_finish_reason',
  ]) {
    expect(formatReason(reason)).toMatch(/[一-鿿]/)
  }
  expect(formatReason('upstream_invalid_request')).toContain('上游')
  expect(formatReason('invalid_request')).toBe('请求无效')
  expect(formatReason('future_reason')).toBe('future_reason')
})

test('rejections do not draw a zero-latency chart and throughput stays independent', async ({ page }) => {
  await page.route(`**${endpoint}?*`, async (route) => {
    const response = await route.fetch()
    const json = await response.json()
    Object.assign(json.summary, { requests: 1, rejected: 1, completed: 0, failed: 0, incomplete: 0, cancelled: 0 })
    json.duration = json.first = json.queue = { samples: 0, p50_ms: null, p95_ms: null, p99_ms: null }
    json.reasons = [{ reason: 'queue_full', count: 1 }]
    json.dispatched = json.affinity_hits = 0
    // Sixty longer streams began before this view and just ended.
    Object.assign(json.last_minute, { requests: 60, known_usage: 60, total_tokens: 6000 })
    await route.fulfill({ response, json })
  })
  await connect(page)
  await page.getByRole('button', { name: '运维监控', exact: true }).click()
  const trend = page.getByRole('group', { name: 'P95 延迟趋势' })
  await expect(trend).toContainText('无延迟样本')
  await expect(trend.locator('svg.recharts-surface')).toHaveCount(0)
  await expect(page.getByText('队列已满', { exact: true })).toBeVisible()
  await expect(page.getByText('60 RPM', { exact: true })).toBeVisible()
  await expect(page.getByText('6,000 TPM', { exact: true })).toBeVisible()
})

test('a stalled write releases the mutation lock and a subsequent 401 ends the session', async ({ page }) => {
  await connect(page)
  await page.getByRole('button', { name: /^工作实例/ }).first().click()
  await page.getByLabel('搜索工作实例').fill('demo-codex-0')
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  await button('排空 demo-codex-0').click()

  await page.evaluate(() => {
    const original = window.fetch
    let attempt = 0
    window.fetch = async (input, init) => {
      if (!String(input).endsWith('/drain')) return original(input, init)
      const signal = init!.signal!
      const body = new ReadableStream({
        start(controller) {
          signal.addEventListener('abort', () => controller.error(signal.reason), { once: true })
        },
      })
      return new Response(body, { status: ++attempt === 1 ? 502 : 401 })
    }
  })
  await button('确认排空').click()
  await expect(page.getByRole('alert')).toContainText('连接超时', { timeout: 17_000 })
  await button('确认排空').click()
  await expect(page.getByText('登录已过期')).toBeVisible()
  await expect(page.getByPlaceholder('运维令牌')).toHaveValue('')
})

test('a stale console entry chunk offers a manual refresh after sign-in', async ({ page }) => {
  const chunk = '**/assets/ConsoleShell-*.js'
  await page.route(chunk, (route) => route.fulfill({ status: 404 }))
  await connect(page)
  const failure = page.getByRole('alert')
  await expect(failure).toContainText('控制台加载失败')
  await page.unroute(chunk)
  await failure.getByRole('button', { name: '刷新页面' }).click()
  const input = page.getByPlaceholder('运维令牌')
  await expect(input).toHaveValue('')
  await input.fill(token!)
  await page.getByRole('button', { name: '连接控制台' }).click()
  await expect(page.getByLabel('网关概览')).toBeVisible()
})

test.describe('custom dashboard range', () => {
  test.use({ timezoneId: 'Asia/Shanghai', locale: 'zh-CN' })
  for (const width of [1440, 320]) {
    test(`custom interval survives refresh and drill-down at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 320 ? 650 : 900 })
      await connect(page)
      await expect(page.getByText('每 2 分钟')).toBeVisible()
      const dialog = page.getByRole('dialog')
      const confirm = dialog.getByRole('button', { name: '确定' })
      const start = dialog.getByLabel('开始时间', { exact: true })
      const end = dialog.getByLabel('结束时间', { exact: true })
      const snapshot = async (name: string) => {
        expect(await dialog.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0)
        if (process.env.SNAPSHOT_DIR) {
          await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/${name}-${width}.png`, animations: 'disabled' })
        }
      }
      await picker(page).click()
      await expect(dialog.getByRole('grid')).toBeVisible()
      await snapshot('time')
      await dialog.getByLabel('选择年份').selectOption('2025')
      await dialog.getByLabel('选择月份').selectOption('1')
      await dialog.locator('[data-day="2025-02-28"] button').click()
      await start.fill('22:13')
      await end.fill('01:43')
      await expect(confirm).toBeDisabled()
      await expect(dialog.getByRole('alert')).toHaveText('结束时间须晚于开始时间')
      await dialog.getByRole('button', { name: '前往下个月' }).click()
      await dialog.locator('[data-day="2025-03-01"] button').click()
      await expect(confirm).toBeEnabled()
      await snapshot('period')
      const checkRange = async (path: string, click: () => Promise<void>) => {
        const response = page.waitForResponse('**/admin/api/' + path + '?*since=*')
        await click()
        const result = await response
        const params = new URL(result.url()).searchParams
        expect(params.has('window')).toBe(false)
        expect(params.get('since')).toBe('2025-02-28T14:13:00.000Z')
        expect(params.get('until')).toBe('2025-02-28T17:43:00.000Z')
        expect(result.ok()).toBe(true)
      }
      await checkRange('metrics', () => confirm.click())
      await expect(picker(page)).toContainText('02-28 22:13 – 03-01 01:43')
      await expect(page.getByText('每 7 分钟')).toBeVisible()
      await picker(page).click()
      await expect(start).toHaveValue('22:13')
      await end.fill('02:00')
      await dialog.getByRole('button', { name: '取消' }).click()
      await expect(picker(page)).toContainText('01:43')
      await checkRange('metrics', () => page.getByRole('button', { name: '刷新', exact: true }).click())
      if (width < 768) await page.getByRole('button', { name: '切换侧栏' }).click()
      await page.getByRole('button', { name: '运维监控', exact: true }).click()
      await expect(page.getByText('结束前 60 秒')).toBeVisible()
      await checkRange('requests', () => page.getByRole('button', { name: '查看日志' }).click())
      const logPicker = page.getByRole('button', { name: '时间筛选' })
      await expect(logPicker).toContainText('02-28 22:13 – 03-01 01:43')
      await expect(page.locator('input[type="datetime-local"]')).toHaveCount(0)
      await logPicker.click()
      await expect(dialog.getByRole('button', { name: /^开始/ })).toContainText('2025-02-28')
      await expect(dialog.getByRole('button', { name: /^结束/ })).toContainText('2025-03-01')
      await expect(start).toHaveValue('22:13')
      await expect(end).toHaveValue('01:43')
    })

    test(`log picker preserves other filters and supports open bounds at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 320 ? 650 : 900 })
      // Assert the entire query so stale window or date parameters cannot go unnoticed.
      let query: Record<string, string> | undefined
      page.on('response', (response) => {
        const url = new URL(response.url())
        if (url.pathname === '/admin/api/requests' && response.ok()) query = Object.fromEntries(url.searchParams)
      })
      const pagination = { limit: '25', offset: '0' }
      const filtered = { ...pagination, request_id: 'date-filter' }
      const logPicker = page.getByRole('button', { name: '时间筛选' })
      const dialog = page.getByRole('dialog')
      const button = (name: string) => dialog.getByRole('button', { name, exact: true })
      const apply = async (params: Record<string, string>) => {
        await button('确定').click()
        await expect(dialog).toBeHidden()
        await expect.poll(() => query).toEqual({ ...filtered, ...params })
      }
      const snapshot = async (name: string) => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
        if (process.env.SNAPSHOT_DIR)
          await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/logs-${name}-${width}.png`, animations: 'disabled' })
      }

      await connect(page)
      if (width < 768) await page.getByRole('button', { name: '切换侧栏' }).click()
      await page.getByRole('button', { name: '使用日志', exact: true }).click()
      await expect(logPicker).toContainText('全部时间')
      await page.getByLabel('请求 ID 筛选').fill(filtered.request_id)
      await expect.poll(() => query).toEqual(filtered)
      await logPicker.click()
      await button('近 7 天').click()
      await apply({ window: '7d' })
      await logPicker.click()
      await button('全部时间').click()
      await button('取消').click()
      await expect(logPicker).toContainText('近 7 天')

      await logPicker.click()
      await dialog.getByLabel('选择年份').selectOption('2025')
      await dialog.getByLabel('选择月份').selectOption('2')
      await dialog.locator('[data-day="2025-03-10"] button').click()
      await dialog.locator('[data-day="2025-03-12"] button').click()
      await dialog.getByLabel('开始时间', { exact: true }).fill('09:13')
      await dialog.getByLabel('结束时间', { exact: true }).fill('10:45')
      expect(await dialog.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0)
      await snapshot('picker')
      const since = '2025-03-10T01:13:00.000Z'
      const until = '2025-03-12T02:45:00.000Z'
      await apply({ since, until })
      await snapshot('range')

      await logPicker.click()
      await button(width === 320 ? '清除开始时间' : '清除结束时间').click()
      await apply(width === 320 ? { until } : { since })
      await logPicker.click()
      await button('全部时间').click()
      await apply({})
      await expect(logPicker).toContainText('全部时间')

      // An initially unbounded query must not silently add a second timestamp.
      await logPicker.click()
      await expect(dialog.getByLabel('结束时间', { exact: true })).toHaveValue('')
      await dialog.getByLabel('选择年份').selectOption('2025')
      await dialog.getByLabel('选择月份').selectOption('2')
      await dialog.locator('[data-day="2025-03-10"] button').click()
      await apply({ since: '2025-03-09T16:00:00.000Z' })
      await page.getByRole('button', { name: '重置' }).click()
      await expect(logPicker).toContainText('全部时间')
      await expect.poll(() => query).toEqual(pagination)
      await expect(page.getByLabel('请求 ID 筛选')).toHaveValue('')
    })
  }
})

test.describe('local wall-clock selection', () => {
  test.use({ timezoneId: 'America/New_York' })
  test('rejects missing DST minutes and partitions an exact day into hours', async ({ page }) => {
    await connect(page)
    await picker(page).click()
    const dialog = page.getByRole('dialog')
    const confirm = dialog.getByRole('button', { name: '确定' })
    await dialog.getByLabel('选择年份').selectOption('2025')
    await dialog.getByLabel('选择月份').selectOption('2')
    await dialog.locator('[data-day="2025-03-09"] button').click()
    await dialog.getByLabel('开始时间', { exact: true }).fill('02:15')
    await dialog.getByLabel('结束时间', { exact: true }).fill('03:15')
    await expect(dialog.getByRole('alert')).toHaveText('请选择有效时间')
    await expect(confirm).toBeDisabled()
    await dialog.getByLabel('开始时间', { exact: true }).fill('03:15')
    await expect(confirm).toBeDisabled()
    await dialog.getByRole('button', { name: /^结束/ }).click()
    await dialog.locator('[data-day="2025-03-10"] button').click()
    const response = page.waitForResponse('**/admin/api/metrics?since=*')
    await confirm.click()
    const result = await (await response).json()
    expect(result.buckets).toHaveLength(24)
    await expect(page.getByText('每 1 小时')).toBeVisible()
    await selectWindow(page, '15 分钟')
    await expect(page.getByText('每 30 秒')).toBeVisible()
  })
})
