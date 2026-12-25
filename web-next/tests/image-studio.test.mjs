// No user files, network or real DriveCloud calls. The actual worker handler is exercised
// below using Web API-compatible adapters backed by the local package's real Skia codecs.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createCanvas, loadImage } from '@napi-rs/canvas'
import { readImageSpec, IMAGE_LIMITS, outputName, fitWithin, validateOptions } from '../src/features/tools/lib/imageStudio.ts'
const opts=(mime='image/png',w=23,h=11)=>({mime,width:w,height:h,quality:83,background:'#ffffff'})
const paint=(w,h)=>{const c=createCanvas(w,h), g=c.getContext('2d')
  let seed=7; const rnd=()=>{seed=(Math.imul(seed,1664525)+1013904223)>>>0;return seed>>>24}
  const image=g.createImageData(w,h)
  for(let i=0;i<image.data.length;i+=4){ image.data[i]=rnd();image.data[i+1]=rnd();image.data[i+2]=rnd();image.data[i+3]=i<16?0:255 }
  g.putImageData(image,0,0);return c }
const original=paint(159,81)
const sample=original.toBuffer('image/png')
function throwsCode(fn,code){assert.throws(fn,e=>e.code===code)}
const write32=(bytes,p,n)=>new DataView(bytes.buffer,bytes.byteOffset,bytes.byteLength).setUint32(p,n)
const refs=file=>readFileSync(new URL(file,import.meta.url),'utf8')

