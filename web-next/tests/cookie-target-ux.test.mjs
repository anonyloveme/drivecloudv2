import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
const read=p=>readFileSync(new URL('../src/'+p,import.meta.url),'utf8')
test('cookie target-denied message is explicit in both languages and never retries without consent',()=>{
 const vi=JSON.parse(read('locales/vi.json')).remote.unsupported_cookie_target
 const en=JSON.parse(read('locales/en.json')).remote.unsupported_cookie_target
 assert.equal(typeof vi,'string');assert.equal(typeof en,'string')
 assert.match(vi,/chưa được hỗ trợ/);assert.match(vi,/không dùng cookie/);assert.match(vi,/quản trị viên/);assert.match(vi,/phê duyệt/)
 assert.match(en,/not supported/i);assert.match(en,/without cookies/i);assert.match(en,/administrator/i);assert.match(en,/approved provider/i)
 const view=read('features/remote/components/YtdlpTab.vue')
 assert.match(view,/const useCookies = ref\(false\)/)
 assert.match(view,/watch\(\[ytdlpUrl,useCookies\], clearPreview\)/)
 assert.match(view,/te\('remote\.'\+code\)\?t\('remote\.'\+code\)/)
 // Existing catch blocks display an error only, never flip the user-selected
 // cookie consent or re-submit automatically on denied provider/target.
 const info=view.slice(view.indexOf('async function fetchFormats'),view.indexOf('async function startYtdlpDownload'))
 const download=view.slice(view.indexOf('async function startYtdlpDownload'),view.indexOf('async function handleCookieUpload'))
 assert.equal((info.match(/\bytdlpFormats\(/g)||[]).length,1)
 assert.equal((download.match(/\bytdlpDownload\(/g)||[]).length,1)
 assert.doesNotMatch(info,/useCookies\.value\s*=\s*false/)
 assert.doesNotMatch(download,/useCookies\.value\s*=\s*false/)
 assert.match(info,/catch\(e: unknown\) \{ if \(epoch===infoEpoch\) ytdlpError\.value=errorText\(e\) \}/)
 assert.match(download,/catch\(e:unknown\) \{ ytdlpError\.value=errorText\(e\) \}/)
})
