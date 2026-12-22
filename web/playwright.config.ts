import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  use: {
    baseURL: `http://127.0.0.1:${Number(process.env.NORA_DEMO_PORT ?? 8181)}`,
    channel: process.env.BROWSER_CHANNEL || undefined,
  },
  workers: 1,
})
