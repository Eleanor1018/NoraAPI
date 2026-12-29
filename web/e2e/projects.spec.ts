import { expect, test } from '@playwright/test'

test.use({ timezoneId: 'America/New_York' })
const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Requires a loopback demo gateway')

for (const width of [1440, 390]) {
  test(`project grants and client setup at ${width}px`, async ({ page, request }) => {
    const errors: string[] = []
    page.on('pageerror', error => errors.push(error.message))
    const admin = { headers: { Authorization: `Bearer ${token}` } }
    const activated = await request.post('/admin/api/workers/demo-api/activate', admin)
    expect(activated.status()).toBe(204)
    // Capture only the generated template, never a platform key or the system clipboard.
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', { value: {
        writeText: async (value: string) => { document.body.dataset.copied = value },
      } })
    })
    await page.setViewportSize({ width, height: width === 390 ? 844 : 960 })
    await page.goto('/admin/#/keys')
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const dialog = page.getByRole('dialog')
    const project = width === 390 ? '移动开发' : '本地工具'
    const name = width === 390 ? '随身设备' : '开发电脑'
    const snapshot = async (step: string) => {
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
      if (await dialog.isVisible()) {
        expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
      }
      if (process.env.SNAPSHOT_DIR) {
        await page.screenshot({
          path: `${process.env.SNAPSHOT_DIR}/project-${step}-${width}.png`, animations: 'disabled',
        })
      }
    }
    await page.getByPlaceholder('运维令牌').fill(token!)
    await button('连接控制台').click()
    await button('新建项目').click()
    await dialog.getByLabel('项目名称').fill(project)
    await button('创建').click()
    await expect(dialog).toBeHidden()
    await expect(page.getByLabel('项目筛选')).toContainText(project)
    await button('新建密钥').click()
    await expect(dialog.getByLabel('项目', { exact: true })).toContainText(project)
    await dialog.getByLabel('名称', { exact: true }).fill(name)
    await button('指定模型').click()
    await expect(button('创建')).toBeDisabled()
    await dialog.getByRole('checkbox', { name: 'demo', exact: true }).check()
    await expect(dialog).toContainText('订阅')
    await expect(dialog).toContainText('按量')
    await dialog.getByLabel('最大并发').fill('2')
    await dialog.getByLabel('每分钟请求数').fill('10')
    const expiry = dialog.getByLabel('到期时间')
    await expiry.fill('2099-03-08T02:30')
    await button('创建').click()
    await expect(dialog.getByRole('alert')).toHaveText('请选择有效的本地时间')
    await expiry.fill('2099-03-08T01:59:59')
    await snapshot('issue')
    const create = page.waitForRequest('**/admin/api/keys')
    await button('创建').click()
    expect((await create).postDataJSON().expires_at).toBe('2099-03-08T06:59:59.000Z')
    await expect(dialog.getByRole('heading', { name: '密钥已创建' })).toBeVisible()
    const secret = await dialog.locator('code').innerText()
    expect(secret.startsWith('nora_')).toBe(true)
    await button('完成').click()
    await expect(dialog).toBeHidden()
    const client = { headers: { Authorization: `Bearer ${secret}` } }
    async function list() {
      const res = await request.get('/v1/models', client)
      expect(res.status()).toBe(200)
      return (await res.json()).data.map((m: { id: string }) => m.id)
    }
    const row = page.getByRole('row').filter({ hasText: name })
    await expect(row).toContainText(project)
    await expect(row).toContainText('10 RPM')
    await expect(row).toContainText('2099')
    await snapshot('keys')
    expect(await list()).toEqual(['demo'])
    const denied = await request.post('/v1/chat/completions', { ...client, data: { model: 'demo-chat' } })
    expect(denied.status()).toBe(404)
    const requestId = denied.headers()['x-request-id']
    const status = await request.get('/admin/api/status', admin)
    expect((await status.text()).includes(secret)).toBe(false)
    await row.getByRole('button', { name: '客户端接入' }).click()
    await expect(dialog).toContainText('Codex CLI')
    await expect(dialog).toContainText(new URL(page.url()).origin + '/v1')
    await expect(dialog).not.toContainText('demo-chat')
    const address = dialog.getByLabel('网关地址')
    for (const value of ['http://client.invalid', 'https://user@client.invalid', 'https://client.invalid/v1?key=x']) {
      await address.fill(value)
      await expect(dialog.getByRole('alert')).toBeVisible()
      await expect(button('复制配置')).toHaveCount(0)
    }
    await address.fill('https://client.invalid/')
    await expect(dialog).toContainText('https://client.invalid/v1')
    await dialog.getByLabel('接入模型').click()
    await expect(page.getByRole('option')).toHaveCount(1)
    await page.keyboard.press('Escape')
    await button('复制配置').click()
    await expect(button('已复制')).toBeVisible()
    const config = await page.locator('body').getAttribute('data-copied')
    expect(config?.includes(secret) || config?.includes(token!)).toBe(false)
    expect(config).toContain('NORA_CLIENT_KEY')
    expect(config).toContain("codex exec -m 'demo'")
    expect(config).toContain('mkdir -p -m 700 "$HOME/.local/share/noraapi/client"')
    expect(config?.split('\n')).toHaveLength(4)
    await snapshot('client')
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()

    await row.getByRole('button', { name: '编辑权限' }).click()
    await expect(dialog.getByLabel('最大并发')).toHaveValue('2')
    await dialog.getByRole('checkbox', { name: 'demo', exact: true }).uncheck()
    await dialog.getByRole('checkbox', { name: 'demo-chat', exact: true }).check()
    await dialog.getByLabel('每分钟请求数').fill('1')
    await expect(expiry).toHaveValue('2099-03-08T01:59:59')
    await expiry.fill('2099-03-08T02:30:01')
    await button('保存').click()
    await expect(dialog.getByRole('alert')).toHaveText('请选择有效的本地时间')
    await expiry.fill('2099-03-08T03:00')
    const update = page.waitForRequest('**/admin/api/keys/*')
    await button('保存').click()
    expect((await update).postDataJSON().expires_at).toBe('2099-03-08T07:00:00.000Z')
    await expect(dialog).toBeHidden()
    expect(await list()).toEqual(['demo-chat'])
    await row.getByRole('button', { name: '客户端接入' }).click()
    await expect(dialog).toContainText('按量计费')
    await expect(dialog).toContainText('demo-chat')
    await expect(dialog).not.toContainText('Codex CLI')
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    for (const paused of [true, false]) {
      await button('编辑项目').click()
      await dialog.getByLabel('项目名称').fill(project + '组')
      await dialog.getByRole('checkbox', { name: /暂停项目/ }).setChecked(paused)
      await button('保存').click()
      await expect(dialog).toBeHidden()
      await expect(row).toContainText(project + '组')
      await expect(row).toContainText(paused ? '项目已暂停' : '有效')
      expect((await request.get('/v1/models', client)).status()).toBe(paused ? 401 : 200)
      await expect(row.getByRole('button', { name: '客户端接入' })).toHaveCount(paused ? 0 : 1)
    }
    await row.getByRole('button', { name: '吊销' }).click()
    await button('确认吊销').click()
    await expect(row).toContainText('已吊销')
    expect((await request.get('/v1/models', client)).status()).toBe(401)
    if (width < 768) await button('切换侧栏').click()
    await button('使用日志').click()
    await page.getByLabel('请求 ID 筛选').fill(requestId)
    await expect(page.getByText('共 1 条', { exact: true })).toBeVisible()
    await button(`查看请求 ${requestId}${width < 768 ? ' 详情' : ''}`).click()
    await expect(dialog.getByText(project + '组', { exact: true })).toBeVisible()
    const stored = await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }))
    expect(stored.includes(secret) || (await page.content()).includes(secret)).toBe(false)
    expect(errors).toEqual([])
  })
}
