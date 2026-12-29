import { basename } from 'node:path'
import { expect, test, type Page } from '@playwright/test'

// Use the built console without a running gateway or any credentials.
const now = Date.now()
const worker = {
  kind: 'runner', seat: 'team-a', provider: 'codex', auth_mode: 'subscription', protocol: 'responses',
  connection: 'reverse', capacity: 1, healthy: true, online: true, last_seen: new Date(now).toISOString(),
  account: { checked_at: Math.floor(now / 1000), login: 'verified', allowed: true, listed: true },
}
const base = {
  storage: 'memory', queued: 0, queue_limit: 8, completed: 0, failed: 0,
  seats: [{ id: 'team-a', capacity: 4, active: 0, paused: true, paused_providers: ['codex'] }],
  workers: ['one', 'two', 'three'].map(id => ({ ...worker, id, model: 'gpt', models: ['gpt'] })),
  pending: ['spare-1', 'spare-2'].map(id => ({ ...worker, id, model: 'gpt', models: ['gpt'] })),
  projects: [],
  keys: [{ id: 'key_1', name: 'Laptop', seat: 'team-a', created_at: new Date(now).toISOString() }],
  channels: [],
}

async function open(page: Page, route: string, respond = () => base as object) {
  await page.route('**/*', r => r.abort())
  await page.route('**/admin/', r => r.fulfill({ path: 'dist/index.html' }))
  await page.route('**/admin/assets/*', r =>
    r.fulfill({ path: 'dist/assets/' + basename(new URL(r.request().url()).pathname) }))
  await page.route('**/admin/api/auth', r => r.fulfill({ json: { mode: 'token' } }))
  // A disabled control only loses focus once it has been painted, so answer like a network would.
  await page.route('**/admin/api/status', async r => {
    await new Promise(resolve => setTimeout(resolve, 60))
    await r.fulfill({ json: respond() })
  })
  await page.goto('/admin/#/' + route)
  await page.getByPlaceholder('运维令牌').fill('test-only')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('button', { name: '退出登录' })).toBeVisible()
}

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true })

