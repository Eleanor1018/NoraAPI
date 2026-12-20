import { expect, test } from '@playwright/test'

const token = process.env.NORA_DEMO_TOKEN
test.skip(!token, 'Start cmd/demo and set NORA_DEMO_TOKEN to its temporary operator token')

for (const [width, height] of [[1440, 960], [390, 844]]) {
  test(`operator flow at ${width}px`, async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (e) => errors.push(e.message))
    await page.setViewportSize({ width, height })
    await page.goto('/admin/')
    const button = (name: string) => page.getByRole('button', { name, exact: true })
    const input = page.getByPlaceholder('输入控制面 Bearer 令牌')
    await expect(input).toBeVisible()
    const snapshot = async (view: string) => {
      if (process.env.SNAPSHOT_DIR) {
        await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/${view}-${width}.png`, fullPage: true, animations: 'disabled' })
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
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
    await search.fill('demo-codex-0')
    const mobile = width < 768
    const drain = button(mobile ? '排空实例' : '排空')
    await drain.click()
    await button('确认排空').click()
    await button(mobile ? '恢复调度' : '恢复').click()
    await button('确认恢复').click()
    await expect(drain).toBeVisible()
    await page.getByLabel('退出登录并清除内存令牌').click()
    await expect(input).toHaveValue('')
    expect(errors).toEqual([])
  })
}
