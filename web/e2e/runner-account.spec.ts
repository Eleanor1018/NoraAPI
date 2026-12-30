import { expect, test } from '@playwright/test'

const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Requires the isolated demo gateway')

for (const width of [1440, 390]) {
  test(`Codex eligibility and quota windows at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 })
    await page.route('**/admin/api/status', async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      const now = Math.floor(Date.now() / 1000)
      data.workers = [
        {
          login: 'verified',
          checked_at: now,
          allowed: false,
          limited: true,
          listed: true,
          primary: { used_percent: 0, minutes: 300, resets_at: now + 100 },
          secondary: { used_percent: 92, minutes: 10080 },
        },
        { login: 'login_required', checked_at: now - 360 },
        { login: 'unconfirmed', checked_at: now, primary: { used_percent: -1 } },
      ].map((account, i) => ({
        kind: 'runner',
        protocol: 'responses',
        connection: 'reverse',
        seat: 'demo-seat',
        model: 'demo',
        capacity: 1,
        id: 'test-codex-' + i,
        provider: 'codex',
        online: true,
        healthy: i === 2,
        account,
        last_seen: new Date(now * 1000).toISOString(),
      }))
      await route.fulfill({ response, json: data })
    })
    await page.goto('/admin/#/workers')
    await page.getByPlaceholder('运维令牌').fill(token!)
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    await button('连接控制台').click()
    const search = page.getByLabel('搜索工作实例')
    const card = page.getByRole('region', { name: 'Codex 账号' })
    const open = async (index: number) => {
      await search.fill('test-codex-' + index)
      await button(`查看 test-codex-${index} 详情`).click()
      await expect(card).toBeVisible()
    }
    await open(0)
    await expect(card).toContainText('额度受限')
    await expect(card).toContainText('5 小时已用 0%')
    await expect(card).toContainText('7 天已用 92%')
    await expect(card).not.toContainText('配置模型')
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    if (process.env.NORA_ACCOUNT_SHOT) {
      await page.screenshot({
        path: process.env.NORA_ACCOUNT_SHOT + '/account-' + width + '.png',
        animations: 'disabled',
      })
    }
    await page.keyboard.press('Escape')
    await open(1)
    await expect(card).toContainText('需登录')
    await expect(card).toContainText('数据已过期')
    await expect(card).not.toContainText('已用')
    await page.keyboard.press('Escape')
    await open(2)
    await expect(card).toContainText('待核验')
    await expect(card).toContainText('未知')
    await expect(card).not.toContainText('已用')
  })
}

for (const width of [1440, 390]) {
  test(`Manage subscriptions independently of paid routes at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    const now = Math.floor(Date.now() / 1000)
    const seat = 'demo-seat'
    let paused = true
    await page.route('**/admin/api/status', async (route) => {
      const response = await route.fetch()
      const data = await response.json()
      const base = {
        kind: 'runner', seat, model: 'test', connection: 'reverse', protocol: 'responses',
        online: true, healthy: true, capacity: 1, last_seen: new Date(now * 1000).toISOString(),
      }
      const verified = { checked_at: now, login: 'verified' }
      data.seats = [{ id: seat, capacity: 3, paused, paused_providers: paused ? ['claude'] : [] }]
      data.workers = [
        { ...base, id: 'codex-one', provider: 'codex', account: { ...verified, plan: 'plus' } },
        {
          ...base, id: 'claude-one', provider: 'claude', auth_mode: 'subscription',
          account: { ...verified, plan: 'max', primary: { minutes: 300, used_percent: 41, observed_at: now - 900, resets_at: now + 600 } },
        },
        {
          ...base, id: 'gemini-one', provider: 'gemini', auth_mode: 'subscription', healthy: false,
          account: { checked_at: now, login: 'mismatch', plan: 'secret@example.invalid' },
        },
        { ...base, id: 'paid', provider: 'gemini', auth_mode: 'api_key', account: verified },
        { ...base, id: 'legacy', provider: 'claude', account: verified },
      ]
      if (!paused) {
        data.workers.push({
          ...base, id: 'claude-rejected', provider: 'claude', auth_mode: 'subscription', healthy: false,
          account: { checked_at: now, login: 'login_required', restart_required: true },
        })
      }
      await route.fulfill({ response, json: data })
    })
    await page.route('**/admin/api/seats/*/resume*', async (route) => {
      expect(new URL(route.request().url()).search).toBe('?provider=claude')
      paused = false
      await route.fulfill({ status: 204 })
    })
    await page.goto('/admin/#/accounts')
    await page.getByPlaceholder('运维令牌').fill(token!)
    await page.getByRole('button', { name: '连接控制台' }).click()
    const list = page.getByRole('region', { name: '订阅实例' })
    await expect(list.getByRole('article')).toHaveCount(3)
    await expect(list).not.toContainText('secret@example.invalid')
    const claude = list.getByRole('article', { name: 'claude-one' })
    const gemini = list.getByRole('article', { name: 'gemini-one' })
    await expect(claude).toContainText('Max')
    await expect(claude).toContainText('已用 41%')
    await expect(claude).toContainText('上报')
    await expect(gemini).toContainText('账号不符')
    await expect(list.getByRole('article', { name: 'codex-one' })).toContainText('Plus')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
    if (process.env.NORA_ACCOUNT_SHOT) {
      await page.screenshot({ path: process.env.NORA_ACCOUNT_SHOT + '/subscriptions-' + width + '.png', animations: 'disabled' })
    }
    const resume = page.getByRole('button', { name: '恢复订阅' })
    await resume.click()
    const confirmation = page.getByRole('alertdialog')
    await expect(confirmation).toContainText('席位 demo-seat 的 Claude Code 订阅')
    expect(paused).toBe(true)
    await confirmation.getByRole('button', { name: '确认恢复' }).click()
    await expect(confirmation).toBeHidden()
    await expect(resume).toHaveCount(0)
    expect(paused).toBe(false)
    await expect(list.getByRole('article', { name: 'claude-rejected' })).toContainText('重新登录后重启实例')
    const search = page.getByLabel('搜索订阅实例')
    await search.fill('max')
    await expect(list.getByRole('article')).toHaveCount(1)
    await claude.getByRole('button', { name: '查看 claude-one' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByRole('region', { name: 'Claude Code 账号' })).toContainText('已核验')
    await page.keyboard.press('Escape')
    await search.clear()
    const option = (name: string) => page.getByRole('option', { name, exact: true }).click()
    await page.getByLabel('筛选提供方').click()
    await option('Gemini CLI')
    await expect(list.getByRole('article')).toHaveCount(1)
    await expect(gemini).toBeVisible()
    await page.getByRole('button', { name: '接入订阅' }).click()
    await dialog.getByLabel('提供方').click()
    await option('gemini')
    await expect(dialog.getByLabel('认证方式')).toContainText('订阅登录')
    await dialog.getByLabel('后端 ID').fill('gemini-new-' + width)
    await dialog.getByLabel('席位').click()
    await option(seat)
    await dialog.getByLabel('公开模型').fill('gemini-flash')
    await dialog.getByRole('button', { name: '生成令牌' }).click()
    const submitted = page.waitForRequest('**/admin/api/backends')
    await dialog.getByRole('button', { name: '创建后端' }).click()
    const { provider, auth_mode, kind } = (await submitted).postDataJSON()
    expect({ provider, auth_mode, kind }).toEqual({ provider: 'gemini', auth_mode: 'subscription', kind: 'runner' })
    await expect(dialog.getByRole('heading', { name: '后端已创建' })).toBeVisible()
  })
}

