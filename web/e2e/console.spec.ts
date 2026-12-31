import { expect, test } from '@playwright/test'

const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Start cmd/demo and set NORA_DEMO_TOKEN to its temporary operator token')

for (const [width, height] of [
  [1440, 960],
  [390, 844],
]) {
  test(`operator flow at ${width}px`, async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.setViewportSize({ width, height })
    await page.goto('/admin/')
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const input = page.getByPlaceholder('运维令牌')
    await expect(input).toBeVisible()
    const snapshot = async (view: string) => {
      if (process.env.SNAPSHOT_DIR) {
        await page.screenshot({
          path: `${process.env.SNAPSHOT_DIR}/${view}-${width}.png`,
          fullPage: true,
          animations: 'disabled',
        })
      }
    }
    await snapshot('sign-in')
    await input.fill('invalid')
    await button('连接控制台').click()
    await expect(page.getByText(/运维令牌认证失败/)).toBeVisible()
    await input.fill(token!)
    await button('连接控制台').click()
    const search = page.getByLabel('搜索工作实例')
    await expect(page.getByRole('heading', { level: 1, name: '概览', exact: true })).toBeVisible()
    await expect(search).toHaveCount(0)
    await expect(page.getByText('暂无请求', { exact: true })).toBeVisible()
    await snapshot('console')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      width,
    )
    await expect(page.locator('body')).not.toContainText(
      /Bearer|授权范围|控制面|提示词|排空标记|API Key|\/admin\/api|点击席位|调度器进程/,
    )
    if (width < 768) await button('切换侧栏').click()
    await page.getByRole('button', { name: /^席位\s*1$/ }).click()
    await expect(page).toHaveURL(/seats/)
    await snapshot('seats')
    await button('demo-seat').click()
    await expect(page).toHaveURL(/workers/)
    await expect(search).toBeVisible()
    await snapshot('workers')
    await search.fill('demo-codex-0')
    const mobile = width < 768
    await button('查看 demo-codex-0 详情').click()
    await expect(page.getByRole('heading', { name: '实例详情' })).toBeVisible()
    await page.keyboard.press('Escape')
    const drain = button('排空 demo-codex-0')
    await drain.click()
    await button('确认排空').click()
    await button('恢复 demo-codex-0').click()
    await button('确认恢复').click()
    await expect(drain).toBeVisible()
    await page.getByLabel('退出登录').click()
    await expect(input).toHaveValue('')
    expect(errors).toEqual([])
  })
}

