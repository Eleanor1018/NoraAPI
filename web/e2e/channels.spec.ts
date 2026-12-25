import { once } from 'node:events'
import { createServer } from 'node:http'
import { expect, test } from '@playwright/test'

const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Requires the isolated loopback demo')

for (const width of [1440, 390]) {
  test(`channel lifecycle at ${width}px`, async ({ page, request, baseURL }) => {
    expect(new URL(baseURL!).hostname).toBe('127.0.0.1')
    const id = `channel-${width}`
    const key = `private-demo-${width}`
    const models = [`fast-${width}`, `full-${width}`]
    const calls: string[] = []
    const mock = createServer(async (req, res) => {
      let body = ''
      for await (const chunk of req) body += chunk
      const { model } = JSON.parse(body)
      calls.push(model)
      const expected = calls.length === 1 ? key : key + '-rotated'
      if (req.headers.authorization !== 'Bearer ' + expected || req.url !== '/v1/responses') {
        res.writeHead(403).end()
        return
      }
      res.setHeader('Content-Type', 'application/json')
      res.end(JSON.stringify({ status: 'completed', output_text: 'private-response' }))
    })
    mock.listen(0, '127.0.0.1')
    await once(mock, 'listening')
    try {
      const address = mock.address()
      if (!address || typeof address === 'string') throw new Error('expected loopback listener')
      const url = `http://127.0.0.1:${address.port}/v1`
      const errors: string[] = []
      page.on('pageerror', (error) => errors.push(error.message))
      await page.setViewportSize({ width, height: width > 400 ? 960 : 844 })
      await page.goto('/admin/#/channels')
      await page.getByPlaceholder('运维令牌').fill(token!)
      const button = (name: string) => page.getByRole('button', { name, exact: true })
      await button('连接控制台').click()
      const dialog = page.getByRole('dialog')
      const card = page.getByRole('article', { name: id })
      const action = (name: string) => card.getByRole('button', { name, exact: true })
      const snapshot = async (name: string) => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
        if (process.env.SNAPSHOT_DIR) {
          await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/${name}-${width}.png`, animations: 'disabled' })
        }
      }
      await button('新建渠道').click()
      await dialog.getByLabel('渠道 ID').fill(id)
      await dialog.getByLabel('提供方').fill('sandbox')
      await dialog.getByLabel('Base URL').fill(url)
      await dialog.getByLabel('公开模型', { exact: true }).fill(models[0])
      await dialog.getByLabel('上游模型', { exact: true }).fill('vendor/fast')
      await button('添加模型').click()
      await dialog.getByLabel('公开模型 2').fill(models[1])
      await dialog.getByLabel('上游模型 2').fill('vendor/full')
      await snapshot('channel-create')
      await dialog.getByLabel('上游密钥').fill(key)
      await button('创建渠道').click()
      await expect(dialog).toBeHidden()
      await expect(card).toContainText('待验证')
      await expect(action('启用')).toHaveCount(0)
      await expect(card).toContainText('vendor/full')
      await page.getByLabel('搜索渠道').fill(models[1])
      await expect(page.getByRole('article')).toHaveCount(1)
      await page.getByLabel('搜索渠道').clear()

      async function verify(model: string, upstream: string) {
        const before = calls.length
        await action('试调用').click()
        await expect(button('发起试调用')).toBeDisabled()
        await dialog.getByLabel('试调用模型').click()
        await page.getByRole('option', { name: model }).click()
        await expect(dialog).toContainText(upstream)
        await expect(dialog).toContainText('按量费用')
        await expect(button('发起试调用')).toBeDisabled()
        await dialog.getByRole('checkbox').check()
        expect(calls).toHaveLength(before)
        if (!before) await snapshot('channel-confirm')
        await button('发起试调用').click()
        await expect(card).toContainText('试调用通过')
        await expect(card).toContainText('待启用')
        expect(calls).toHaveLength(before + 1)
        expect(calls.at(-1)).toBe(upstream)
        await action('启用').click()
        await expect(dialog).toContainText(upstream)
        await button('确认启用').click()
        await expect(card).toContainText('已启用')
      }

      await verify(models[1], 'vendor/full')
      await snapshot('channels')
      // The secondary public alias must survive assignment and client setup.
      await page.goto('/admin/#/keys')
      await button('新建密钥').click()
      await dialog.getByLabel('名称', { exact: true }).fill(id)
      await button('指定模型').click()
      await dialog.getByRole('checkbox', { name: models[1], exact: true }).check()
      await button('创建').click()
      await expect(dialog.getByRole('heading', { name: '密钥已创建' })).toBeVisible()
      const secret = await dialog.locator('code').innerText()
      await button('完成').click()
      const client = { headers: { Authorization: 'Bearer ' + secret } }
      const list = async () => {
        const res = await request.get('/v1/models', client)
        expect(res.status()).toBe(200)
        return (await res.json()).data.map((m: { id: string }) => m.id)
      }
      expect(await list()).toEqual([models[1]])
      const row = page.getByRole('row').filter({ hasText: id })
      await row.getByRole('button', { name: '客户端接入' }).click()
      await expect(dialog.locator('code')).toContainText(models[1])
      await expect(dialog).not.toContainText(models[0])
      await page.keyboard.press('Escape')
      await page.goto('/admin/#/channels')
      await action('编辑').click()
      await expect(dialog.getByLabel('上游密钥')).toHaveValue('')
      await expect(dialog.getByLabel('Base URL')).toHaveValue('')
      await expect(dialog.getByLabel('渠道 ID')).toBeDisabled()
      await dialog.getByLabel('上游密钥').fill(key + '-rotated')
      await dialog.getByLabel('上游模型', { exact: true }).fill('vendor/new')
      await button('移除模型 2').click()
      await button('保存为待验证').click()
      await expect(card).toContainText('待验证')
      await expect(card).not.toContainText('vendor/full')
      expect(await list()).toEqual([])
      await verify(models[0], 'vendor/new')
      expect(await list()).toEqual([])

      // Editing an active grant preserves retired aliases until explicitly removed.
      await page.goto('/admin/#/keys')
      const edit = row.getByRole('button', { name: '编辑权限' })
      const retired = dialog.getByRole('checkbox', { name: `${models[1]} · 已下线` })
      await edit.click()
      await expect(retired).toBeChecked()
      await dialog.getByRole('checkbox', { name: models[0], exact: true }).check()
      await button('保存').click()
      await expect(dialog).toBeHidden()
      expect(await list()).toEqual([models[0]])
      await edit.click()
      await retired.click()
      await expect(retired).toHaveCount(0)
      await button('保存').click()
      await expect(dialog).toBeHidden()
      await expect(row).not.toContainText(models[1])
      expect(await list()).toEqual([models[0]])

      await page.goto('/admin/#/channels')
      await action('下线').click()
      await button('确认下线').click()
      await expect(card).toContainText('已下线')
      expect(calls).toEqual(['vendor/full', 'vendor/new'])
      const status = await (await request.get('/admin/api/status', {
        headers: { Authorization: `Bearer ${token}` },
      })).text()
      expect(status).not.toContain('private-')
      expect(status).not.toContain(url)
      await expect(page.locator('body')).not.toContainText('private-')
      expect(await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }))).not.toContain('private-')
      expect(errors).toEqual([])
    } finally {
      mock.close()
      mock.closeAllConnections()
    }
  })
}

test('Chat limit changes require renewed consent and never retry automatically', async ({ page, request, baseURL }) => {
  expect(new URL(baseURL!).hostname).toBe('127.0.0.1')
  const calls: string[] = []
  const mock = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    const input = JSON.parse(body)
    calls.push(Object.keys(input).filter((key) => key.startsWith('max_')).join(','))
    if (input.max_tokens !== 16) {
      res.writeHead(400).end()
      return
    }
    res.setHeader('Content-Type', 'application/json')
    res.end(JSON.stringify({ choices: [{ finish_reason: 'stop', message: { content: 'OK' } }] }))
  })
  mock.listen(0, '127.0.0.1')
  await once(mock, 'listening')
  try {
    const address = mock.address()
    if (!address || typeof address === 'string') throw new Error('expected loopback listener')
    const id = 'chat-limit'
    const created = await request.post('/admin/api/channels', {
      headers: { Authorization: `Bearer ${token}` },
      data: {
        id, seat: 'demo-seat', protocol: 'chat_completions', provider: 'sandbox', capacity: 1,
        base_url: `http://127.0.0.1:${address.port}/v1`, secret: 'private-chat-demo', models: [{ model: id }, { model: 'demo-chat' }],
      },
    })
    expect(created.status()).toBe(201)
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/admin/#/channels')
    await page.getByPlaceholder('运维令牌').fill(token!)
    await page.getByRole('button', { name: '连接控制台' }).click()
    const card = page.getByRole('article', { name: id })
    const dialog = page.getByRole('dialog')
    const submit = dialog.getByRole('button', { name: '发起试调用' })
    const confirm = dialog.getByRole('checkbox')
    for (const legacy of [false, true]) {
      await card.getByRole('button', { name: '试调用', exact: true }).click()
      await dialog.getByLabel('试调用模型').click()
      await page.getByRole('option', { name: id }).click()
      await confirm.check()
      const limit = dialog.getByLabel('输出上限参数')
      await expect(limit).toContainText('max_completion_tokens')
      if (legacy) {
        await limit.click()
        await page.getByRole('option', { name: 'max_tokens', exact: true }).click()
        await expect(confirm).not.toBeChecked()
        await expect(submit).toBeDisabled()
        await confirm.check()
      }
      await submit.click()
      await expect(card).toContainText(legacy ? '试调用通过' : '试调用失败')
      expect(calls).toEqual(legacy ? ['max_completion_tokens', 'max_tokens'] : ['max_completion_tokens'])
    }
    // The second alias conflicts with the deployment's preconfigured channel.
    await card.getByRole('button', { name: '启用', exact: true }).click()
    await dialog.getByRole('button', { name: '确认启用' }).click()
    await expect(dialog.getByRole('alert')).toContainText('公开模型 demo-chat 与渠道 demo-api')
    await dialog.getByRole('button', { name: '取消', exact: true }).click()
    await expect(dialog).toBeHidden()
    await expect(card).toContainText('待启用')
    expect(calls).toHaveLength(2)
  } finally {
    mock.close()
    mock.closeAllConnections()
  }
})
