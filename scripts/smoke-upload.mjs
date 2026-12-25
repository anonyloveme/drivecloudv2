// Synthetic browser test of the built SPA upload queue. No Telegram requests.
import { chromium } from 'playwright'
import assert from 'node:assert/strict'
import { mkdtemp, open, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
const base = process.env.DRIVECLOUD_SMOKE_URL || 'http://127.0.0.1:4175'
const browser = await chromium.launch({
  ...(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {}),
  args: ['--no-sandbox', '--disable-dev-shm-usage'],
})
const sleep = (ms) => new Promise(resolve => setTimeout(resolve, ms))
const json = (route, data, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(data) })
let checks = 0
const fixtureDir = await mkdtemp(join(tmpdir(), 'drive-upload-fixture-'))
try {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' })
  await context.addCookies([{ name: 'csrf_token', value: 'synthetic-test-token', url: base }])
  const page = await context.newPage()
  await page.addInitScript(() => localStorage.setItem('locale', 'en'))
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  const uploadAttempts = new Map()
  let inflight = 0, maxInflight = 0, receiptChecks = 0, cancelCalls = 0
  let resumeFixture = false
  const sentChunkIndices = new Map()
  await page.route('**/api/**', async route => {
    const url = new URL(route.request().url())
    const path = url.pathname
    if (path === '/api/system/status') return json(route, { admin_exists: true, ready: true, authenticated: true, is_admin: true })
    if (path === '/api/files') return json(route, { files: [], storage_used: 0 })
    if (path === '/api/tasks') return json(route, { tasks: {} })
    if (path === '/api/users') return json(route, [])
    if (path === '/api/upload/check-exists') return json(route, { existing: [] })
    if (path.startsWith('/api/upload/check/')) {
      receiptChecks++
      return json(route, { chunks: resumeFixture ? [0] : [] })
    }
    if (path === '/api/cancel_upload') {
      cancelCalls++
      return json(route, { status: 'cancelled' })
    }
    if (path === '/api/upload') {
      const body = route.request().postDataBuffer().toString('utf8')
      // These tests send short plaintext fixtures only.
      const name = /name="filename"\r\n\r\n([^\r\n]+)/.exec(body)?.[1]
      assert(name, 'multipart includes declared filename')
      uploadAttempts.set(name, (uploadAttempts.get(name) || 0) + 1)
      const idx = /name="chunk_index"\r\n\r\n([^\r\n]+)/.exec(body)?.[1]
      sentChunkIndices.set(name, [...(sentChunkIndices.get(name) || []), Number(idx)])
      inflight++
      maxInflight = Math.max(maxInflight, inflight)
      try {
        await sleep(name === 'cancel.txt' ? 1500 : 300)
        if (name === 'cancel.txt') {
          // The abort may have closed the browser connection already.
          try { await json(route, { status: 'done', file_id: 123 }) } catch {}
          return
        }
        if (name === 'retry.txt' && uploadAttempts.get(name) === 1) {
          return json(route, { error: 'synthetic interruption' }, 503)
        }
        return json(route, { status: 'done', file_id: 123 })
      } finally {
        inflight--
      }
    }
    return json(route, {})
  })
  await page.goto(base)
  const input = page.locator('input[type=file][multiple]:not([webkitdirectory])').first()
  await input.waitFor({ state: 'attached' })
  const file = name => ({ name, mimeType: 'text/plain', buffer: Buffer.from('synthetic file') })
  // Upload separately while the first upload is still in-flight.
  await input.setInputFiles(file('retry.txt'))
  await page.waitForFunction(() => document.body.textContent.includes('retry.txt'))
  await input.setInputFiles(file('second.txt'))
  // Retry automatically on transient 503. Queue must send only one request at a time.
  await page.waitForFunction(() => (document.body.textContent.match(/Done/g) || []).length >= 2, undefined, { timeout: 15000 }).catch(async err => { console.error('upload page:', (await page.locator('body').innerText()).slice(-2500), 'attempts', Array.from(uploadAttempts), 'errors', errors, 'receiptChecks', receiptChecks); throw err })
  assert.equal(uploadAttempts.get('retry.txt'), 2)
  checks++
  assert.equal(uploadAttempts.get('second.txt'), 1)
  checks++
  assert.equal(maxInflight, 1)
  checks++
  assert.equal(receiptChecks, 2)
  checks++
  // Receipt [0] says a prior 50 MiB chunk exists. Only the missing tail should
  // be sent, not another 50 MiB request. File bytes are synthetic zeros.
  resumeFixture = true
  const fixture = join(fixtureDir, 'resume.bin')
  const f = await open(fixture, 'w')
  await f.truncate(50 * 1024 * 1024 + 4)
  await f.close()
  await input.setInputFiles(fixture)
  await page.waitForFunction(() => (document.body.textContent.match(/Done/g) || []).length >= 3, undefined, { timeout: 15000 })
  assert.deepEqual(sentChunkIndices.get('resume.bin'), [1])
  checks++
  assert.equal(uploadAttempts.get('resume.bin'), 1)
  checks++
  resumeFixture = false

  // Cancel a file during the phase-A request. A late HTTP response must not
  // resurrect the row as done or trigger further network requests.
  await input.setInputFiles(file('cancel.txt'))
  for (let i=0; i<60 && !uploadAttempts.has('cancel.txt'); i++) await sleep(50)
  assert.equal(uploadAttempts.get('cancel.txt'), 1)
  await page.getByTitle('Cancel', { exact:true }).click()
  await page.waitForFunction(() => document.body.textContent.includes('Cancelled'))
  await sleep(1800)
  assert.equal(cancelCalls, 1)
  checks++
  assert.equal(uploadAttempts.get('cancel.txt'), 1)
  checks++
  assert((await page.locator('body').innerText()).includes('Cancelled'))
  checks++
  assert.deepEqual(errors, [])
  checks++
  console.log(`PASS: ${checks} synthetic upload browser assertions (retry, sequential queue, persisted receipt resume, cancellation, no exception)`)
  await context.close()
} finally {
  await browser.close()
  await rm(fixtureDir, { recursive: true, force: true })
}
