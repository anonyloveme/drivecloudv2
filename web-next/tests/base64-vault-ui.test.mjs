import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readFileSync } from 'node:fs'
import { parse } from '@vue/compiler-sfc'
import {
  MAX_VAULT_BYTES,
  VAULT_ROOT,
  parseVaultAsset,
  parseVaultInventory,
  validVaultID,
  assetPath,
  downloadPath,
  readCsrfCookie,
  sameOriginPath,
  vaultErrorCode,
  startRawUpload,
  isPending,
  isDownloadable,
  isDeletable,
  needsReconciliation,
  percent,
} from '../src/features/tools/lib/vaultContracts.ts'
const id = '00000000-0000-4000-8000-000000000001'
const asset = {
  id,
  name: 'Ảnh 🎄.bin',
  mime: 'application/octet-stream',
  size: 3,
  sha256: 'a'.repeat(64),
  state: 'ready',
  received: 3,
  stored: 3,
  created_unix: 1700000000,
  updated_unix: 1700000001,
  deletion_blocked: false,
}
const inventory = {
  items: [asset],
  max_bytes: MAX_VAULT_BYTES,
  owner_quota: 500 * 1024 * 1024,
  max_assets: 20,
  retention: 'until_deleted',
}
const errCode = (fn, code) => assert.throws(fn, (e) => e.code === code)
const rejectCode = (p, code) => assert.rejects(p, (e) => e.code === code)
test('inventory validates bounded fields and projects only owner-visible metadata', () => {
  const a = parseVaultAsset({
    ...asset,
    owner_scope: 'secret',
    storage_scope: 'secret',
    marker: 'secret',
    message_id: 11,
    document_id: 22,
  })
  assert.deepEqual(a, asset)
  assert.deepEqual(parseVaultInventory(inventory), inventory)
  assert.equal(parseVaultAsset({ ...asset, size: 0, received: 0, stored: 0 }).size, 0)
  for (const invalid of [
    { ...asset, id: '../file' },
    { ...asset, size: MAX_VAULT_BYTES + 1 },
    { ...asset, received: 4 },
    { ...asset, stored: -1 },
    { ...asset, sha256: 'no' },
    { ...asset, state: 'fake' },
    { ...asset, state: 'ready', stored: 2 },
    { ...asset, name: '' },
    { ...asset, received: NaN },
  ]) {
    errCode(() => parseVaultAsset(invalid), 'invalid_response')
  }
  errCode(() => parseVaultInventory({ ...inventory, items: [asset, asset] }), 'invalid_response')
  errCode(
    () => parseVaultInventory({ ...inventory, retention: 'forever-public' }),
    'invalid_response',
  )
  errCode(
    () => parseVaultInventory({ ...inventory, max_bytes: MAX_VAULT_BYTES + 1 }),
    'invalid_response',
  )
})
test('fixed same-origin paths and three allowed download outputs', () => {
  assert(validVaultID(id))
  assert.equal(assetPath(id), VAULT_ROOT + '/' + id)
  for (const fmt of ['raw', 'dataurl', 'packet'])
    assert.equal(downloadPath(id, fmt), VAULT_ROOT + '/download/' + id + '?format=' + fmt)
  for (const bad of ['../foo', 'https://evil.test', 'abc?x=1', '%2F', id + '/../'])
    errCode(() => assetPath(bad), 'invalid_input')
  errCode(() => downloadPath(id, '../other'), 'invalid_input')
  assert.equal(
    sameOriginPath(assetPath(id) + '/content', 'https://storage.test'),
    assetPath(id) + '/content',
  )
  errCode(
    () => sameOriginPath('https://evil.test' + assetPath(id), 'https://storage.test'),
    'invalid_input',
  )
  errCode(
    () => sameOriginPath('/api/tools/base64/vault/../files', 'https://storage.test'),
    'invalid_input',
  )
})
test('CSRF cookie parsed exactly; only static error strings, numeric progress clamps', () => {
  assert.equal(
    readCsrfCookie('other=secret; csrf_token=abc%2D123; session_token=sensitive'),
    'abc-123',
  )
  assert.equal(readCsrfCookie('fake_csrf_token=bad'), null)
  assert.equal(readCsrfCookie('csrf_token=%0D%0Aevil'), null)
  assert.equal(readCsrfCookie('csrf_token=%ZZ'), null)
  assert.equal(vaultErrorCode({ status: 403, body: { error: 'csrf token invalid' } }), 'csrf')
  assert.equal(vaultErrorCode({ status: 401, body: { error: 'private raw path' } }), 'unauthorized')
  assert.equal(
    vaultErrorCode({ status: 409, body: { error: 'reconciliation_required' } }),
    'reconciliation_required',
  )
  assert.equal(vaultErrorCode({ status: 500, body: { error: 'secret' } }), 'vault_failed')
  assert.equal(percent(200, 100), 100)
  assert.equal(percent(-1, 100), 0)
  assert.equal(percent(0, 0), 0)
  assert.equal(percent(0, 0, true), 100)
})
test('state gates never offer unknown downloads or direct deletion of active work', () => {
  for (const state of ['reserved', 'receiving', 'storing']) {
    assert(isPending(state))
    assert(!isDownloadable(state))
    assert(!isDeletable(state))
  }
  for (const state of ['failed', 'cancelled', 'uncertain', 'delete_pending']) {
    assert(!isDownloadable(state))
    assert(isDeletable(state))
  }
  assert(isDownloadable('ready'))
  assert(isDeletable('ready'))
  assert(needsReconciliation('uncertain'))
  assert(needsReconciliation('delete_pending'))
  assert(!needsReconciliation('ready'))
})
class FakeXHR {
  constructor() {
    this.upload = {}
    this.headers = {}
    this.sendCount = 0
    this.aborted = false
  }
  open(method, url, async) {
    this.method = method
    this.url = url
    this.async = async
  }
  setRequestHeader(k, v) {
    this.headers[k] = v
  }
  send(blob) {
    this.sent = blob
    this.sendCount++
  }
  abort() {
    this.aborted = true
    this.onabort?.()
  }
  result(status, response) {
    this.status = status
    this.response = response
    this.onload?.()
  }
}
const uploadOptions = (xhr, file = new Blob(['abc']), onProgress = () => {}) => ({
  origin: 'https://storage.test',
  cookie: 'csrf_token=fixture;session_token=never-copy',
  id,
  file,
  onProgress,
  makeXHR: () => xhr,
})
test('raw XHR posts chosen bytes once, same-origin exact CSRF, real progress and verified state', async () => {
  const xhr = new FakeXHR(),
    progress = [],
    blob = new Blob(['abc'])
  const handle = startRawUpload(uploadOptions(xhr, blob, (n) => progress.push(n)))
  assert.equal(xhr.method, 'PUT')
  assert.equal(xhr.url, assetPath(id) + '/content')
  assert.equal(xhr.sent, blob)
  assert.equal(xhr.sendCount, 1)
  assert.equal(xhr.headers['X-CSRF-Token'], 'fixture')
  assert.equal(xhr.headers['Content-Type'], 'application/octet-stream')
  assert(!JSON.stringify(xhr.headers).includes('never-copy'))
  xhr.upload.onprogress({ loaded: 1 })
  xhr.upload.onprogress({ loaded: 3 })
  assert.deepEqual(progress, [1, 3])
  xhr.result(200, asset)
  assert.deepEqual(await handle.promise, asset)
  handle.abort()
  assert.equal(xhr.aborted, false)
})
test('ambiguous network error, bad response, abort never auto retry or report ready', async () => {
  for (const [status, body, code] of [
    [503, { error: 'storage_unavailable' }, 'storage_unavailable'],
    [200, { ...asset, id: 'ffffffff-ffff-4fff-8fff-ffffffffffff' }, 'invalid_response'],
    [200, { ...asset, state: 'uncertain' }, 'invalid_response'],
    [200, null, 'invalid_response'],
  ]) {
    const xhr = new FakeXHR(),
      h = startRawUpload(uploadOptions(xhr))
    xhr.result(status, body)
    await rejectCode(h.promise, code)
    assert.equal(xhr.sendCount, 1)
  }
  const x = new FakeXHR(),
    h = startRawUpload(uploadOptions(x))
  x.onerror()
  await rejectCode(h.promise, 'network')
  assert.equal(x.sendCount, 1)
  const y = new FakeXHR(),
    h2 = startRawUpload(uploadOptions(y))
  h2.abort()
  await rejectCode(h2.promise, 'vault_cancelled')
  assert.equal(y.sendCount, 1)
  errCode(
    () => startRawUpload({ ...uploadOptions(new FakeXHR()), cookie: 'session_token=secret' }),
    'csrf',
  )
})
test('workspace is additive, fluid, bilingual, explicit Telegram access and reconciliation UI', () => {
  const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8')
  const workspace = read('../src/features/tools/views/Base64WorkspaceView.vue')
  const view = read('../src/features/tools/views/Base64VaultView.vue')
  const client = read('../src/features/tools/lib/vaultClient.ts')
  const router = read('../src/app/router.ts')
  const local = read('../src/features/tools/views/Base64ToolView.vue')
  for (const [name, content] of [
    ['workspace', workspace],
    ['vault', view],
    ['local', local],
  ]) {
    assert.equal(parse(content, { filename: name + '.vue' }).errors.length, 0)
    assert(!/v-html\s*=|innerHTML\s*=|localStorage|sessionStorage|indexedDB/.test(content))
  }
  assert(router.includes("import('@/features/tools/views/Base64WorkspaceView.vue')"))
  assert(workspace.includes('On this device'))
  assert(workspace.includes('Trên thiết bị'))
  assert(workspace.includes('Base64VaultView'))
  assert(workspace.includes('onBeforeRouteLeave'))
  assert(workspace.includes('v-show='))
  for (const needle of [
    'Telegram storage group',
    'nhóm Telegram lưu trữ',
    'not Telegram-level privacy or encryption',
    'không đồng nghĩa riêng tư ở Telegram',
    'reconcileAction',
    'Đối soát',
    'Download code',
    'Tải mã xuống',
    'Pause/resume',
    'tạm dừng/tiếp tục',
    'min-height:44px',
    'downloadPath(a.id',
    'beforeunload',
    'received',
    'stored',
    'confirmID',
  ]) {
    assert(view.replaceAll(' ', '').includes(needle.replaceAll(' ', '')), needle)
  }
  assert(client.replaceAll(' ', '').includes("assetPath(id)+'/reconcile'"))
  assert(!/base64svc|https?:\/\//.test(client))
})
