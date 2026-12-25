// Synthetic browser smoke tests. Run against a built SPA preview, not production.
// All /api requests are intercepted; no real files, Telegram or credentials.
import { chromium } from 'playwright'
import assert from 'node:assert/strict'

const base = process.env.DRIVECLOUD_SMOKE_URL || 'http://127.0.0.1:4175'
const browser = await chromium.launch({
  ...(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {}),
  args: ['--no-sandbox', '--disable-dev-shm-usage'],
})
const file = {
  id: 1, filename: 'Audit synthetic file.txt', path: '/', size: 100,
  mime_type: 'text/plain', is_folder: false, owner: 'audit',
  created_at: '2026-01-01T00:00:00Z', share_views: 0, share_downloads: 0,
}
let checks = 0
try {
  for (const viewport of [
    { width: 1440, height: 900 },
    { width: 390, height: 844 },
  ]) {
    const context = await browser.newContext({ viewport, locale: 'vi-VN' })
    const page = await context.newPage()
    const errors = []
    page.on('pageerror', e => errors.push(e.message))
    await page.route('**/api/**', async route => {
      const { pathname } = new URL(route.request().url())
      let data = {}
      if (pathname === '/api/system/status') {
        data = { admin_exists: true, ready: true, authenticated: true, is_admin: true }
      } else if (pathname === '/api/files') {
        data = { files: [file], storage_used: 100 }
      } else if (pathname === '/api/search') {
        data = { files: [file], total: 1, truncated: false, query: 'Audit' }
      } else if (['/api/trash', '/api/shares'].includes(pathname)) {
        data = { files: [] }
      } else if (pathname === '/api/users' || pathname === '/api/tasks') {
        data = []
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) })
    })
    for (const path of ['/', '/shared', '/trash']) {
      await page.goto(base + path)
      await page.locator('main').waitFor({ state: 'attached' })
      if (path === '/') {
        await page.getByText(file.filename, { exact: true }).first().waitFor()
        checks++
      }
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)
      assert(overflow <= 1, `${viewport.width}px ${path}: horizontal overflow ${overflow}px`)
      checks++
      assert(page.url().endsWith(path), `unexpected route ${page.url()}`)
      checks++
    }
    assert.deepEqual(errors, [], `page exceptions at ${viewport.width}px`)
    checks++
    await context.close()
  }
  for (const [status, expected] of [
    [{ admin_exists: false, ready: false, authenticated: false }, '/v2/setup'],
    [{ admin_exists: true, ready: true, authenticated: false }, '/v2/login'],
  ]) {
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } })
    const page = await context.newPage()
    await page.route('**/api/**', route =>
      route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(status) }))
    await page.goto(base + '/')
    await page.waitForURL(url => url.pathname === expected)
    checks++
    await context.close()
  }
  console.log(`PASS: ${checks} synthetic SPA browser assertions`)
} finally {
  await browser.close()
}
