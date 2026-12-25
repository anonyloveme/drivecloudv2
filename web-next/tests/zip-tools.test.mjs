import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { checkEntryPolicy, checkSizes, createZip, extractOne, inspectZip, planZip, safeZipPath, ZIP_LIMITS } from '../src/features/tools/lib/zipTools.ts'
const require = createRequire(import.meta.url)
const JSZip = require('jszip') // repository already ships epubjs/jszip; independent test reader, not used at runtime
const source = (path,value) => ({path,file:new Blob([value]), lastModified:Date.UTC(2025,4,3)})
const toBytes = async b => new Uint8Array(await b.arrayBuffer())
const reps = new TextEncoder().encode(Array.from({length:180},(_,i)=>'Sample row '+i+' : ZIP Ưu tiên.').join('\n'))
const ok = code => e=>e?.code === code

test('created archive has exact Unicode folder paths, UTF-8 bytes and empty files',async()=>{
 const src=[source('Thư mục/mô tả.txt',reps),source('Thư mục/sub/empty.bin',new Uint8Array()),source('z.txt','Z')]
 const bin=await toBytes(await createZip(src))
 const index=inspectZip(bin)
 assert.deepEqual(index.map(i=>i.path),src.map(i=>i.path))
 assert.deepEqual(await extractOne(bin,src[0].path), reps)
 assert.equal((await extractOne(bin,src[1].path)).length,0)
 assert.equal(index[0].method,8)
})
test('independent JSZip reader validates CRCs and generated STORE/DEFLATE data',async()=>{
 for (const use of [false,true]) {
  const blob=await createZip([source('A.bin',reps),source('dir/zero.txt','')],use)
  const zip=await JSZip.loadAsync(await blob.arrayBuffer(),{checkCRC32:true})
  assert.deepEqual(await zip.file('A.bin').async('uint8array'),reps)
  assert.equal((await zip.file('dir/zero.txt').async('uint8array')).length,0)
 }
})
test('reads independent writer STORE/DEFLATE and data descriptors, including empty folder',async()=>{
 for(const compression of ['STORE','DEFLATE'])for(const streamFiles of [true,false]){
  const zip=new JSZip()
  zip.folder('empty');zip.folder('photos').file('ảnh.txt','Xin chào')
  const bin=await zip.generateAsync({type:'uint8array',compression,streamFiles})
  assert.equal(new TextDecoder().decode(await extractOne(bin,'photos/ảnh.txt')),'Xin chào')
  const sample=new JSZip();sample.folder('empty');sample.folder('photos').file('readme.txt','hello')
  const bytes=await sample.generateAsync({type:'uint8array',compression,streamFiles})
  const list=inspectZip(bytes)
  assert.ok(list.find(e=>e.path==='empty'&&e.directory))
  assert.equal(new TextDecoder().decode(await extractOne(bytes,'photos/readme.txt')),'hello')
 }
})
test('inspection of an empty standards-compliant archive is legitimate',async()=>{
 const bin=await new JSZip().generateAsync({type:'uint8array'})
 assert.deepEqual(inspectZip(bin),[])
})
test('plan rejects duplicate and file/directory name collisions before reading any file',()=>{
 for(const paths of [['a.TXT','A.txt'],['a','a/file.txt'],['a/file.txt','a'],['dir/x','Dir/y'],['é.txt', 'e\u0301.txt']])
  assert.throws(()=>planZip(paths.map(p=>source(p,'demo'))),ok('duplicate'))
})
test('non-filesystem validator rejects invalid namespaces and unsupported device paths, permits Vietnamese',()=>{
 for(const s of ['', '.', '..', '/root', 'a//b','dir\\file','C:relative','CON.txt','aux','LPT¹.log','bad.','NUL','a\u0000b','a\u202Eb','x'.repeat(300)])
  assert.throws(()=>safeZipPath(s),ok('path'))
 assert.equal(safeZipPath('Hồ sơ/Ảnh số 1.png'),'Hồ sơ/Ảnh số 1.png')
})
test('preflight caps are inclusive; denied declarations never allocate or inflate input',()=>{
 const L=ZIP_LIMITS;checkSizes(L.file,L.file,L.total);checkSizes(200,1,200)
 for(const args of [[201,1,201],[1,0,1],[L.file+1,L.file+1,L.file+1],[0,0,L.total+1],[-1,1,1],[1.5,1,2]])
  assert.throws(()=>checkSizes(...args),ok('limit'))
 assert.throws(()=>planZip(Array.from({length:L.count+1},(_,i)=>source(i+'.txt',''))),ok('limit'))
 assert.throws(()=>planZip([]),ok('empty'))
})
test('incomplete and corrupted ordinary data fail closed without yielding extracted file',async()=>{
 const good=await toBytes(await createZip([source('note.txt','ordinary fixture')],false))
 assert.throws(()=>inspectZip(good.subarray(0,good.length-1)),ok('format'))
 const [e]=inspectZip(good)
 const damaged=good.slice();damaged[e.offset]^=1
 await assert.rejects(extractOne(damaged,'note.txt'),ok('integrity'))
 await assert.rejects(extractOne(good,'missing'),ok('format'))
})
test('creation reports progress and stores data when compression would be ineffective',async()=>{
 const seen=[]
 const bin=await toBytes(await createZip([source('a','a'),source('b','')],true,(done,total)=>seen.push([done,total])))
 assert.deepEqual(seen,[[1,2],[2,2]]);assert.ok(inspectZip(bin).every(e=>e.method===0))
})

test('metadata-only policy rejects encryption, links and unsupported record types, without opening any file',()=>{
 for (const flag of [1,0x40,0x2000]) assert.throws(()=>checkEntryPolicy(flag,0,0,false),ok('encrypted'))
 assert.throws(()=>checkEntryPolicy(0,99,0,false),ok('encrypted'))
 for (const [flag,m,attr,dir] of [[0,12,0,false],[0,0,0xa0000000,false],[0,0,0x400,false],[0,0,0x40000000,false],[0x20,8,0,false]])
  assert.throws(()=>checkEntryPolicy(flag,m,attr,dir),ok('method'))
 checkEntryPolicy(0x0808,8,0x80000000,false);checkEntryPolicy(0,0,0x40000010,true)
})