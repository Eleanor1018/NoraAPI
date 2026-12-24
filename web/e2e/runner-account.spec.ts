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
      await button(width === 390 ? '详情' : '查看 test-codex-' + index).click()
      await expect(card).toBeVisible()
    }
    await open(0)
    await expect(card).toContainText('额度受限')
    await expect(card).toContainText('5 小时 · 已用 0%')
    await expect(card).toContainText('7 天 · 已用 92%')
    await expect(card).toContainText('已列出')
    expect(await card.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    if (process.env.NORA_ACCOUNT_SHOT) {
      await page.screenshot({
        path: process.env.NORA_ACCOUNT_SHOT + '/account-' + width + '.png',
        animations: 'disabled',
      })
    }
    await page.keyboard.press('Escape')
    await open(1)
    await expect(card).toContainText('在线 · 需登录')
    await expect(card).toContainText('数据已过期')
    await expect(card).not.toContainText('已用')
    await page.keyboard.press('Escape')
    await open(2)
    await expect(card).toContainText('待核验')
    await expect(card).toContainText('未知')
    await expect(card).not.toContainText('已用')
  })
}