test('read actual dimensions from JPEG, PNG and WebP bytes (not names/MIME)',()=>{
  for(const mime of ['image/jpeg','image/png','image/webp'])assert.deepEqual(readImageSpec(original.toBuffer(mime)),{mime,width:159,height:81})
})
test('guard sizes before decoding; arbitrary unsupported bytes never rendered',()=>{
  throwsCode(()=>readImageSpec(new Uint8Array(IMAGE_LIMITS.bytes+1)),'size')
  throwsCode(()=>readImageSpec(new TextEncoder().encode('<svg></svg>')),'unsupported')
  throwsCode(()=>readImageSpec(new Uint8Array(0)),'invalid')
  const px=Buffer.from(sample);write32(px,16,160000);throwsCode(()=>readImageSpec(px),'pixels')
  const square=Buffer.from(sample);write32(square,16,4001);write32(square,20,4001);throwsCode(()=>readImageSpec(square),'pixels')
})
test('animated PNG/WebP, multi-picture JPEG and malformed boundaries rejected',()=>{
  const chunk=Buffer.alloc(20);write32(chunk,0,8);chunk.write('acTL',4)
  const apng=Buffer.concat([sample.subarray(0,33),chunk,sample.subarray(33)])
  throwsCode(()=>readImageSpec(apng),'animated')
  const webp=original.toBuffer('image/webp'), ext=Buffer.alloc(18);ext.write('VP8X',0);ext.writeUInt32LE(10,4);ext[8]=2
  const animated=Buffer.concat([webp.subarray(0,12),ext,webp.subarray(12)]);animated.writeUInt32LE(animated.length-8,4)
  throwsCode(()=>readImageSpec(animated),'animated')
  const jpeg=original.toBuffer('image/jpeg'),mpo=Buffer.concat([jpeg.subarray(0,2),Buffer.from([255,226,0,6,77,80,70,0]),jpeg.subarray(2)])
  throwsCode(()=>readImageSpec(mpo),'animated')
  for(const b of [sample,jpeg,webp]) throwsCode(()=>readImageSpec(b.subarray(0,b.length-2)),'invalid')
})
test('output size, quality and names are bounded; preview keeps aspect ratio',()=>{
  throwsCode(()=>validateOptions(opts('image/png',0,1)),'pixels')
  throwsCode(()=>validateOptions(opts('image/jpeg',8192,8192)),'pixels')
  throwsCode(()=>validateOptions({...opts(),quality:Infinity}),'settings')
  throwsCode(()=>validateOptions({...opts(),background:'transparent'}),'settings')
  assert.equal(outputName('../CON.png','image/jpeg'),'image-edited.jpg')
  assert.equal(outputName('dir/Ảnh mèo.2025.png','image/webp'),'Ảnh mèo.2025-edited.webp')
  assert.ok(!outputName('a\u202e.b.png','image/jpeg').includes('\u202e'))
  assert.deepEqual(fitWithin(1600,800,896),{width:896,height:448});assert.deepEqual(fitWithin(1,1,896),{width:1,height:1})
})
test('real worker handler encodes/decodes all formats with correct sizes and non-faked bytes',async()=>{
  const oldSelf=globalThis.self, oldC=globalThis.OffscreenCanvas,oldI=globalThis.createImageBitmap
  const out=[]
  try{
    globalThis.self={postMessage:m=>out.push(m)}
    globalThis.OffscreenCanvas=class{constructor(w,h){return createCanvas(w,h)}}
    globalThis.createImageBitmap=async(blob)=>{const img=await loadImage(Buffer.from(await blob.arrayBuffer()));img.close=()=>{};return img}
    await import('../src/features/tools/lib/imageStudioWorker.ts')
    const request=async m=>{await self.onmessage({data:m});return out.shift()}
    const load=async(bytes,mime='image/png')=>request({type:'load',file:new File([bytes],'sample.jpg',{type:mime})})
    const ready=await load(sample,'text/html');assert.equal(ready.type,'ready');assert.equal(ready.mime,'image/png')
    assert.equal(ready.width,159);assert.equal(ready.height,81);assert.equal(ready.preview.type,'image/png')
    const previewSpec=readImageSpec(new Uint8Array(await ready.preview.arrayBuffer()));assert.equal(previewSpec.width,159)
    for(const mime of ['image/jpeg','image/png','image/webp']){
      const result=await request({type:'encode',options:opts(mime)});assert.equal(result.type,'result');assert.equal(result.blob.type,mime)
      const bytes=Buffer.from(await result.blob.arrayBuffer());assert.deepEqual(readImageSpec(bytes),{mime,width:23,height:11})
      const decoded=await loadImage(bytes);assert.equal(decoded.width,23);assert.equal(decoded.height,11)
      const next=await load(bytes,mime);assert.equal(next.type,'ready');assert.equal(next.width,23)
      await load(sample)
    }
    for(const q of [10,95]){
      const r=await request({type:'encode',options:{...opts('image/jpeg',159,81),quality:q}})
      assert.equal(r.type,'result'); if(q===10)var low=r.blob.size;else assert.ok(r.blob.size>low,'actual JPEG quality should change noisy fixture size')
    }
    const empty=createCanvas(1,1);await load(empty.toBuffer('image/png'))
    const fill=await request({type:'encode',options:{...opts('image/jpeg',1,1),background:'#33aa77'}})
    const decoded=await loadImage(Buffer.from(await fill.blob.arrayBuffer())), canvas=createCanvas(1,1),g=canvas.getContext('2d');g.drawImage(decoded,0,0)
    const pixel=[...g.getImageData(0,0,1,1).data];[51,170,119,255].forEach((x,i)=>assert.ok(Math.abs(pixel[i]-x)<5))
    const r=await request({type:'encode',options:opts('image/png',1,1)}), trans=await loadImage(Buffer.from(await r.blob.arrayBuffer()))
    g.clearRect(0,0,1,1);g.drawImage(trans,0,0);assert.equal(g.getImageData(0,0,1,1).data[3],0)
    const wrong=await load(new Uint8Array([10,11,12]));assert.equal(wrong.type,'error')
  }finally{globalThis.self=oldSelf;globalThis.OffscreenCanvas=oldC;globalThis.createImageBitmap=oldI}
})
test('component has bilingual privacy and explicit local download/queue save, not implicit uploads',()=>{
  const view=refs('../src/features/tools/views/ImageToolView.vue')
  const save=refs('../src/features/tools/components/SaveToolOutputDialog.vue')
  assert.match(view,/Công cụ ảnh/);assert.match(view,/Image Studio/);assert.match(view,/new Worker/);assert.match(view,/URL.revokeObjectURL/)
  assert.match(view,/v-if="saveOpen && resultFile"/);assert.match(view,/:download="resultFile.name"/);assert.doesNotMatch(view,/\bfetch\s*\(|\.enqueueFiles\s*\(/)
  assert.match(save,/Lưu vào thư mục này/);assert.match(save,/queue.enqueueFiles\(\[file\], destination, \{ awaitProcessing: false, expectedOwner \}\)/)
})
