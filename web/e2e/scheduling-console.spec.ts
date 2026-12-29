import { basename } from 'node:path'
import { expect, test, type Page } from '@playwright/test'

test.beforeEach(async ({ page }) => {
  await page.route('**/*', route => route.abort())
  await page.route('**/admin/', route => route.fulfill({ path: 'dist/index.html' }))
  await page.route('**/admin/assets/*', route =>
    route.fulfill({ path: 'dist/assets/' + basename(new URL(route.request().url()).pathname) }))
  await page.route('**/admin/api/auth', route => route.fulfill({ json: { mode: 'token' } }))
})

async function openConsole(page: Page, width: number, section: string) {
  await page.setViewportSize({ width, height: 850 })
  await page.goto('/admin/#/' + section)
  await page.getByPlaceholder('运维令牌').fill('offline')
  await page.getByRole('button', { name: '连接控制台' }).click()
}

for (const width of [390, 1440]) {
  test(`scheduling edits survive failed saves, keep API reserves off at ${width}px`, async ({ page }) => {
    const workers = [
      { id: 'runner-1', seat: 'dev', kind: 'runner', provider: 'codex', model: 'luna',
        auth_mode: 'subscription', healthy: true, scheduling: { priority: 8, weight: 3, reserve_percent: 10 } },
      { id: 'direct-1', seat: 'dev', kind: 'api', provider: 'openai', model: 'test', healthy: true },
    ]
    await page.route('**/admin/api/status', route => route.fulfill({ json: {
      seats: [{ id: 'dev', capacity: 2 }], workers,
    } }))
    const submissions: unknown[] = []
    await page.route('**/admin/api/workers/*/scheduling', route => {
      const req = route.request()
      expect(req.method()).toBe('PUT')
      expect(req.headers().authorization).toBe('Bearer offline')
      const worker = workers.find(w => req.url().endsWith('/' + w.id + '/scheduling'))!
      submissions.push([worker.id, req.postDataJSON()])
      if (submissions.length === 1) return route.fulfill({ status: 400 })
      worker.scheduling = req.postDataJSON()
      return route.fulfill({ status: 204 })
    })

    await openConsole(page, width, 'workers')
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const panel = page.getByRole('form', { name: '调度策略' })
    const open = async (id: string) => {
      await page.getByLabel('搜索工作实例').fill(id)
      await button(width === 390 ? '详情' : '查看 ' + id).click()
      await expect(panel).toBeVisible()
    }
    await open('runner-1')
    await expect(panel).toContainText('10%')
    await button('编辑调度策略').click()
    await expect(panel.getByLabel('权重')).toHaveValue('3')
    await panel.getByLabel('优先级').fill('1000')
    await panel.getByLabel('余量保护').fill('99')
    await panel.getByLabel('权重').fill('0')
    await button('保存').click()
    expect(submissions).toHaveLength(0)
    await panel.getByLabel('权重').fill('12')
    await button('保存').click()
    await expect(panel.getByRole('alert')).toContainText('请求参数无效')
    await expect(panel.getByLabel('权重')).toHaveValue('12')
    expect(await panel.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    if (process.env.SNAPSHOT_DIR) await page.screenshot({
      path: process.env.SNAPSHOT_DIR + '/scheduling-' + width + '.png', animations: 'disabled',
    })
    await button('保存').click()
    await expect(panel).toContainText('99%')
    expect(submissions[1]).toEqual(['runner-1', { priority: 1000, weight: 12, reserve_percent: 99 }])
    await page.keyboard.press('Escape')

    await open('direct-1')
    await button('编辑调度策略').click()
    await expect(panel.getByLabel('优先级')).toHaveValue('0')
    await expect(panel.getByLabel('权重')).toHaveValue('1')
    await expect(panel.getByLabel('余量保护')).toHaveCount(0)
    await panel.getByLabel('权重').fill('1000')
    await button('保存').click()
    await expect(panel).toContainText('1000')
    expect(submissions[2]).toEqual(['direct-1', { priority: 0, weight: 1000, reserve_percent: 0 }])
  })

  test(`dispatch reasons and old usage records at ${width}px`, async ({ page }) => {
    await page.route('**/admin/api/status', route => route.fulfill({ json: { workers: [] } }))
    const record = { status: 200, outcome: 'completed', seat: 'dev', backend: 'runner-2', model: 'demo' }
    const items = [
      { ...record, id: 'current', selection: 'weight', affinity: false, affinity_miss: 'busy' },
      { ...record, id: 'legacy' },
    ]
    await page.route('**/admin/api/requests?*', route =>
      route.fulfill({ json: { items, summary: { requests: 2 }, total: 2 } }))
    await openConsole(page, width, 'requests')
    const inspect = (i: number) => page.getByRole('button', {
      name: width === 390 ? '详情' : '查看请求 ' + items[i].id, exact: true,
    }).nth(width === 390 ? i : 0).click()
    const detail = page.getByRole('dialog')
    await inspect(0)
    await expect(detail).toContainText('加权轮询')
    await expect(detail).toContainText('原实例繁忙')
    expect(await detail.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.keyboard.press('Escape')
    await inspect(1)
    await expect(detail).toContainText('legacy')
    await expect(detail).not.toContainText(/选中原因|会话亲和|亲和未命中原因/)
  })
}