test('activate pending API backend', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))
  await page.setViewportSize({ width: 1440, height: 960 })
  await page.goto('/admin/#/workers')
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  const input = page.getByPlaceholder('运维令牌')
  await input.fill(token!)
  await button('连接控制台').click()
  await expect(page.getByLabel('搜索工作实例')).toBeVisible()
  await expect(button('demo-api')).toHaveCount(0)

  await button('添加后端').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('heading', { name: '添加后端' })).toBeVisible()
  await expect(dialog.locator('input')).toHaveCount(0)
  const pendingOption = dialog.getByRole('radio', { name: /demo-api/ })
  await expect(pendingOption).toBeVisible()
  await expect(pendingOption).toContainText('openai')
  await expect(pendingOption).toContainText('demo-chat')
  await expect(pendingOption).toContainText('Chat Completions')
  await expect(pendingOption).toContainText('并发 3')
  await pendingOption.click()
  await dialog.getByRole('button', { name: '确认添加', exact: true }).click()
  await expect(dialog).toBeHidden()

  await page.getByLabel('类型筛选').click()
  await page.getByRole('option', { name: /^API/ }).click()
  const apiRow = page.locator('tbody tr', { hasText: 'demo-api' })
  await expect(apiRow).toBeVisible()
  await expect(page.locator('tbody tr', { hasText: 'demo-codex-0' })).toHaveCount(0)
  await expect(apiRow).toContainText('API')
  await expect(apiRow).toContainText('直连')
  await expect(apiRow).toContainText('openai')
  await expect(apiRow).toContainText('demo-chat')
  await expect(apiRow).toContainText('Chat Completions')
  await expect(apiRow).toContainText('空闲')
  await expect(apiRow).toContainText('0 / 3')
  await expect(apiRow).toContainText('尚无请求')

  await button('查看 demo-api 详情').click()
  const sheet = page.getByRole('dialog')
  await expect(sheet.getByRole('heading', { name: '实例详情' })).toBeVisible()
  await expect(sheet).toContainText('Chat Completions')
  await expect(sheet).toContainText('0 / 3')
  await expect(sheet).toContainText('尚无请求')
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()

  const drain = button('排空 demo-api')
  await drain.click()
  await button('确认排空').click()
  await expect(apiRow).toContainText('已排空')
  await button('恢复 demo-api').click()
  await button('确认恢复').click()
  await expect(apiRow).toContainText('空闲')

  await button('添加后端').click()
  await expect(dialog.getByRole('button', { name: '创建后端', exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: '确认添加', exact: true })).toHaveCount(0)
  await expect(dialog.getByRole('radio', { name: /demo-api/ })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()

  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1440)
  await expect(page.locator('body')).not.toContainText(
    /Bearer|授权范围|控制面|提示词|排空标记|API Key|\/admin\/api|点击席位|调度器进程/,
  )
  await page.getByLabel('类型筛选').click()
  await page.getByRole('option', { name: '全部类型' }).click()
  await expect(page.locator('tbody tr')).toHaveCount(3)
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: width === 1440 ? 960 : 844 })
    await expect(page.getByText('demo-api', { exact: true }).filter({ visible: true })).toHaveCount(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
    if (process.env.SNAPSHOT_DIR) {
      await expect(page.getByText('已恢复 demo-api 调度')).toBeHidden()
      await page.getByLabel('类型筛选').blur()
      await page.evaluate(() => window.scrollTo(0, 0))
      await page.screenshot({
        path: `${process.env.SNAPSHOT_DIR}/mixed-${width}.png`,
        fullPage: true,
        animations: 'disabled',
      })
    }
  }
  await page.getByLabel('退出登录').click()
  await expect(input).toHaveValue('')
  expect(errors).toEqual([])
})

