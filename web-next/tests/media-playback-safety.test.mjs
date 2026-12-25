import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {parse} from '@vue/compiler-sfc'
import {escapeMediaLabel,mediaPlaybackFailure,mediaFailureText} from '../src/features/media/utils/mediaPlayback.ts'
const read=n=>readFileSync(new URL('../src/features/'+n,import.meta.url),'utf8')
test('artplayer labels escape every HTML delimiter; untrusted cues are escaped in each path',()=>{
 assert.equal(escapeMediaLabel('file <tag> & "quote" \'apostrophe\''),'file &lt;tag&gt; &amp; &quot;quote&quot; &#39;apostrophe&#39;')
 assert.equal(escapeMediaLabel('Ảnh kỷ yếu.srt'),'Ảnh kỷ yếu.srt')
 const s=read('media/viewers/VideoPlayer.vue')
 assert.match(s,/html: escapeMediaLabel\(f.filename\)/)
 assert.match(s,/tooltip: escapeMediaLabel\(f.name\)/)
 assert.equal((s.match(/escape: true/g)||[]).length,3)
 assert.doesNotMatch(s,/escape: false|type:\s*e\s*===\s*'mkv'/)
 assert.match(s,/URL.revokeObjectURL\(localSubtitleUrl\)/)
 assert.match(s,/active.play\(\).catch/)
})
test('transparent bilingual errors; no false codec promise; native shared preview preserved',()=>{
 assert.equal(mediaPlaybackFailure({code:4}),'unsupported')
 assert.equal(mediaPlaybackFailure({code:3}),'decode')
 assert.equal(mediaPlaybackFailure({code:2}),'network')
 assert.equal(mediaPlaybackFailure(null),'unknown')
 assert.match(mediaFailureText('vi','unsupported'),/codec/)
 assert.match(mediaFailureText('en','unsupported'),/Download/)
 for(const n of ['media/viewers/VideoPlayer.vue','media/viewers/AudioPlayer.vue','public-share/components/PublicPreviewDialog.vue']){
  const s=read(n);assert.equal(parse(s).errors.length,0)
  assert.match(s,/mediaFailureText/)
  assert.match(s,/role="alert"/)
 }
 const api=read('files/api/filesApi.ts')
 assert.match(api,/\/download\/\$\{id\}\?media-policy=2/)
 assert.match(api,/\/api\/files\/\$\{id\}\/stream\?media-policy=2/)
 const pub=read('public-share/components/PublicPreviewDialog.vue')
 assert.match(pub,/<video[^>]+controls preload="metadata"/)
 assert.match(pub,/<audio[^>]+controls preload="metadata"/)
 assert.match(pub,/@error="onMediaError"/)
})
