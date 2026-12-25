const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')
const ts = require('typescript')
const { parse } = require('@vue/compiler-sfc')

const root = path.join(__dirname, '..')
const read = (file) => fs.readFileSync(path.join(root, file), 'utf8')
const en = JSON.parse(read('src/locales/en.json')).smart
const vi = JSON.parse(read('src/locales/vi.json')).smart
function flatten(obj, prefix = '') {
  return Object.fromEntries(Object.entries(obj).flatMap(([key, value]) => {
    const full = prefix ? prefix + '.' + key : key
    return typeof value === 'string' ? [[full, value]] : Object.entries(flatten(value, full))
  }))
}
const enKeys = flatten(en)
const viKeys = flatten(vi)
assert.deepEqual(Object.keys(enKeys).sort(), Object.keys(viKeys).sort())
for (const [key, value] of Object.entries(enKeys)) {
  const params = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort()
  assert.deepEqual(params(value), params(viKeys[key]), 'Locale placeholders differ: ' + key)
}

const files = [
  'src/features/home/views/HomeView.vue',
  'src/features/home/views/ActivityView.vue',
  'src/features/home/components/ActivityItems.vue',
  'src/features/home/components/StorageTrend.vue',
  'src/features/home/components/RequestFolderDialog.vue',
  'src/app/layouts/AppSidebar.vue',
  'src/app/layouts/AppLayout.vue',
]
for (const file of files) {
  const text = read(file)
  assert.equal(parse(text).errors.length, 0, 'Invalid Vue SFC: ' + file)
  for (const m of text.matchAll(/t\(['"]smart\.([\w.]+)['"]/g)) {
    if (m[1].endsWith('.')) {
      assert.ok(Object.keys(enKeys).some((key) => key.startsWith(m[1])), 'Missing translation group: ' + m[1])
      continue
    }
    assert.ok(enKeys[m[1]], 'Missing translation: ' + m[1])
    assert.ok(viKeys[m[1]], 'Missing translation: ' + m[1])
  }
}

const source = read('src/features/home/utils/homeFormat.ts')
const compiled = ts.transpile(source, { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 })
const context = { exports: {} }
vm.runInNewContext(compiled, context)
const { formatHomeBytes, formatHomeDate, formatDay } = context.exports
assert.equal(formatHomeBytes(0, 'vi'), '0 B')
assert.equal(formatHomeBytes(1024, 'en'), '1 KiB')
assert.equal(formatHomeBytes(1536, 'en'), '1.5 KiB')
assert.equal(formatHomeBytes(1536, 'vi'), '1,5 KiB')
assert.equal(formatHomeBytes(-1, 'en'), '—')
assert.equal(formatHomeBytes(Infinity, 'en'), '—')
assert.equal(formatHomeDate('bad timestamp', 'vi'), '—')
assert.equal(formatDay('bad day', 'en'), '—')
assert.match(formatDay('2026-12-25', 'en'), /25/)
assert.match(formatDay('2026-12-25', 'vi'), /25/)

const router = read('src/app/router.ts')
assert.match(router, /path:\s*'',[\s\S]*?name:\s*'files'/, 'Existing files route was replaced')
assert.match(router, /path:\s*'home'[\s\S]*?name:\s*'smart-home'/)
assert.match(router, /path:\s*'activity'[\s\S]*?name:\s*'storage-history'/)
const api = read('src/features/home/api/homeApi.ts')
for (const endpoint of ['/api/home', '/api/activity', '/api/storage-history']) assert.ok(api.includes(endpoint))
const sidebar = read('src/app/layouts/AppSidebar.vue')
assert.ok(sidebar.includes('storage.active_bytes'))
assert.ok(sidebar.includes('useHomeQuery(true)'), 'Mounted sidebar must observe bounded live home updates')
assert.ok(!read('src/features/home/views/HomeView.vue').includes('useHomeQuery(true)'), 'Avoid duplicate polling timer in HomeView')
assert.ok(read('src/features/home/composables/useHomeQuery.ts').includes('refetchIntervalInBackground: false'), 'Home polling must remain foreground-only')
assert.ok(!sidebar.includes('STORAGE_TOTAL_BYTES'), 'Sidebar must not claim a quota')
console.log('PASS: ' + Object.keys(enKeys).length + ' bilingual keys, placeholder parity, ' + files.length + ' SFCs, byte/date formatting, owner storage, routes/API contract')
