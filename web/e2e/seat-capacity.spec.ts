import { basename } from 'node:path'
import { expect, test, type Page } from '@playwright/test'

// Exercise the built console against an isolated status feed. Older gateways
// omit managed entirely. Only the boolean true authorizes an edit control.
async function openSeats(page: Page, seat: { managed: boolean; capacity: number }) {
  await page.route('**/*', route => route.abort())
  await page.route('**/admin/', route => route.fulfill({ path: 'dist/index.html' }))
  await page.route('**/admin/favicon.svg', route => route.fulfill({ path: 'dist/favicon.svg' }))
  await page.route('**/admin/assets/*', route => route.fulfill({
    path: 'dist/assets/' + basename(new URL(route.request().url()).pathname),
  }))
  await page.route('**/admin/api/auth', route => route.fulfill({ json: { mode: 'token' } }))
  await page.route('**/admin/api/status', route => route.fulfill({ json: {
    workers: [],
    seats: [
      { id: 'team-a', active: 2, ...seat },
      { id: 'static', capacity: 1, managed: false },
      { id: 'legacy', capacity: 1 },
      { id: 'invalid', capacity: 1, managed: 'true' },
    ],
  } }))
  await page.goto('/admin/#/seats')
  await page.getByPlaceholder('运维令牌').fill('test-only')
  await page.keyboard.press('Enter')
  const edit = page.getByRole('button', { name: '调整 team-a 的并发上限' })
  await expect(edit).toBeVisible()
  await expect(page.getByRole('button', { name: /^调整 .* 的并发上限$/ })).toHaveCount(1)
  const dialog = page.getByRole('dialog')
  const capacity = dialog.getByLabel('并发上限', { exact: true })
  const save = dialog.getByRole('button', { name: '保存', exact: true })
  return { edit, dialog, capacity, save }
}

for (const width of [1440, 390]) {
  test(`managed seat capacity can shrink and grow at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 })
    const seat = { managed: true, capacity: 3 }
    const { edit, dialog, capacity, save } = await openSeats(page, seat)
    const writes: unknown[] = []
    await page.route('**/admin/api/seats/team-a/capacity', async route => {
      expect(route.request().method()).toBe('PUT')
      const body = route.request().postDataJSON()
      writes.push(body)
      seat.capacity = body.capacity
      await route.fulfill({ status: 204 })
    })
    if (process.env.SNAPSHOT_DIR) await page.screenshot({ path: `${process.env.SNAPSHOT_DIR}/seats-${width}.png` })
    await edit.click()
    await expect(page).toHaveURL(/#\/seats$/)
    await expect(dialog.getByLabel('席位 ID')).toBeDisabled()
    await expect(capacity).toHaveValue('3')
    await expect(save).toBeDisabled()
    if (process.env.SNAPSHOT_DIR) await page.screenshot({
      path: `${process.env.SNAPSHOT_DIR}/seat-edit-${width}.png`, animations: 'disabled',
    })
    for (const value of ['0', '1.5', '65537']) {
      await capacity.fill(value)
      await save.click()
      await expect(capacity).toHaveAttribute('aria-invalid', 'true')
      await expect(capacity).toBeFocused()
    }
    expect(writes).toHaveLength(0)
    for (const value of [1, 65536]) {
      if (value !== 1) await edit.click()
      const before = seat.capacity
      await capacity.fill(String(value))
      await save.click()
      await expect(dialog).toBeHidden()
      await expect(edit).toBeFocused()
      await expect(page.getByRole('status')).toContainText(`并发上限调至 ${value}`)
      expect(writes.at(-1)).toEqual({ capacity: value, expected_capacity: before })
      await expect(page.getByText(`总并发 2 / ${(value + 3).toLocaleString('zh-CN')}`)).toBeVisible()
    }
    expect(writes).toHaveLength(2)
    await page.getByRole('button', { name: '新建席位' }).click()
    await expect(dialog.getByLabel('席位 ID')).toBeEditable()
    await expect(dialog.getByLabel('席位 ID')).toHaveValue('')
    await expect(capacity).toHaveValue('1')
    await dialog.getByLabel('席位 ID').fill('team-a')
    await dialog.getByRole('button', { name: '创建' }).click()
    await expect(dialog.getByRole('alert')).toContainText('席位已存在')
    await page.route('**/admin/api/seats', async route => {
      expect(route.request().method()).toBe('POST')
      expect(route.request().postDataJSON()).toEqual({ id: 'team-b', capacity: 1 })
      await route.fulfill({ status: 201 })
    })
    await dialog.getByLabel('席位 ID').fill('team-b')
    await dialog.getByRole('button', { name: '创建' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('status')).toContainText('已创建席位 team-b')
    await page.getByRole('button', { name: 'team-a', exact: true }).click()
    await expect(page).toHaveURL(/#\/workers$/)
  })
}

test('a concurrent capacity change or removed seat requires a fresh edit', async ({ page }) => {
  const seat = { managed: true, capacity: 2 }
  const { edit, dialog, capacity, save } = await openSeats(page, seat)
  const writes: unknown[] = []
  await page.route('**/admin/api/seats/team-a/capacity', async route => {
    writes.push(route.request().postDataJSON())
    if (writes.length === 1) {
      seat.capacity = 4
      await route.fulfill({ status: 409 })
    } else {
      seat.managed = false
      await route.fulfill({ status: 404 })
    }
  })
  for (const [before, warning] of [[2, '并发上限已变更'], [4, '不再允许修改']] as const) {
    await edit.click()
    await expect(capacity).toHaveValue(String(before))
    await capacity.fill('5')
    await save.click()
    await expect(dialog.getByRole('alert')).toContainText(warning)
    await expect(save).toBeDisabled()
    expect(writes.at(-1)).toEqual({ capacity: 5, expected_capacity: before })
    await dialog.getByRole('button', { name: '取消' }).click()
    await expect(dialog).toBeHidden()
  }
  await expect(edit).toHaveCount(0)
  expect(writes).toHaveLength(2)
})

test('a status poll cannot change the expected limit of an open draft', async ({ page }) => {
  const seat = { managed: true, capacity: 3 }
  const { edit, dialog, capacity, save } = await openSeats(page, seat)
  await edit.click()
  await capacity.fill('7')
  seat.capacity = 5
  await expect(dialog.getByRole('alert')).toContainText('席位状态已变更', { timeout: 8000 })
  await expect(capacity).toHaveValue('7')
  await expect(save).toBeDisabled()
  await page.keyboard.press('Escape')
  await edit.click()
  await expect(capacity).toHaveValue('5')
})
