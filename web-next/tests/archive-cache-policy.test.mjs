import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
const read=n=>readFileSync(new URL('../src/features/'+n,import.meta.url),'utf8')
test('private book/comic requests bypass older browser cache; versioned EPUB path remains scoped',()=>{
 const api=read('files/api/filesApi.ts')
 assert.match(api,/cbz\/page\?path=\$\{encodeURIComponent\(pagePath\)\}&media-policy=2/)
 assert.match(api,/epub\/resource-v2\/\$\{resourcePath\}/)
 for(const f of ['EpubReader.vue','CbzReader.vue'])assert.match(read('media/viewers/'+f),/cache: 'no-store'/)
 assert.match(read('media/viewers/EpubReader.vue'),/if \(!resp.ok\) throw new Error\('Failed to load EPUB resource'\)/)
})
