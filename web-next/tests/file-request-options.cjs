const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')
const ts = require('typescript')
const { parse } = require('@vue/compiler-sfc')

const root = path.join(__dirname, '..')
const read = (file) => fs.readFileSync(path.join(root, file), 'utf8')
const source = read('src/features/share/utils/fileRequestOptions.ts')
const context = { exports: {}, TextEncoder }
vm.runInNewContext(ts.transpile(source, { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 }), context)
const q = context.exports
const plain = (value) => JSON.parse(JSON.stringify(value))
const defaults = { hours: q.DEFAULT_REQUEST_HOURS, quota: q.DEFAULT_TOTAL_MIB, customMiB: 1024, maxFileMiB: 50, password: '' }
assert.deepEqual(plain(q.buildCreatePayload(defaults)), { hours: 72, max_mib: 0, max_file_mib: 50, password: '' })
assert.deepEqual(plain(q.DURATION_PRESETS.map((preset) => preset.value)), [24, 72, 168, 720, 0])
for (const value of [0, 24, 72, 168, 720]) {
  assert.deepEqual(plain(q.buildExpiryPayload(value)), { hours: value })
}
for (const value of [null, -1, 1, 721, 24.5, NaN]) assert.throws(() => q.buildExpiryPayload(value))
for (const quota of [1024, 2048, 5120]) assert.equal(q.buildCreatePayload({ ...defaults, quota }).max_mib, quota)
assert.deepEqual(plain(q.buildCreatePayload({ ...defaults, quota: 'custom', customMiB: 8 })), { hours: 72, max_mib: 8, max_file_mib: 8, password: '' })
assert.equal(q.buildCreatePayload({ ...defaults, hours: 0, maxFileMiB: 7 }).max_file_mib, 7)
for (const customMiB of [0, -1, 1.5, NaN, Infinity, q.MAX_TOTAL_MIB + 1]) {
  assert.throws(() => q.buildCreatePayload({ ...defaults, quota: 'custom', customMiB }))
}
assert.throws(() => q.buildCreatePayload({ ...defaults, maxFileMiB: 51 }))
assert.throws(() => q.buildCreatePayload({ ...defaults, password: 'đ'.repeat(37) }))
assert.equal(q.unlimitedTotal({ max_total_bytes: 0, unlimited_total: true }), true)
assert.equal(q.unlimitedTotal({ max_total_bytes: 1024 * 1024 }), false)
assert.equal(q.neverExpires({ expires_unix: 0, never_expires: true }), true)
assert.equal(q.neverExpires({ expires_unix: 2000000000 }), false)
assert.deepEqual(plain(q.requestSize(78)), { value: 78, unit: 'B', invalid: false })
assert.deepEqual(plain(q.requestSize(1024)), { value: 1, unit: 'KiB', invalid: false })
assert.deepEqual(plain(q.requestSize(1048576)), { value: 1, unit: 'MiB', invalid: false })
assert.deepEqual(plain(q.requestSize(1073741824)), { value: 1, unit: 'GiB', invalid: false })

const flatten = (obj, prefix = '') => Object.fromEntries(Object.entries(obj).flatMap(([k,v]) => {
  const name = prefix ? prefix + '.' + k : k
  return typeof v === 'string' ? [[name, v]] : Object.entries(flatten(v, name))
}))
const en = flatten(JSON.parse(read('src/locales/en.json')).file_request)
const vi = flatten(JSON.parse(read('src/locales/vi.json')).file_request)
assert.deepEqual(Object.keys(en).sort(), Object.keys(vi).sort())
for (const [key, value] of Object.entries(en)) {
  const params = (s) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort()
  assert.deepEqual(params(value), params(vi[key]), 'Placeholder mismatch: ' + key)
}

const owner = read('src/features/share/components/FileRequestPanel.vue')
const guest = read('src/features/public-share/views/FileRequestView.vue')
for (const [name, code] of [['owner', owner], ['guest', guest]]) {
  assert.equal(parse(code).errors.length, 0, 'SFC error: ' + name)
  for (const m of code.matchAll(/t\(['"]file_request\.([\w.]+)['"]/g)) {
    if (m[1].endsWith('.')) assert.ok(Object.keys(en).some((k) => k.startsWith(m[1])), 'Missing key group: ' + m[1])
    else assert.ok(en[m[1]] && vi[m[1]], 'Missing key: ' + m[1])
  }
}
assert.ok(owner.includes('id="file-request-form"'))
assert.ok(owner.includes('editingDuration.value = null'))
assert.ok(owner.includes('api.patch<'))
assert.ok(owner.includes('response.token !== item.token'))
assert.ok(owner.includes('...row, expires_unix: response.expires_unix'))
assert.ok(owner.includes('usage_unlimited'))
assert.ok(guest.includes('unlimitedTotal(meta)'))
assert.ok(guest.includes('limit_unlimited'))
assert.match(en['owner.safety_limits'], /50 MiB/)
assert.match(en['owner.safety_limits'], /500/)
assert.match(vi['guest.limit_unlimited'], /500/)
console.log('PASS: default 72h/unlimited, 5 expiry presets incl. never, 3 quota presets/custom, 50MiB cap, password byte bound, truthful small-file units, same-token edit checks, 2 Vue SFCs, ' + Object.keys(en).length + ' paired translations')
