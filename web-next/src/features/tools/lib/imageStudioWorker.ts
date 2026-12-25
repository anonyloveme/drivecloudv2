import { checkDimensions, fitWithin, IMAGE_LIMITS, ImageStudioError, readImageSpec, validateOptions, type EncodeOptions, type ImageFailure, type ImageFormat } from './imageStudio.ts'
export type StudioRequest = { type:'load'; file:File } | { type:'encode'; options:EncodeOptions }
export type StudioReply = { type:'ready'; width:number; height:number; mime:ImageFormat; preview:Blob } | {type:'result'; blob:Blob; width:number; height:number; mime:ImageFormat} | { type:'error'; code:ImageFailure }
let source:ImageBitmap | null = null
async function render(bitmap:ImageBitmap, options:EncodeOptions) {
  validateOptions(options)
  const canvas = new OffscreenCanvas(options.width,options.height)
  try {
    const ctx = canvas.getContext('2d',{ alpha: options.mime !== 'image/jpeg' })
    if(!ctx) throw new ImageStudioError('unavailable')
    if(options.mime==='image/jpeg'){ ctx.fillStyle=options.background;ctx.fillRect(0,0,canvas.width,canvas.height) }
    ctx.imageSmoothingEnabled=true;ctx.imageSmoothingQuality='high'
    ctx.drawImage(bitmap,0,0,canvas.width,canvas.height)
    const blob=await canvas.convertToBlob(options.mime==='image/png'?{type:options.mime}:{type:options.mime,quality:options.quality/100})
    if(!blob.size||blob.type!==options.mime)throw new ImageStudioError('encoder')
    return blob
  } finally {canvas.width=1;canvas.height=1}
}
async function handle(m:StudioRequest):Promise<StudioReply>{
  if(typeof OffscreenCanvas==='undefined'||typeof createImageBitmap!=='function')throw new ImageStudioError('unavailable')
  if(m.type==='load'){
    if(!m.file.size || m.file.size>IMAGE_LIMITS.bytes) throw new ImageStudioError(m.file.size?'size':'invalid')
    const spec=readImageSpec(new Uint8Array(await m.file.arrayBuffer()))
    source?.close(); source=null
    // Re-type the validated bytes. Honor EXIF orientation; re-encoding from pixels
    // does not copy original EXIF/GPS, comments or other source metadata.
    const bitmap=await createImageBitmap(m.file.slice(0,m.file.size,spec.mime),{imageOrientation:'from-image'})
    try {
      checkDimensions(bitmap.width,bitmap.height)
      if(!((bitmap.width===spec.width&&bitmap.height===spec.height)||(bitmap.width===spec.height&&bitmap.height===spec.width)))throw new ImageStudioError('invalid')
      const thumb=fitWithin(bitmap.width,bitmap.height,IMAGE_LIMITS.preview)
      const preview=await render(bitmap,{...thumb,mime:'image/png',quality:90,background:'#ffffff'})
      source=bitmap
      return {type:'ready',width:bitmap.width,height:bitmap.height,mime:spec.mime,preview}
    } catch(e){bitmap.close();throw e}
  }
  if(!source)throw new ImageStudioError('invalid')
  const blob=await render(source,m.options)
  return {type:'result',blob,width:m.options.width,height:m.options.height,mime:m.options.mime}
}
// A selected source is dedicated to one worker. Replacement, cancel and unmount
// terminate it; no background codec result can resurrect an obsolete selection.
self.onmessage=async(e:MessageEvent<StudioRequest>)=>{
  try { self.postMessage(await handle(e.data)) }
  catch(err){ self.postMessage({type:'error', code:err instanceof ImageStudioError ? err.code : 'invalid'} satisfies StudioReply) }
}
