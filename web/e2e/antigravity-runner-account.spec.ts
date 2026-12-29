import { basename } from 'node:path'
import { expect, test } from '@playwright/test'

// Use the built console without a running gateway or any credentials.
test.beforeEach(async ({ page }) => {
  await page.route('**/*', route => route.abort())
  await page.route('**/admin/', route => route.fulfill({ path: 'dist/index.html' }))
  await page.route('**/admin/assets/*', route =>
    route.fulfill({ path: 'dist/assets/' + basename(new URL(route.request().url()).pathname) }))
  await page.route('**/admin/api/auth', route => route.fulfill({ json: { mode: 'token' } }))
  const base = {
    kind: 'runner', seat: 'demo', provider: 'antigravity', auth_mode: 'subscription',
    protocol: 'responses', model: 'gemini-4-hydrogen-low', online: true, healthy: true,
    account: { checked_at: Math.floor(Date.now() / 1000), login: 'verified', listed: true },
    last_seen: new Date().toISOString(),
  }
  await page.route('**/admin/api/status', route => route.fulfill({ json: {
    seats: [{ id: 'demo', capacity: 3, paused: true, paused_providers: ['antigravity'] }],
    workers: [
      {
        ...base, id: 'agy', models: [base.model, 'gemini-second'],
        account: { ...base.account, listed: undefined, model_listings: {
          [base.model]: true, 'gemini-second': false, 'foreign-model': true,
        } },
      },
      { ...base, id: 'implicit', auth_mode: undefined },
      { ...base, id: 'google', provider: 'gemini', model: 'flash' },
      { ...base, id: 'direct', kind: 'api', auth_mode: 'api_key', connection: 'direct' },
    ],
  } }))
  await page.route('**/admin/api/backends', route => route.fulfill({ status: 201 }))
})

for (const width of [1440, 390]) {
  test(`Antigravity CLI stays independent of Gemini and direct API routes at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 })
    await page.goto('/admin/#/accounts')
    await page.getByPlaceholder('运维令牌').fill('test-only')
    await page.getByRole('button', { name: '连接控制台' }).click()
    const list = page.getByRole('region', { name: '订阅实例' })
    await expect(list.getByRole('article')).toHaveCount(3)
    const agy = list.getByRole('article', { name: 'agy' })
    await expect(agy).toContainText('订阅暂停')
    await expect(agy.getByRole('region', { name: 'Antigravity CLI 账号' })).toContainText('已核验')
    await expect(agy).toContainText('订阅额度未知')
    await expect(agy.getByRole('listitem')).toHaveCount(2)
    await expect(agy).not.toContainText('foreign-model')
    await expect(agy.getByRole('listitem').filter({ hasText: 'gemini-second' })).toContainText('未列出 · 停派')
    const search = list.getByLabel('搜索订阅实例')
    await search.fill('gemini-second')
    await expect(list.getByRole('article')).toHaveCount(1)
    await search.clear()
    await expect(list.getByRole('article', { name: 'google' })).toContainText('空闲')
    const option = (name: string) => page.getByRole('option', { name, exact: true }).click()
    await page.getByLabel('筛选提供方').click()
    await option('Antigravity CLI')
    await expect(list.getByRole('article')).toHaveCount(2)
    await expect(list.getByRole('article', { name: 'implicit' })).toBeVisible()
    await expect(agy).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.getByRole('button', { name: '接入订阅' }).click()
    const dialog = page.getByRole('dialog')
    const provider = dialog.getByLabel('提供方')
    const auth = dialog.getByLabel('认证方式')
    await provider.click()
    await option('gemini')
    await auth.click()
    await option('API Key')
    await provider.click()
    await option('antigravity')
    await expect(auth).toBeDisabled()
    await expect(auth).toHaveText('订阅登录')
    await dialog.getByRole('radio', { name: 'API' }).click()
    await expect(provider).toHaveValue('')
    await expect(auth).toHaveCount(0)
    await dialog.getByRole('radio', { name: 'Runner' }).click()
    await expect(dialog.getByLabel('公开模型')).toHaveValue('')
    await dialog.getByLabel('公开模型').fill('custom-public-model')
    await dialog.getByLabel('后端 ID').fill('agy-new')
    await dialog.getByLabel('Runner Token').fill('x'.repeat(32))
    const submitted = page.waitForRequest('**/admin/api/backends')
    await dialog.getByRole('button', { name: '创建后端' }).click()
    expect((await submitted).postDataJSON()).toEqual({
      kind: 'runner', id: 'agy-new', seat: 'demo', provider: 'antigravity', auth_mode: 'subscription',
      protocol: 'responses', model: 'custom-public-model', connection: 'reverse', secret: 'x'.repeat(32),
    })
    await expect(dialog).toBeHidden()
  })

  test(`Register a subscription model set at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 })
    await page.goto('/admin/#/accounts')
    await page.getByPlaceholder('运维令牌').fill('test-only')
    await page.getByRole('button', { name: '连接控制台' }).click()
    await page.getByRole('button', { name: '接入订阅' }).click()
    const dialog = page.getByRole('dialog')
    const models = dialog.getByLabel('公开模型')
    const submit = dialog.getByRole('button', { name: '创建后端' })
    await dialog.getByLabel('后端 ID').fill('shared')
    await dialog.getByLabel('Runner Token').fill('x'.repeat(32))
    await models.fill('one,one')
    await submit.click()
    await expect(dialog.getByRole('alert')).toContainText('不能重复')
    await models.fill('one，two, remove')
    await dialog.getByRole('button', { name: '移除模型 remove' }).click()
    expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    const submitted = page.waitForRequest('**/admin/api/backends')
    await submit.click()
    const body = (await submitted).postDataJSON()
    expect(body.models).toEqual([{ model: 'one' }, { model: 'two' }])
    expect(body.auth_mode).toBe('subscription')
    expect(body).not.toHaveProperty('model')
    await expect(dialog).toBeHidden()
  })
}
