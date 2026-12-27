import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
const ui=fs.readFileSync(new URL('../src/features/settings/components/BackupSection.vue',import.meta.url),'utf8')
test('secure backup has private recovery and honest transfer gate',()=>{
 assert.match(ui,/getRandomValues\(new Uint8Array\(32\)\)/)
 assert.match(ui,/type="password"/)
 assert.match(ui,/cache: 'no-store'/)
 assert.match(ui,/X-CSRF-Token/)
 assert.match(ui,/!info\.available/)
 assert.match(ui,/!info\.verified/)
 assert.match(ui,/key\.value = ''/)
 assert.doesNotMatch(ui,/localStorage|sessionStorage|console\.log/)
})
test('history distinguishes metadata, validation and no live restore',()=>{
 assert.match(ui,/ReferencedFileBytes/)
 assert.match(ui,/MetadataFiles/)
 assert.match(ui,/DatabaseBytes/)
 assert.match(ui,/restore_verified_at/)
 assert.match(ui,/not all Telegram file contents/)
 assert.match(ui,/does not overwrite the system/)
 assert.match(ui,/min-h-11/)
 assert.doesNotMatch(ui,/\/settings\/restore["']/)
})


test('legacy automatic preference never silently reactivates',()=>{
 assert.match(ui,/Previous automatic backup preferences do not reactivate automatically/)
 assert.match(ui,/an administrator must explicitly enable the new schedule/)
})
