import { expect, test } from '@playwright/test'

test.skip(process.env.NORA_E2E_ACCOUNT !== '1', 'Enable the demo account with NORA_E2E_ACCOUNT=1')

const username = 'preview@example.test'
const password = 'Local preview abc 123!'
const statusPath = '/admin/api/status'

for (const [width, height] of [
  [1440, 960],
  [390, 844],
]) {
  test(`account login at ${width}px`, async ({ page, request }) => {
    await page.setViewportSize({ width, height })
    await page.goto('/admin/')
    const account = page.getByLabel('账号', { exact: true })
    const secret = page.getByLabel('密码', { exact: true })
    const eye = page.getByRole('button', { name: /密码/ })
    const submit = page.getByRole('button', { name: '登录', exact: true })
    const overview = page.getByRole('heading', { level: 1, name: '概览', exact: true })
    const checkPage = async (view?: string) => {
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        width,
      )
      expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0)
      if (view && process.env.SNAPSHOT_DIR) {
        await page.screenshot({
          path: `${process.env.SNAPSHOT_DIR}/account-${view}-${width}.png`,
          fullPage: true,
          animations: 'disabled',
        })
      }
    }
    const login = async (withEnter = false) => {
      await account.fill(username)
      await secret.fill(password)
      const status = page.waitForResponse(`**${statusPath}`)
      if (withEnter) await secret.press('Enter')
      else await submit.click()
      const response = await status
      expect(response.status()).toBe(200)
      const auth = (await response.request().headerValue('authorization')) ?? ''
      expect(/^Bearer \S+$/.test(auth)).toBe(true)
      await expect(overview).toBeVisible()
      await expect(page.getByLabel('搜索工作实例')).toHaveCount(0)
      await expect(account).toBeHidden()
      await expect(secret).toBeHidden()
      const text = await page.locator('body').innerText()
      const cookies = await page.context().cookies()
      const exposed = [text, page.url(), ...cookies.map(({ value }) => value)].join(' ')
      expect([username, password, auth.slice(7)].some((value) => exposed.includes(value))).toBe(false)
      return auth
    }

    await expect(submit).toBeVisible()
    expect((await page.locator('body').innerText()).replace(/\s/g, '')).toBe('NoraAPI账号密码登录')
    await expect(account).toHaveValue('')
    await expect(secret).toHaveValue('')
    await expect(secret).toHaveAttribute('type', 'password')
    await expect(account).toHaveAttribute('autocomplete', 'username')
    await expect(secret).toHaveAttribute('autocomplete', 'current-password')
    await expect(page.getByPlaceholder('运维令牌')).toHaveCount(0)
    await expect(submit).toBeInViewport({ ratio: 1 })
    await checkPage('sign-in')
    await account.fill(username)
    await secret.fill('incorrect preview password')
    await eye.click()
    await expect(secret).toHaveAttribute('type', 'text')
    await eye.click()
    await expect(secret).toHaveAttribute('type', 'password')
    await submit.click()
    await expect(page.getByRole('alert')).toContainText('账号或密码错误')
    await expect(overview).toBeHidden()
    await checkPage()

    const first = await login(true)
    await expect(page.getByText('暂无请求', { exact: true })).toBeVisible()
    await checkPage('overview')
    await page.reload()
    await expect(account).toBeVisible()
    await expect(secret).toHaveValue('')
    await expect(overview).toBeHidden()

    const authorization = await login()
    expect(authorization === first).toBe(false)
    await page.getByLabel('退出登录').click()
    await expect(secret).toHaveValue('')
    await expect(overview).toBeHidden()
    await checkPage()
    const replay = () => request.get(statusPath, { headers: { authorization } })
    await expect.poll(async () => (await replay()).status()).toBe(401)
  })
}

test('sign-in layout stays usable in a narrow panel and on tablets', async ({ page }) => {
  await page.goto('/admin/')
  const submit = page.getByRole('button', { name: '登录', exact: true })
  for (const [width, height] of [[320, 640], [768, 1024], [1024, 720], [1280, 720]]) {
    await page.setViewportSize({ width, height })
    await expect(submit).toBeInViewport({ ratio: 1 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
    if (process.env.SNAPSHOT_DIR) {
      await page.screenshot({
        path: `${process.env.SNAPSHOT_DIR}/account-sign-in-${width}.png`,
        animations: 'disabled',
      })
    }
  }
})

test('compact dashboard navigation and sign-out', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 768 })
  await page.goto('/admin/')
  await page.getByLabel('账号', { exact: true }).fill(username)
  await page.getByLabel('密码', { exact: true }).fill(password)
  await page.getByRole('button', { name: '登录', exact: true }).click()
  const toggle = page.getByRole('button', { name: '切换侧栏' })
  const logout = page.getByLabel('退出登录')
  await toggle.click()
  await expect(page.locator('[data-collapsible="icon"]')).toBeVisible()
  await expect(logout).toBeInViewport()
  await page.getByRole('button', { name: /^工作实例/ }).click()
  await expect(page).toHaveURL(/workers/)
  await expect(page.getByLabel('搜索工作实例')).toBeVisible()
  if (process.env.SNAPSHOT_DIR) {
    await page.screenshot({
      path: `${process.env.SNAPSHOT_DIR}/collapsed.png`,
      animations: 'disabled',
    })
  }
  await toggle.click()
  await expect(page.getByRole('button', { name: /^席位/ })).toBeVisible()
  await page.setViewportSize({ width: 320, height: 640 })
  await expect(logout).toBeInViewport({ ratio: 1 })
  await logout.click()
  await expect(page.getByLabel('账号', { exact: true })).toHaveValue('')
})