test('create seat, key, runner and revoke key', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (e) => errors.push(e.message))
  await page.setViewportSize({ width: 1440, height: 960 })
  await page.goto('/admin/')
  const button = (name: string) => page.getByRole('button', { name, exact: true })
  const input = page.getByPlaceholder('运维令牌')
  await input.fill(token!)
  await button('连接控制台').click()
  await expect(page.getByRole('heading', { level: 1, name: '概览', exact: true })).toBeVisible()

  const suffix = 'personal'
  const seatId = `seat-${suffix}`
  const keyName = 'MacBook Pro'
  const runnerId = `codex-${suffix}`
  const dialog = page.getByRole('dialog')

  await page.getByRole('button', { name: /^席位\s*\d+$/ }).click()
  await expect(page).toHaveURL(/seats/)
  await button('新建席位').click()
  await expect(dialog.getByRole('heading', { name: '新建席位' })).toBeVisible()
  await dialog.getByLabel('席位 ID').fill(seatId)
  await dialog.getByLabel('并发上限').fill('3')
  await dialog.getByRole('button', { name: '创建', exact: true }).click()
  await expect(dialog).toBeHidden()

  const seatRow = page.locator('tbody tr', { hasText: seatId })
  await expect(seatRow).toBeVisible()
  await expect(seatRow).toContainText(/0\s*\/\s*3/)
  await expect(button('调整 demo-seat 的并发上限')).toHaveCount(0)
  await button(`调整 ${seatId} 的并发上限`).click()
  await dialog.getByLabel('并发上限').fill('4')
  const updated = page.waitForResponse(`**/admin/api/seats/${seatId}/capacity`)
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  expect((await updated).status()).toBe(204)
  await expect(dialog).toBeHidden()
  await expect(seatRow).toContainText(/0\s*\/\s*4/)

  await page.getByRole('button', { name: /^项目与密钥\s*\d+$/ }).click()
  await expect(page).toHaveURL(/keys/)
  await button('新建密钥').click()
  await expect(dialog.getByRole('heading', { name: '新建密钥' })).toBeVisible()
  await dialog.getByLabel('名称').fill(keyName)
  await dialog.getByLabel('席位').click()
  await page.getByRole('option', { name: seatId, exact: true }).click()
  await dialog.getByRole('button', { name: '创建', exact: true }).click()

  await expect(dialog.getByRole('heading', { name: '密钥已创建' })).toBeVisible()
  const keyCode = dialog.locator('code')
  await expect(keyCode).toBeVisible()
  const issuedSecret = (await keyCode.textContent())?.trim() ?? ''
  expect(issuedSecret).toMatch(/^nora_/)
  await expect(dialog.getByRole('button', { name: '复制', exact: true })).toBeVisible()
  const stored = await page.evaluate(() =>
    JSON.stringify({ ...window.localStorage, ...window.sessionStorage }),
  )
  expect(stored).not.toContain(issuedSecret)
  expect(stored).not.toContain(token!)
  await dialog.getByRole('button', { name: '完成', exact: true }).click()
  await expect(dialog).toBeHidden()

  const keyRow = page.locator('tbody tr', { hasText: keyName })
  await expect(keyRow).toBeVisible()
  await expect(keyRow).toContainText(seatId)
  await expect(keyRow).toContainText('有效')
  const clientAccess = () => page.request.get('/v1/models', {
    headers: { Authorization: `Bearer ${issuedSecret}` },
  })
  expect((await clientAccess()).status()).toBe(200)
  if (process.env.SNAPSHOT_DIR) {
    await expect(page.getByLabel('关闭提示')).toBeHidden()
    await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/keys.png`, animations: 'disabled' })
  }
  await expect(page.locator('body')).not.toContainText(issuedSecret)

  await page.getByRole('button', { name: /^工作实例\s*\d+$/ }).click()
  await expect(page).toHaveURL(/workers/)
  await button('添加后端').click()
  await expect(dialog.getByRole('heading', { name: '添加后端' })).toBeVisible()
  const createTab = dialog.getByRole('tab', { name: '新建', exact: true })
  if ((await createTab.count()) > 0) {
    await createTab.click()
  }
  await dialog.getByRole('radio', { name: 'Runner', exact: true }).click()
  await dialog.getByLabel('后端 ID').fill(runnerId)
  await dialog.getByLabel('席位').click()
  await page.getByRole('option', { name: seatId, exact: true }).click()
  await dialog.getByLabel('公开模型').fill('e2e-codex')
  await dialog.getByLabel('提供方').click()
  await page.getByRole('option', { name: 'codex', exact: true }).click()
  await dialog.getByLabel('连接方式').click()
  await page.getByRole('option', { name: '反向连接', exact: true }).click()
  await expect(dialog.getByLabel('Runner 地址')).toHaveCount(0)

  if (process.env.SNAPSHOT_DIR) {
    await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/backend.png`, animations: 'disabled' })
  }
  const secretInput = dialog.getByLabel('Runner Token')
  await expect(secretInput).toHaveAttribute('type', 'password')
  await dialog.getByRole('button', { name: '生成令牌', exact: true }).click()
  const runnerSecret = await secretInput.inputValue()
  expect(runnerSecret.length).toBeGreaterThanOrEqual(32)
  await dialog.getByRole('button', { name: '创建后端', exact: true }).click()
  await expect(dialog.getByRole('heading', { name: '后端已创建' })).toBeVisible()
  const runnerCode = dialog.locator('code')
  await expect(runnerCode).toBeVisible()
  await expect(runnerCode).toHaveText(runnerSecret)
  await expect(dialog.getByRole('button', { name: '复制', exact: true })).toBeVisible()
  const storedAfterRunner = await page.evaluate(() =>
    JSON.stringify({ ...window.localStorage, ...window.sessionStorage }),
  )
  expect(storedAfterRunner).not.toContain(runnerSecret)
  await dialog.getByRole('button', { name: '完成', exact: true }).click()
  await expect(dialog).toBeHidden()

  const runnerRow = page.locator('tbody tr', { hasText: runnerId })
  await expect(runnerRow).toBeVisible()
  await expect(runnerRow).toContainText('Runner')
  await expect(runnerRow).toContainText('反向连接')
  await expect(runnerRow).toContainText('codex')
  await expect(runnerRow).toContainText('e2e-codex')
  await expect(runnerRow).toContainText(seatId)
  await expect(page.locator('body')).not.toContainText(runnerSecret)

  const pastedRunnerId = `codex-pasted-${suffix}`
  const pastedRunnerSecret = 'pasted-runner-token-0123456789abcdef'
  await button('添加后端').click()
  await expect(dialog.getByRole('heading', { name: '添加后端' })).toBeVisible()
  if ((await createTab.count()) > 0) {
    await createTab.click()
  }
  await dialog.getByRole('radio', { name: 'Runner', exact: true }).click()
  await dialog.getByLabel('后端 ID').fill(pastedRunnerId)
  await dialog.getByLabel('席位').click()
  await page.getByRole('option', { name: seatId, exact: true }).click()
  await dialog.getByLabel('公开模型').fill('e2e-codex')
  await dialog.getByRole('button', { name: '生成令牌', exact: true }).click()
  await dialog.getByLabel('Runner Token').fill(pastedRunnerSecret)
  await dialog.getByRole('button', { name: '创建后端', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.locator('tbody tr', { hasText: pastedRunnerId })).toBeVisible()
  await expect(page.locator('body')).not.toContainText(pastedRunnerSecret)

  await page.getByRole('button', { name: /^项目与密钥\s*\d+$/ }).click()
  await expect(page).toHaveURL(/keys/)
  await expect(keyRow).toBeVisible()
  await keyRow.getByRole('button', { name: '吊销' }).click()
  const confirmDialog = page.getByRole('alertdialog')
  await expect(confirmDialog.getByRole('heading', { name: '吊销密钥' })).toBeVisible()
  await confirmDialog.getByRole('button', { name: '确认吊销', exact: true }).click()
  await expect(confirmDialog).toBeHidden()
  await expect(keyRow).toContainText('已吊销')
  expect((await clientAccess()).status()).toBe(401)
  await expect(keyRow.getByRole('button', { name: '吊销' })).toHaveCount(0)

  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1440)
  await expect(page.locator('body')).not.toContainText(
    /Bearer|授权范围|控制面|提示词|排空标记|API Key|\/admin\/api|点击席位|调度器进程/,
  )
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByText(keyName, { exact: true }).filter({ visible: true })).toHaveCount(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)

  await page.getByLabel('退出登录').click()
  await expect(input).toHaveValue('')
  expect(errors).toEqual([])
})