for (const width of [1440, 390]) {
  test(`Subscription trials require confirmation and only re-enable the tested model at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 830 })
    const at = new Date().toISOString()
    const checked = { status: 'denied', blocked: true, checked_at: at }
    const trial = { ...checked, status: 'passed', blocked: false }
    let calls = 0
    let paused = false
    let revision = 4
    await page.route('**/admin/api/status', route => route.fulfill({ json: {
      seats: [{ id: 'a', capacity: 1, paused }],
      workers: [{
        kind: 'runner', auth_mode: 'subscription', provider: 'codex',
        seat: 'a', id: 'server-a', online: true, healthy: true,
        models: ['luna', 'sol', 'unknown'], runner_revision: revision,
        account: { login: 'verified', checked_at: Math.floor(Date.now() / 1000), model_listings: { luna: true, sol: false } },
        model_checks: { sol: calls ? trial : checked, unknown: { ...trial, checked_at: 'invalid' }, stray: checked },
      }],
    } }))
    await page.route('**/admin/api/workers/server-a/models/test', async route => {
      const request = route.request()
      expect(request.method()).toBe('POST')
      expect(request.postDataJSON()).toEqual({ model: calls ? 'luna' : 'sol', revision: 4, confirm_usage: true })
      calls++
      if (calls > 1) return route.fulfill({ status: 409 })
      await route.fulfill({ json: trial })
    })
    await page.goto('/admin/#/accounts')
    await page.getByPlaceholder('运维令牌').fill(token!)
    await page.getByRole('button', { name: '连接控制台' }).click()
    await page.getByRole('button', { name: '查看 server-a 详情' }).click()
    const sheet = page.getByRole('dialog')
    const list = sheet.getByRole('list', { name: '授权模型' })
    const model = (name: string) => list.getByRole('listitem').filter({ hasText: name })
    await expect(model('sol')).toContainText('已停派')
    await expect(sheet.getByText('试调记录与模型停派在网关重启后清空')).toBeVisible()
    await expect(model('sol')).toContainText('目录未列出')
    await expect(model('unknown')).toContainText('目录未知')
    await expect(model('unknown')).toContainText('未验证')
    await expect(model('luna')).toContainText('目录已列出')
    await expect(list.getByRole('listitem')).toHaveCount(3)
    const trialButton = list.getByRole('button', { name: '复测 sol' })
    const confirmation = page.getByRole('alertdialog')
    await trialButton.click()
    await expect(confirmation).toContainText('可能消耗订阅额度')
    await confirmation.getByRole('button', { name: '取消' }).click()
    await trialButton.click()
    expect(calls).toBe(0)
    await confirmation.getByRole('button', { name: '确认试调' }).click()
    await expect(confirmation).toBeHidden()
    await expect(model('sol')).toContainText('通过')
    await expect(model('sol')).not.toContainText('已停派')
    await expect(model('luna')).toContainText('未验证')
    expect(calls).toBe(1)
    const probe = list.getByRole('button', { name: '试调 luna' })
    await probe.click()
    await confirmation.getByRole('button', { name: '确认试调' }).click()
    await expect(confirmation.getByRole('alert')).toContainText('状态已变更')
    await confirmation.getByRole('button', { name: '关闭' }).click()
    await probe.click()
    paused = true
    revision++
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
    await expect(confirmation).toBeHidden()
    await expect(probe).toBeDisabled()
    expect(calls).toBe(2)
    expect(await sheet.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  })
}

for (const width of [1440, 390]) {
  test(`Registration edits, one-time rotation and retirement require an idle drained Runner at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 850 })
    let active = 1
    let revision = 1
    let removed = false
    const oneTime = 'temporary-value-only-in-the-rotation-dialog'
    await page.route('**/admin/api/status', route => route.fulfill({ json: {
      seats: [{ id: 'a', capacity: 1, active }],
      workers: removed ? [] : [{
        kind: 'runner', auth_mode: 'subscription', provider: 'codex', active, draining: true,
        seat: 'a', id: 'server-a', online: true, healthy: true, models: revision === 1 ? ['luna'] : ['luna', 'sol'],
        runner_revision: revision, model_checks: {},
      }],
    } }))
    await page.route('**/admin/api/workers/server-a/registration', async route => {
      const request = route.request()
      if (request.method() === 'DELETE') {
        expect(request.postDataJSON()).toEqual({ revision: 2 })
        removed = true
        return route.fulfill({ status: 204 })
      }
      expect(request.method()).toBe('PUT')
      expect(request.postDataJSON()).toEqual({ revision: 1, models: ['luna', 'sol'], rotate_token: true })
      revision++
      await route.fulfill({ json: { revision, token: oneTime } })
    })
    await page.goto('/admin/#/workers')
    await page.getByPlaceholder('运维令牌').fill(token!)
    await page.getByRole('button', { name: '连接控制台' }).click()
    await page.getByRole('button', { name: '查看 server-a 详情' }).click()
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const edit = button('编辑注册信息')
    await expect(page.getByRole('heading', { name: '实例详情' })).toBeVisible()
    await expect(edit).toHaveCount(0)
    active = 0
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
    await edit.click()
    const save = button('保存变更')
    await expect(save).toBeDisabled()
    const models = page.getByRole('textbox', { name: '授权模型' })
    await models.fill('luna, luna')
    await expect(page.getByRole('alert')).toContainText('名称不能重复')
    await expect(save).toBeDisabled()
    await models.fill('luna，sol')
    await page.getByRole('checkbox', { name: /轮换 Runner Token/ }).check()
    await save.click()
    const done = page.getByRole('dialog', { name: '注册信息已更新' })
    await expect(done).toContainText(oneTime)
    await page.keyboard.press('Escape')
    await expect(done).toBeVisible()
    expect(await done.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
    await button('已保存令牌').click()
    await expect(page.getByText(oneTime)).toHaveCount(0)
    await expect(page.getByRole('dialog')).toContainText('sol')
    await button('退役实例').click()
    await button('取消').click()
    expect(removed).toBe(false)
    await button('退役实例').click()
    await button('确认退役').click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    expect(removed).toBe(true)
  })
}
