// Pure, bounded preflight. Inspect real container and dimensions before any decoder or preview.
export type ImageFormat = 'image/jpeg' | 'image/png' | 'image/webp'
export type ImageFailure = 'unsupported' | 'animated' | 'invalid' | 'size' | 'pixels' | 'unavailable' | 'encoder' | 'settings'
export const IMAGE_LIMITS = { bytes: 16 * 1024 * 1024, pixels: 16_000_000, side: 8192, preview: 896 } as const
export class ImageStudioError extends Error { readonly code:ImageFailure; constructor(code:ImageFailure) { super(code); this.code=code } }
const fail = (code: ImageFailure): never => { throw new ImageStudioError(code) }
export interface ImageSpec { mime: ImageFormat; width: number; height: number }
export interface EncodeOptions { mime: ImageFormat; width: number; height: number; quality: number; background: string }
export function validDimensions(w: number, h: number) {
  return Number.isSafeInteger(w) && Number.isSafeInteger(h) && w > 0 && h > 0 && w <= IMAGE_LIMITS.side && h <= IMAGE_LIMITS.side && w * h <= IMAGE_LIMITS.pixels
}
export function checkDimensions(w: number, h: number) { if (!validDimensions(w,h)) fail('pixels') }
export function fitWithin(w: number, h: number, edge: number) {
  checkDimensions(w,h)
  const k = Math.min(1,edge / Math.max(w,h))
  return {width: Math.max(1, Math.round(w*k)),height: Math.max(1,Math.round(h*k))}
}
export function outputName(input: string, mime: ImageFormat) {
  const leaf = (input.split(/[\\/]/u).pop() || '').normalize('NFC').replace(/\.[^.]*$/u, '')
  let stem = Array.from(leaf.replace(/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069<>:"|?*]/gu,'_').trim().replace(/^[ .]+|[ .]+$/gu,'')).slice(0,64).join('')
  if (!stem || /^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/iu.test(stem)) stem = 'image'
  const ext = { 'image/png':'png', 'image/jpeg':'jpg', 'image/webp':'webp' }[mime]
  return stem + '-edited.' + ext
}
export function readImageSpec(b: Uint8Array): ImageSpec {
  const n=b.length
  if (!n) fail('invalid')
  if(n>IMAGE_LIMITS.bytes) fail('size')
  const v = new DataView(b.buffer,b.byteOffset,n)
  const has=(i:number,len:number)=>i>=0 && len>=0 && i+len<=n
  const tag=(i:number,s:string)=>has(i,s.length) && [...s].every((c,j)=>b[i+j]===c.charCodeAt(0))
  const info=(mime:ImageFormat,width:number,height:number)=>{checkDimensions(width,height);return {mime,width,height}}
  if(tag(0,'\x89PNG\r\n\x1a\n')){
    let p=8, seen:ImageSpec|undefined, data=false, chunks=0
    while(has(p,12) && ++chunks<=65536){
      const len=v.getUint32(p), t=p+4, body=p+8
      if(!has(body,len+4)) fail('invalid')
      if(tag(t,'acTL')||tag(t,'fcTL')||tag(t,'fdAT')) fail('animated')
      if(tag(t,'IHDR')){
        if(seen||p!==8||len!==13) fail('invalid')
        seen=info('image/png',v.getUint32(body),v.getUint32(body+4))
      } else if(!seen) fail('invalid')
      if(tag(t,'IDAT')) data=true
      if(tag(t,'IEND')){ if(!seen||!data||len!==0||body+4!==n) fail('invalid'); return seen! }
      p=body+len+4
    }
    return fail('invalid')
  }
  if(tag(0,'RIFF')&&tag(8,'WEBP')){
    if(!has(0,20)||v.getUint32(4,true)!==n-8) fail('invalid')
    let main:ImageSpec|undefined, frame:ImageSpec|undefined, p=12, chunks=0
    const u24=(i:number)=>v.getUint8(i)+256*v.getUint8(i+1)+65536*v.getUint8(i+2)
    while(has(p,8)&&++chunks<=65536){
      const len=v.getUint32(p+4,true), i=p+8, padded=len+(len%2)
      if(!has(i,padded)) fail('invalid')
      if(tag(p,'ANIM')||tag(p,'ANMF')) fail('animated')
      if(tag(p,'VP8X')){
        if(main||p!==12||len!==10) fail('invalid')
        if(v.getUint8(i)&2) fail('animated')
        main=info('image/webp',u24(i+4)+1,u24(i+7)+1)
      }
      if(tag(p,'VP8 ')){
        if(frame||len<10||(v.getUint8(i)&1)||!tag(i+3,'\x9d\x01\x2a')) fail('invalid')
        frame=info('image/webp',v.getUint16(i+6,true)&0x3fff,v.getUint16(i+8,true)&0x3fff)
      }
      if(tag(p,'VP8L')){
        if(frame||len<5||v.getUint8(i)!==0x2f) fail('invalid')
        const bits=v.getUint32(i+1,true)
        if(bits>>>29) fail('invalid')
        frame=info('image/webp',(bits&0x3fff)+1,((bits>>>14)&0x3fff)+1)
      }
      p=i+padded
    }
    if(!frame||p!==n||(main&&(main.width!==frame.width||main.height!==frame.height))) fail('invalid')
    return frame!
  }
  if(tag(0,'\xff\xd8')){
    let p=2, seen:ImageSpec|undefined, scan=false, markers=0
    while(p<n && ++markers<65536){
      if(b[p++]!==255) fail('invalid')
      while(b[p]===255)p++
      if(p>=n)fail('invalid')
      const m=b[p++]!
      if(m===0xd9){if(!seen||!scan||p!==n)fail('invalid');return seen!}
      if(m===0xd8||m===0x00||(m>=0xd0&&m<=0xd7)||!has(p,2)) fail('invalid')
      const len=v.getUint16(p), i=p+2
      if(len<2||!has(p,len)) fail('invalid')
      // MPF is a multi-picture JPEG; do not silently discard extra images.
      if(m===0xe2&&len>=6&&tag(i,'MPF\0')) fail('animated')
      if([0xc0,0xc1,0xc2].includes(m)){
        if(seen||len<11) fail('invalid')
        seen=info('image/jpeg',v.getUint16(i+3),v.getUint16(i+1))
      } else if((m>=0xc0&&m<=0xcf&&![0xc4,0xc8,0xcc].includes(m))||m===0xdc) fail('unsupported')
      p+=len
      if(m===0xda){
        if(!seen)fail('invalid')
        scan=true
        while(p<n){
          if(b[p]!==255){p++;continue}
          const start=p
          while(b[p]===255)p++
          if(p>=n)fail('invalid')
          const code=b[p]!
          if(code===0||(code>=0xd0&&code<=0xd7)){p++;continue}
          p=start;break
        }
      }
    }
    return fail('invalid')
  }
  return fail('unsupported')
}
export function validateOptions(o:EncodeOptions) {
  if(!['image/png','image/jpeg','image/webp'].includes(o.mime)||!Number.isFinite(o.quality)||o.quality<1||o.quality>100||!/^#[0-9a-f]{6}$/i.test(o.background)) fail('settings')
  checkDimensions(o.width,o.height)
}
export function failureCode(e:unknown):ImageFailure { return e instanceof ImageStudioError ? e.code : 'invalid' }