test('add native API backends on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/admin/#/workers')
  await page.getByPlaceholder('运维令牌').fill(token!)
  await page.getByRole('button', {name: '连接控制台'}).click()
  const dialog = page.getByRole('dialog')
  const suggestions = {
    responses: 'https://api.openai.com/v1',
    anthropic: 'https://api.anthropic.com/v1',
    gemini: 'https://generativelanguage.googleapis.com/v1beta',
  }
  for (const [provider, protocol, expectedSuggestion] of [
    ['claude', 'Claude Messages', suggestions.anthropic],
    ['gemini', 'Gemini', suggestions.gemini],
  ]) {
    await page.getByRole('button', {name: '添加后端',exact:true}).click()
    await expect(dialog.getByRole('heading', { name: '添加后端' })).toBeVisible()
    const create = dialog.getByRole('tab', { name: '新建', exact: true })
    if (await create.count()) await create.click()
    await dialog.getByRole('radio', {name:'API',exact:true}).click()
    const baseUrlInput = dialog.locator('#backend-base-url')
    const secretInput = dialog.getByLabel('上游密钥',{exact:true})

    await expect(dialog.getByRole('button', { name: suggestions.responses, exact: true })).toBeVisible()
    await expect(dialog.getByRole('button', { name: suggestions.anthropic, exact: true })).toHaveCount(0)
    await expect(dialog.getByRole('button', { name: suggestions.gemini, exact: true })).toHaveCount(0)

    if (provider === 'claude') {
      await dialog.getByRole('button', { name: suggestions.responses, exact: true }).click()
      await expect(baseUrlInput).toHaveValue(suggestions.responses)
      await secretInput.fill('stale-openai-secret')
    } else {
      await baseUrlInput.fill('https://custom.invalid/v1')
      await secretInput.fill('stale-custom-secret')
    }

    await dialog.getByLabel('后端 ID').fill(provider+'-test')
    await dialog.getByLabel('公开模型').fill(provider+'-public')
    await dialog.getByLabel('提供方').fill(provider)
    await dialog.getByLabel('协议',{exact:true}).click()
    await page.getByRole('option',{name:protocol,exact:true}).click()

    await expect(dialog.getByRole('button', { name: expectedSuggestion, exact: true })).toBeVisible()
    for (const url of Object.values(suggestions)) {
      if (url !== expectedSuggestion) {
        await expect(dialog.getByRole('button', { name: url, exact: true })).toHaveCount(0)
      }
    }
    await expect(secretInput).toHaveValue('')
    await expect(baseUrlInput).toHaveValue(
      provider === 'claude' ? expectedSuggestion : 'https://custom.invalid/v1',
    )

    if (provider === 'claude') {
      await baseUrlInput.fill('https://first-host.invalid/v1')
      await secretInput.fill('host-bound-secret')
      await baseUrlInput.fill('https://first-host.invalid/v2')
      await expect(secretInput).toHaveValue('host-bound-secret')
      await baseUrlInput.fill('https://example.invalid/v1')
      await expect(secretInput).toHaveValue('')
    } else {
      await secretInput.fill('host-bound-secret')
      await dialog.getByRole('button', { name: expectedSuggestion, exact: true }).click()
      await expect(baseUrlInput).toHaveValue(expectedSuggestion)
      await expect(secretInput).toHaveValue('')
      await baseUrlInput.fill('https://example.invalid/v1')
    }

    await dialog.locator('#backend-upstream-model').fill(provider+'-upstream')
    await dialog.locator('#backend-capacity').fill('3')
    await dialog.locator('#backend-rpm').fill('60')
    await secretInput.fill('test-secret-'+provider)
    await dialog.getByRole('button',{name:'创建后端'}).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByText(provider+'-test',{exact:true}).filter({visible:true})).toBeVisible()
    await expect(page.locator('body')).not.toContainText('test-secret-')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  }
})

