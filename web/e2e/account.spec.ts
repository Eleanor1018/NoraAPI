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
    const search = page.getByLabel('搜索工作实例')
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
    const login = async () => {
      await account.fill(username)
      await secret.fill(password)
      const status = page.waitForResponse(`**${statusPath}`)
      await submit.click()
      const response = await status
      expect(response.status()).toBe(200)
      const auth = (await response.request().headerValue('authorization')) ?? ''
      expect(/^Bearer \S+$/.test(auth)).toBe(true)
      await expect(search).toBeVisible()
      await expect(account).toBeHidden()
      await expect(secret).toBeHidden()
      const text = await page.locator('body').innerText()
      expect([username, password, auth.slice(7)].some((value) => text.includes(value))).toBe(false)
      return auth
    }

    await expect(submit).toBeVisible()
    await expect(account).toHaveValue('')
    await expect(secret).toHaveValue('')
    await expect(secret).toHaveAttribute('type', 'password')
    await checkPage('sign-in')
    await account.fill(username)
    await secret.fill('incorrect preview password')
    await eye.click()
    await expect(secret).toHaveAttribute('type', 'text')
    await eye.click()
    await expect(secret).toHaveAttribute('type', 'password')
    await submit.click()
    await expect(page.getByRole('alert')).toContainText('账号或密码错误')
    await expect(search).toBeHidden()
    await checkPage()

    const first = await login()
    await checkPage('overview')
    await page.reload()
    await expect(account).toBeVisible()
    await expect(secret).toHaveValue('')
    await expect(search).toBeHidden()

    const authorization = await login()
    expect(authorization === first).toBe(false)
    await page.getByLabel('退出登录').click()
    await expect(secret).toHaveValue('')
    await expect(search).toBeHidden()
    await checkPage()
    const replay = () => request.get(statusPath, { headers: { authorization } })
    await expect.poll(async () => (await replay()).status()).toBe(401)
  })
}
