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
    await expect(search).toBeVisible()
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
    await search.fill('demo-codex-0')
    const mobile = width < 768
    await button(mobile ? '详情' : '查看 demo-codex-0').click()
    await expect(page.getByRole('heading', { name: '实例详情' })).toBeVisible()
    await page.keyboard.press('Escape')
    const drain = button('排空')
    await drain.click()
    await button('确认排空').click()
    await button('恢复').click()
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
  await page.goto('/admin/')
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
  await expect(apiRow).toContainText('可调度')
  await expect(apiRow).toContainText('0 / 3')
  await expect(apiRow).toContainText('尚无请求')

  await button('查看 demo-api').click()
  const sheet = page.getByRole('dialog')
  await expect(sheet.getByRole('heading', { name: '实例详情' })).toBeVisible()
  await expect(sheet).toContainText('Chat Completions')
  await expect(sheet).toContainText('0 / 3')
  await expect(sheet).toContainText('尚无请求')
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()

  const drain = button('排空')
  await drain.click()
  await button('确认排空').click()
  await expect(apiRow).toContainText('已排空')
  await button('恢复').click()
  await button('确认恢复').click()
  await expect(apiRow).toContainText('可调度')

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
  await expect(page.getByLabel('搜索工作实例')).toBeVisible()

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

  await page.getByRole('button', { name: /^密钥\s*\d+$/ }).click()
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

  await page.getByRole('button', { name: /^密钥\s*\d+$/ }).click()
  await expect(page).toHaveURL(/keys/)
  await expect(keyRow).toBeVisible()
  await keyRow.getByRole('button', { name: '吊销', exact: true }).click()
  const confirmDialog = page.getByRole('alertdialog')
  await expect(confirmDialog.getByRole('heading', { name: '吊销密钥' })).toBeVisible()
  await confirmDialog.getByRole('button', { name: '确认吊销', exact: true }).click()
  await expect(confirmDialog).toBeHidden()
  await expect(keyRow).toContainText('已吊销')
  expect((await clientAccess()).status()).toBe(401)
  await expect(keyRow.getByRole('button', { name: '吊销', exact: true })).toHaveCount(0)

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
  await page.goto('/admin/')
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
