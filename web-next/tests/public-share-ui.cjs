const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')
const ts = require('typescript')
const { parse } = require('@vue/compiler-sfc')

const root = path.join(__dirname, '..')
const read = (file) => fs.readFileSync(path.join(root, file), 'utf8')
function loadModule(file, globals = {}) {
  const context = { exports: {}, ...globals }
  vm.runInNewContext(ts.transpile(read(file), { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 }), context)
  return context.exports
}
const plain = (value) => JSON.parse(JSON.stringify(value))
const viewer = loadModule('src/features/media/utils/fileType.ts')
const util = loadModule('src/features/public-share/utils/publicShare.ts', { require: () => viewer })
assert.equal(util.virtualFolderPath([]), '/')
assert.equal(util.virtualFolderPath(['Ảnh 2026', 'Du lịch']), '/Ảnh 2026/Du lịch')
for (const segment of ['..', '.', '/outside', 'x/y', 'x\\y', '', 'nul\0']) assert.equal(util.virtualFolderPath([segment]), null)
assert.equal(util.foldSearch('  TỆP  Đẹp '), 'tep  dep')
assert.equal(util.formatSharedBytes(78, 'vi'), '78 B')
assert.equal(util.formatSharedBytes(1024, 'en'), '1 KiB')
assert.equal(util.formatSharedDate('invalid', 'en'), '')
assert.equal(util.failureFor(410), 'expired')
assert.equal(util.failureFor(404), 'unavailable')
assert.equal(util.failureFor(403), 'access_denied')
assert.equal(util.failureFor(429), 'rate_limited')
assert.equal(util.previewKind('image/png', 'test.png'), 'image')
assert.equal(util.previewKind('application/octet-stream', 'test.exe'), null)

const calls = []
let response
const api = loadModule('src/features/public-share/api/sharePublicApi.ts', {
  URLSearchParams,
  fetch: async (url, options) => { calls.push({ url, options }); return response },
})
function reply(status, data) {
  response = { status, ok: status >= 200 && status < 300, json: async () => data }
}
const unsafe = { id: 7, filename: 'A.png', size: 78, created_at: '2026-12-25T00:00:00Z', is_folder: false, mime_type: 'image/png', has_thumb: true, path: '/owner/private', thumb_path: 'private path', message_id: 42, owner: 'someone', share_token: 'hidden' }
assert.deepEqual(plain(api.normalizeSharedFile(unsafe)), {
  id: 7, filename: 'A.png', size: 78, created_at: '2026-12-25T00:00:00Z', is_folder: false, mime_type: 'image/png', has_thumb: true,
})
assert.throws(() => api.normalizeSharedFile({ ...unsafe, id: -1 }))
assert.equal(api.shareFolderDownloadUrl('token', '/Ảnh 2026'), '/s/token/zip?path=%2F%E1%BA%A2nh%202026')
assert.equal(api.shareFolderDownloadUrl('a/b', '/'), '/s/a%2Fb/zip')
assert.equal(api.shareFileDownloadUrl('token', 7), '/s/token/file/7/dl')

async function run() {
  reply(200, { filename: 'Shared', size: 0, is_folder: true, has_thumb: false, mime_type: null })
  assert.equal((await api.getShareMeta('token')).isFolder, true)
  assert.equal(calls.at(-1).url, '/s/token/meta')
  assert.equal(calls.at(-1).options.cache, 'no-store')
  reply(200, { filename: 'Only file', size: 78, is_folder: false, has_thumb: false })
  assert.equal((await api.getShareMeta('token')).isFolder, false)
  reply(200, { name: 'Shared', is_folder: true, files: [unsafe], total_size: 78 })
  const listing = await api.fetchSharedFolderFiles('token', '/Ảnh 2026')
  assert.equal(listing.files.length, 1)
  assert.equal('path' in listing.files[0], false)
  assert.equal(calls.at(-1).url, '/s/token/api/files?path=%2F%E1%BA%A2nh%202026')
  reply(200, { name: 'Shared', files: null, total_size: 0 })
  assert.equal((await api.fetchSharedFolderFiles('token')).files.length, 0)
  for (const status of [401, 403, 404, 410, 429, 500]) {
    reply(status, {})
    await assert.rejects(api.getShareMeta('token'), (error) => error.status === status)
  }
  reply(200, { status: 'ok' })
  await api.verifySharePassword('token', 'test-only')
  assert.equal(calls.at(-1).options.method, 'POST')
  assert.equal(calls.at(-1).options.credentials, 'same-origin')
  assert.equal(calls.at(-1).options.body.get('password'), 'test-only')
  reply(401, {})
  await assert.rejects(api.verifySharePassword('token', 'wrong'), (error) => error.error === 'incorrect_password')

  const en = JSON.parse(read('src/locales/en.json')).public_share
  const vi = JSON.parse(read('src/locales/vi.json')).public_share
  assert.deepEqual(Object.keys(en).sort(), Object.keys(vi).sort())
  const params = (value) => [...value.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort()
  for (const key of Object.keys(en)) assert.deepEqual(params(en[key]), params(vi[key]), key)
  for (const file of [
    'src/features/public-share/views/SharePageView.vue',
    'src/features/public-share/components/PublicFileArt.vue',
    'src/features/public-share/components/PublicPreviewDialog.vue',
  ]) {
    const content = read(file)
    assert.equal(parse(content).errors.length, 0, file)
    for (const match of content.matchAll(/t\(['"]public_share\.([\w]+)['"]/g)) assert.ok(en[match[1]] && vi[match[1]], 'Missing translation ' + match[1])
  }
  const view = read('src/features/public-share/views/SharePageView.vue')
  assert.match(view, /getShareMeta\(linkToken[\s\S]*?if \(info\.isFolder\)[\s\S]*?fetchSharedFolderFiles\(linkToken/)
  assert.ok(!view.includes('AppSidebar') && !view.includes('RouterLink') && !view.includes('My Files') && !view.includes('/api/folders'))
  assert.ok(view.includes('virtualFolderPath(next)') && view.includes('controller.signal.aborted'))
  assert.ok(!view.includes('file.path') && !view.includes('thumb_path'))
  assert.equal(vi.unlock, 'Mở liên kết')
  assert.equal(vi.item_count, '{count} mục')
  console.log('PASS: scoped path/search/format helpers, safe DTO whitelist, metadata-first contract, encoded public API URLs/statuses, 3 Vue SFCs, ' + Object.keys(en).length + ' bilingual keys; HTTP calls unit-tested with mock responses only')
}
run().catch((error) => { console.error(error); process.exitCode = 1 })