for (const [device, width, height] of [
  ['desktop', 1440, 960],
  ['mobile', 390, 844],
] as const) {
  test(`request log on ${device}`, async ({ page, request }) => {
    const admin = { headers: { Authorization: `Bearer ${token}` } }
    const keyName = device === 'desktop' ? '开发工作站' : '移动端'
    const created = await request.post('/admin/api/keys', {
      ...admin,
      data: { seat: 'demo-seat', name: keyName },
    })
    expect(created.status()).toBe(201)
    const { id, key }: { id: string; key: string } = await created.json()
    try {
      const headers = { Authorization: `Bearer ${key}` }
      const models = await request.get('/v1/models', { headers })
      expect(models.status()).toBe(200)
      const { data }: { data: { id: string }[] } = await models.json()
      if (!data.some((model) => model.id === 'demo-chat')) {
        const activated = await request.post('/admin/api/workers/demo-api/activate', admin)
        expect(activated.status()).toBe(204)
      }

      const prompt = `private-prompt-${id}`
      const assertRedacted = (text: string) => {
        const secrets = [token!, key, prompt, 'offline demo', 'Bearer ', 'nora_']
        expect(secrets.some((secret) => text.includes(secret)), 'sensitive data in log').toBe(false)
      }
      const infer = async (path: string, body: object, terminal: string) => {
        const result = await request.post(path, { headers, data: { ...body, stream: true } })
        expect(result.status()).toBe(200)
        expect(result.headers()['content-type']).toContain('text/event-stream')
        expect(await result.text()).toContain(terminal)
        const requestId = result.headers()['x-request-id']
        expect(requestId).toBeTruthy()
        return requestId
      }
      const runnerId = await infer(
        '/v1/responses',
        { model: 'demo', input: prompt },
        'response.completed',
      )
      const apiId = await infer(
        '/v1/chat/completions',
        { model: 'demo-chat', messages: [{ role: 'user', content: prompt }] },
        'data: [DONE]',
      )
      expect(apiId).not.toBe(runnerId)

      await page.setViewportSize({ width, height })
      await page.goto('/admin/')
      await page.getByPlaceholder('运维令牌').fill(token!)
      await page.getByRole('button', { name: '连接控制台' }).click()
      if (device === 'mobile') await page.getByRole('button', { name: '切换侧栏' }).click()
      await page.getByRole('button', { name: '使用日志', exact: true }).click()
      await expect(page).toHaveURL(/#\/requests$/)
      const log = page.getByRole('region', { name: '使用日志' })
      const filter = log.getByLabel('请求 ID 筛选')
      const sheet = page.getByRole('dialog', { name: '请求详情' })
      const checkWidth = async () => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
      }
      for (const requestId of [runnerId, apiId]) {
        await expect(log.getByText(requestId, { exact: true }).filter({ visible: true })).toBeVisible()
      }
      await checkWidth()
      assertRedacted(await page.content())
      if (process.env.SNAPSHOT_DIR) {
        await page.screenshot({
          path: `${process.env.SNAPSHOT_DIR}/requests-${device}.png`,
          fullPage: true,
          animations: 'disabled',
        })
      }

      for (const [requestId, model, protocol, backend, usage] of [
        [runnerId, 'demo', 'Responses', /^demo-codex-\d+$/, ['—', '—', '—']],
        [apiId, 'demo-chat', 'Chat Completions', 'demo-api', ['11', '4', '15']],
      ] as const) {
        const filtered = page.waitForResponse((res) => {
          const url = new URL(res.url())
          return url.pathname === '/admin/api/requests' && url.searchParams.get('request_id') === requestId
        })
        await filter.fill(requestId)
        const result = await filtered
        expect(result.status()).toBe(200)
        assertRedacted(await result.text())
        await expect(log.getByText('共 1 条', { exact: true })).toBeVisible()
        await expect(log.getByText(requestId, { exact: true }).filter({ visible: true })).toBeVisible()
        // Coverage is only called out when some usage is missing.
        await expect(log.getByText('已上报 0 / 1', { exact: true })).toHaveCount(requestId === apiId ? 0 : 1)
        await checkWidth()
        const name = `查看请求 ${requestId}${device === 'mobile' ? ' 详情' : ''}`
        await log.getByRole('button', { name, exact: true }).click()
        await expect(sheet).toBeVisible()
        await expect(sheet).toContainText(requestId)
        await expect(sheet.getByText('已完成', { exact: true })).toBeVisible()
        for (const [label, value] of [
          ['模型', model], ['协议', protocol], ['响应方式', '流式'], ['后端', backend],
          ['席位', 'demo-seat'], ['密钥', keyName], ['密钥 ID', id], ['HTTP 状态', '200'],
          ['输入', usage[0]], ['输出', usage[1]], ['总量', usage[2]],
        ] as const) {
          const row = sheet.locator('dl > div').filter({ has: page.getByText(label, { exact: true }) })
          await expect(row.locator('dd')).toHaveText(value)
        }
        assertRedacted(await page.content())
        expect(await sheet.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
        await checkWidth()
        await page.keyboard.press('Escape')
        await expect(sheet).toBeHidden()
      }
    } finally {
      const revoked = await request.delete(`/admin/api/keys/${id}`, admin)
      expect(revoked.status()).toBe(204)
    }
  })
}