test('closing a dialog returns focus to the control that opened it', async ({ page }) => {
  await open(page, 'workers')
  for (const name of ['排空 three', '查看 two 详情', '恢复订阅']) {
    await button(page, name).focus()
    await page.keyboard.press('Enter')
    await expect(page.locator('[role=dialog], [role=alertdialog]')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(button(page, name)).toBeFocused()
  }

  // Closing the inner confirmation goes back to the sheet, and the sheet back to the row.
  await button(page, '查看 one 详情').press('Enter')
  await button(page, '排空实例').press('Enter')
  await expect(button(page, '取消')).toBeFocused()
  // Escape belongs to the sheet until the confirmation has settled on top of it.
  await page.getByRole('alertdialog').evaluate(element =>
    Promise.all(element.getAnimations().map(animation => animation.finished)))
  await page.keyboard.press('Escape')
  await expect(button(page, '排空实例')).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(button(page, '查看 one 详情')).toBeFocused()
})

test('focus moves to the content when the opener is gone', async ({ page }) => {
  let paused = true
  await open(page, 'keys', () => paused ? base : { ...base, seats: [{ id: 'team-a', capacity: 4, active: 0 }] })
  await page.route('**/admin/api/seats/**', r => {
    paused = false
    return r.fulfill({ json: { id: 'team-a', paused: false } })
  })
  const status = page.getByRole('status')
  await expect(status).toBeAttached()
  await expect(status).toBeEmpty()
  await button(page, '恢复订阅').press('Enter')
  await page.getByRole('alertdialog').or(page.getByRole('dialog')).getByRole('button', { name: /恢复/ }).press('Enter')
  await expect(status).toContainText('已恢复')
  await expect(page.locator('#main')).toBeFocused()
})

test('background polling leaves the refresh button alone', async ({ page }) => {
  await open(page, 'seats')
  const refresh = button(page, '刷新')
  await refresh.press('Enter')
  await expect(refresh).toBeFocused()
  await expect(refresh).toHaveAttribute('aria-disabled', 'false')
  await refresh.evaluate(element => {
    new MutationObserver(() => element.setAttribute('data-touched', '')).observe(element, {
      attributes: true, attributeFilter: ['disabled', 'aria-disabled'],
    })
  })
  await page.waitForResponse('**/admin/api/status', { timeout: 8_000 })
  await page.waitForTimeout(200)
  await expect(refresh).toBeFocused()
  await expect(refresh).not.toHaveAttribute('data-touched')
})

test('navigation names the page, marks the current entry and can be skipped', async ({ page }) => {
  await open(page, 'workers')
  const nav = page.getByRole('navigation', { name: '主导航' })
  await expect(page).toHaveTitle('工作实例 - NoraAPI')
  await expect(nav.locator('[aria-current=page]')).toContainText('工作实例')
  await expect(nav.getByRole('button', { name: /席位.*有订阅暂停/ })).toBeVisible()
  await nav.getByRole('button', { name: '项目与密钥' }).click()
  await expect(page).toHaveTitle('项目与密钥 - NoraAPI')
  await expect(nav.locator('[aria-current=page]')).toHaveCount(1)
  const skip = page.getByRole('link', { name: '跳到主要内容' })
  await skip.focus()
  await expect(skip).toBeInViewport()
  await page.keyboard.press('Enter')
  await expect(page.locator('#main')).toBeFocused()
  await expect(page).toHaveURL(/#\/keys$/)
  await page.getByRole('button', { name: '退出登录' }).click()
  await expect(page).toHaveTitle('NoraAPI 网关控制台')
})

test('tabs and radios follow the arrow keys, and errors point at their field', async ({ page }) => {
  await open(page, 'workers')
  await page.getByRole('button', { name: /^添加后端/ }).click()
  const dialog = page.getByRole('dialog')
  const tab = (name: string) => dialog.getByRole('tab', { name })
  await expect(tab('待接入')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(dialog.getByRole('radio', { name: 'spare-1' })).toBeFocused()
  await page.keyboard.press('ArrowDown')
  await expect(dialog.getByRole('radio', { name: 'spare-2' })).toBeChecked()
  await page.keyboard.press('Shift+Tab')
  await page.keyboard.press('ArrowRight')
  await expect(tab('新建')).toBeFocused()
  await expect(dialog.getByRole('tabpanel', { name: '新建' })).toBeVisible()
  await page.keyboard.press('Tab')
  await page.keyboard.press('ArrowRight')
  await expect(dialog.getByRole('radio', { name: 'API' })).toBeChecked()

  const id = dialog.getByLabel('后端 ID')
  await button(page, '创建后端').click()
  await expect(id).toBeFocused()
  await expect(id).toHaveAttribute('aria-invalid', 'true')
  await expect(id).toHaveAccessibleDescription(/ID 仅支持/)
  await id.fill('ok')
  await expect(dialog.getByRole('alert')).toHaveCount(0)
  await dialog.getByLabel('提供方').fill('openai')
  await dialog.getByLabel('Base URL').fill('https://api.example.test/v1')
  await dialog.getByLabel('上游密钥').fill('secret')
  await button(page, '添加模型').click()
  await dialog.getByLabel('公开模型', { exact: true }).fill('fast')
  await button(page, '创建后端').click()
  await expect(dialog.getByLabel('公开模型 2')).toBeFocused()
  await expect(dialog.getByLabel('公开模型 2')).toHaveAccessibleDescription(/公开模型需为/)
})

test('small and zoomed screens keep the data-loss warning and dialog controls reachable', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 256 })
  await open(page, 'keys')
  await button(page, '未持久化').click()
  await expect(page.getByRole('tooltip')).toContainText('重启后')
  await page.keyboard.press('Escape')
  await button(page, '新建项目').click()
  const dialog = page.getByRole('dialog')
  const box = await dialog.boundingBox()
  expect(box!.y).toBeGreaterThanOrEqual(0)
  expect(box!.y + box!.height).toBeLessThanOrEqual(256)
  for (const name of ['取消', '关闭']) {
    await dialog.getByRole('button', { name }).scrollIntoViewIfNeeded()
    await expect(dialog.getByRole('button', { name })).toBeInViewport({ ratio: 1 })
  }
})

test('sorted columns say so', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await open(page, 'workers')
  const head = (name: string) => page.getByRole('columnheader', { name })
  await expect(head('最近活动')).toHaveAttribute('aria-sort', 'none')
  await button(page, '最近活动').click()
  await expect(head('最近活动')).toHaveAttribute('aria-sort', 'descending')
  await page.getByRole('button', { name: '实例 / 席位' }).click()
  await expect(head('实例 / 席位')).toHaveAttribute('aria-sort', 'ascending')
  await expect(head('最近活动')).toHaveAttribute('aria-sort', 'none')
})

for (const initial of ['single', 'multiple']) {
  test(`pending backend refresh never switches the ${initial} selection`, async ({ page }) => {
    let pending = initial === 'single' ? base.pending.slice(0, 1) : base.pending
    await open(page, 'workers', () => ({ ...base, pending }))
    await page.getByRole('button', { name: /^添加后端/ }).click()
    const dialog = page.getByRole('dialog')
    const first = dialog.getByRole('radio', { name: 'spare-1' })
    const second = dialog.getByRole('radio', { name: 'spare-2' })
    const confirm = button(page, '确认添加')
    if (initial === 'multiple') await first.click()
    await expect(first).toBeChecked()
    await expect(confirm).toBeEnabled()

    pending = base.pending.slice(1)
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
    await expect(first).toHaveCount(0)
    await expect(second).not.toBeChecked()
    await expect(confirm).toBeDisabled()
    await second.click()
    await expect(confirm).toBeEnabled()
  })
}
