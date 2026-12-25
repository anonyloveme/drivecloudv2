import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import {
  encodeChunks,
  encodeDocument,
  decodeBase64,
  decodeDocument,
  renderDocument,
  digestSHA256,
  safeDownloadName,
  MAX_FILE_BYTES,
  MAX_CODE_CHARS,
  MAX_INPUT_CHARS,
} from '../src/features/tools/lib/base64.ts'
import { storedZip, planFolder, crc32 } from '../src/features/tools/lib/storedZip.ts'

const bytes = (length) => Uint8Array.from({ length }, (_, i) => (i * 37 + 19) % 256)
const sha = (data) => createHash('sha256').update(data).digest('hex')
const rejectsCode = (fn, code) => assert.rejects(fn, (err) => err.code === code)
const throwsCode = (fn, code) => assert.throws(fn, (err) => err.code === code)
const file = (name, path, data) => ({
  name,
  webkitRelativePath: path,
  size: data.length,
  lastModified: Date.UTC(2026, 11, 25),
  async arrayBuffer() {
    return Uint8Array.from(data).buffer
  },
})

test('byte exact round-trips across empty / 1,2,3 / chunk ±1 / multipart boundaries not divisible by 3', async () => {
  for (const n of [0, 1, 2, 3, 4, 100, 24575, 24576, 24577, 65537, 262151]) {
    const data = bytes(n)
    const chunks = []
    for (let i = 0; i < n; i += 10007) {
      chunks.push(data.subarray(i, i + 10007))
      chunks.push(new Uint8Array())
    }
    const code = encodeChunks(chunks)
    assert.equal(code, Buffer.from(data).toString('base64'))
    assert.deepEqual(decodeBase64(code), data)
    assert.equal(await digestSHA256(decodeBase64(code)), sha(data))
    assert.equal(
      code.indexOf('='),
      code.endsWith('==') ? code.length - 2 : code.endsWith('=') ? code.length - 1 : -1,
    )
  }
})
test('each arbitrary tiny split preserves carries including 1 and 2-byte tails', () => {
  const data = bytes(257)
  for (const n of [1, 2, 3, 4, 5, 7, 8, 11, 17]) {
    const chunks = []
    for (let i = 0; i < data.length; i += n) chunks.push(data.slice(i, i + n))
    assert.equal(encodeChunks(chunks), Buffer.from(data).toString('base64'))
  }
})
test('legacy full package exact wire format and CRLF support', async () => {
  const data = new TextEncoder().encode('Xin chào – kiểm thử')
  const doc = await encodeDocument(data, 'Ảnh cưới 🎄.txt', 'text/plain')
  const packet = renderDocument(doc, 'packet')
  assert.equal(
    packet,
    [
      '-----FILE-BASE64-----',
      'name: Ảnh cưới 🎄.txt',
      'type: text/plain',
      'size: ' + data.length,
      'sha256: ' + sha(data),
      '-----DATA-----',
      Buffer.from(data).toString('base64'),
      '-----END FILE-BASE64-----',
    ].join('\n'),
  )
  for (const input of [packet, packet.replaceAll('\n', '\r\n'), '\n ' + packet + '\n ']) {
    const result = await decodeDocument(input)
    assert.deepEqual(result.bytes, data)
    assert.equal(result.verified, true)
    assert.equal(result.sha256, sha(data))
    assert.equal(result.size, data.length)
    assert.equal(result.name, doc.name)
  }
})
test('legacy three formats support empty file and raw/Data URL are explicitly unverified', async () => {
  for (const data of [bytes(0), bytes(1), bytes(300)]) {
    const doc = await encodeDocument(data, 'tiny.bin', 'application/octet-stream')
    for (const fmt of ['raw', 'dataurl', 'packet']) {
      const result = await decodeDocument(renderDocument(doc, fmt))
      assert.deepEqual(result.bytes, data)
      assert.equal(result.verified, fmt === 'packet')
      assert.equal(result.format, fmt)
      assert.equal(result.sha256, sha(data))
    }
  }
  assert.equal(
    (await decodeDocument('data:text/plain;charset=UTF-8;base64,Zm9v')).name,
    'restored.txt',
  )
  assert.equal((await decodeDocument(' data:;base64, Zm9v ')).size, 3)
})
test('strict canonical base64, optional whitespace / omitted padding', () => {
  for (const malformed of [
    'A',
    'Zg===',
    'Z=g=',
    'Zg=',
    '====',
    'Zh==',
    'Zm9=',
    'Zm9v-',
    '@@@@',
    '2==A',
    '☃',
    'AA==AA==',
  ])
    throwsCode(() => decodeBase64(malformed), 'invalidBase64')
  assert.equal(new TextDecoder().decode(decodeBase64(' Z m 9 v \r\n')), 'foo')
  assert.equal(new TextDecoder().decode(decodeBase64('Zg')), 'f')
  assert.equal(new TextDecoder().decode(decodeBase64('Zm8')), 'fo')
})
test('tampered SHA, size, package grammar and data URLs rejected; no decode result', async () => {
  const doc = await encodeDocument(bytes(8), 'sample.bin', 'application/octet-stream')
  const packet = renderDocument(doc, 'packet')
  await rejectsCode(
    () => decodeDocument(packet.replace(doc.sha256, '0'.repeat(64))),
    'hashMismatch',
  )
  await rejectsCode(() => decodeDocument(packet.replace('size: 8', 'size: 7')), 'sizeMismatch')
  await rejectsCode(
    () => decodeDocument(packet.replace('size: 8', 'size: 9007199254740993')),
    'fileTooLarge',
  )
  await rejectsCode(
    () => decodeDocument(packet.replace('sha256: ' + doc.sha256, 'sha256: nope')),
    'badPackage',
  )
  await rejectsCode(
    () => decodeDocument(packet.replace('-----END FILE-BASE64-----', '')),
    'badPackage',
  )
  await rejectsCode(
    () => decodeDocument(packet.replace('type: application/octet-stream', 'type: invalid')),
    'badPackage',
  )
  await rejectsCode(
    () => decodeDocument(packet.replace('name: sample.bin', 'name: injected\nname: sample.bin')),
    'badPackage',
  )
  await rejectsCode(() => decodeDocument('data:text/html,abc'), 'invalidBase64')
  await rejectsCode(() => decodeDocument('data:text/html;foo=x;base64,abc'), 'invalidBase64')
})
test('bounded input and exact 10 MiB round-trip, oversized decoded output blocked', async () => {
  const data = bytes(MAX_FILE_BYTES)
  const doc = await encodeDocument(data, 'limit.bin', '')
  assert.equal(doc.code.length, MAX_CODE_CHARS)
  assert.deepEqual(decodeBase64(doc.code), data)
  assert.equal(doc.sha256, sha(data))
  throwsCode(() => encodeChunks([new Uint8Array(MAX_FILE_BYTES + 1)]), 'fileTooLarge')
  throwsCode(() => decodeBase64('A'.repeat(MAX_CODE_CHARS)), 'fileTooLarge')
  throwsCode(() => decodeBase64(' '.repeat(MAX_INPUT_CHARS + 1)), 'inputTooLarge')
})
test('unsafe names sanitized; Unicode filenames retained; decoded content only metadata', async () => {
  for (const name of [
    '../escape.txt',
    'C:\\temp\\file.exe',
    'a\r\nb.txt',
    'nul.txt',
    'COM3',
    'LPT².doc',
    'x\u202Ey.png',
    '<img src=x>',
  ]) {
    const safe = safeDownloadName(name)
    assert(!/[<>:"/\\|?*\p{Cc}\p{Bidi_Control}]/u.test(safe))
    assert(!/^(?:nul|com3|lpt²)(?:\.|$)/i.test(safe))
  }
  assert.equal(safeDownloadName('Ảnh cưới 🎄.jpg'), 'Ảnh cưới 🎄.jpg')
  const doc = await encodeDocument(bytes(3), 'test.bin', 'application/octet-stream')
  const packet = renderDocument(doc, 'packet').replace('name: test.bin', 'name: ../../<svg>.html')
  assert.equal((await decodeDocument(packet)).name, '.._..__svg_.html')
})
test('stored ZIP retains original nested names and bytes, valid UTF-8 flag, CRC and central directory offsets', async () => {
  const entries = [
    file('Ảnh.png', 'Thư mục/Ảnh.png', bytes(8)),
    file('empty.txt', 'Thư mục/sub/empty.txt', bytes(0)),
  ]
  const zip = await storedZip(entries)
  const v = new DataView(zip.bytes.buffer)
  const decoder = new TextDecoder()
  assert.equal(zip.name, 'Thư mục.zip')
  assert.equal(zip.bytes.length, planFolder(entries).size)
  let off = 0
  for (const f of entries) {
    assert.equal(v.getUint32(off, true), 0x04034b50)
    assert.equal(v.getUint16(off + 6, true), 0x0800)
    assert.equal(v.getUint16(off + 8, true), 0)
    assert.equal(v.getUint32(off + 18, true), f.size)
    const n = v.getUint16(off + 26, true)
    assert.equal(decoder.decode(zip.bytes.subarray(off + 30, off + 30 + n)), f.webkitRelativePath)
    const stored = zip.bytes.subarray(off + 30 + n, off + 30 + n + f.size)
    assert.deepEqual(stored, new Uint8Array(await f.arrayBuffer()))
    assert.equal(v.getUint32(off + 14, true), crc32(stored))
    off += 30 + n + f.size
  }
  const centralStart = off
  let local = 0
  for (const f of entries) {
    assert.equal(v.getUint32(off, true), 0x02014b50)
    assert.equal(v.getUint32(off + 42, true), local)
    const n = v.getUint16(off + 28, true)
    assert.equal(decoder.decode(zip.bytes.subarray(off + 46, off + 46 + n)), f.webkitRelativePath)
    local += 30 + n + f.size
    off += 46 + n
  }
  assert.equal(v.getUint32(off, true), 0x06054b50)
  assert.equal(v.getUint16(off + 10, true), entries.length)
  assert.equal(v.getUint32(off + 16, true), centralStart)
  assert.equal(crc32(new TextEncoder().encode('123456789')), 0xcbf43926)
  const doc = await encodeDocument(zip.bytes, zip.name, zip.mime)
  assert.deepEqual((await decodeDocument(renderDocument(doc, 'packet'))).bytes, zip.bytes)
})
test('folder preflight rejects traversal, reserved, duplicate, conflicting and oversized paths', async () => {
  for (const path of [
    'root/../escape',
    '/root/file',
    'root/C:\\evil',
    'root/NUL.txt',
    'root//empty',
    'root/x.',
    'other',
  ]) {
    throwsCode(() => planFolder([file('bad', path, bytes(1))]), 'invalidFolder')
  }
  throwsCode(
    () => planFolder([file('a', 'root/A.txt', bytes(1)), file('a', 'root/a.TXT', bytes(1))]),
    'invalidFolder',
  )
  throwsCode(
    () => planFolder([file('a', 'root/a', bytes(1)), file('b', 'root/a/b', bytes(1))]),
    'invalidFolder',
  )
  throwsCode(
    () => planFolder([file('a', 'root/a/b', bytes(1)), file('b', 'root/a', bytes(1))]),
    'invalidFolder',
  )
  throwsCode(
    () => planFolder([file('a', 'root/a', bytes(1)), file('b', 'other/b', bytes(1))]),
    'invalidFolder',
  )
  throwsCode(
    () => planFolder(Array.from({ length: 1001 }, (_, i) => file('a' + i, 'root/a' + i, bytes(0)))),
    'tooManyFiles',
  )
  throwsCode(
    () => planFolder([{ ...file('a', 'root/a', bytes(0)), size: MAX_FILE_BYTES }]),
    'fileTooLarge',
  )
  await rejectsCode(() => storedZip([file('a', 'root/a', bytes(1))], () => true), 'readFailed')
  await rejectsCode(() => storedZip([{ ...file('a', 'root/a', bytes(1)), size: 0 }]), 'readFailed')
})
test('route and view statically keep Base64 content client-side and not rendered as active HTML', () => {
  const router = readFileSync(new URL('../src/app/router.ts', import.meta.url), 'utf8')
  const sidebar = readFileSync(
    new URL('../src/app/layouts/AppSidebar.vue', import.meta.url),
    'utf8',
  )
  const source = readFileSync(
    new URL('../src/features/tools/views/Base64ToolView.vue', import.meta.url),
    'utf8',
  )
  assert(router.includes("path: 'tools/base64'"))
  const hub = readFileSync(new URL('../src/features/tools/views/ToolsHubView.vue', import.meta.url), 'utf8')
  const workspace = readFileSync(new URL('../src/features/tools/views/Base64WorkspaceView.vue', import.meta.url), 'utf8')
  assert(sidebar.includes("to: '/tools', section: 'tools'"))
  assert(hub.includes("name: 'base64'") && hub.includes('router.hasRoute(tool.name)'))
  assert(router.includes("Base64WorkspaceView.vue") && workspace.includes('<Base64ToolView'))
  assert(
    !/fetch\s*\(|XMLHttpRequest|localStorage|sessionStorage|indexedDB|v-html\s*=|innerHTML\s*=|base64svc|https?:\/\//.test(
      source,
    ),
  )
  assert(source.includes("type: 'application/octet-stream'"))
  assert(source.includes('min-height: 44px'))
  assert(source.includes('role="alert"'))
})
