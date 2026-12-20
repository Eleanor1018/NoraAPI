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
  await expect(dialog.getByText('暂无待接入后端')).toBeVisible()
  await expect(dialog.getByRole('button', { name: '确认添加', exact: true })).toHaveCount(0)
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
