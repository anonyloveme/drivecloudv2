import { PDFDocument, PDFName, degrees } from '@cantoo/pdf-lib'

import { PdfProblem, LIMIT, selection } from './pdfRules'
import type { PdfMode } from './pdfRules'
export * from './pdfRules'
export async function inspect(bytes: Uint8Array): Promise<PDFDocument> {
  if(bytes.length < 8 || bytes.length > LIMIT.bytes)throw new PdfProblem(bytes.length>LIMIT.bytes?'limit':'format')
  const prefix=String.fromCharCode(...bytes.subarray(0,16))
  if(!/^%PDF-\d\.\d/.test(prefix))throw new PdfProblem('format')
  try {
    const doc=await PDFDocument.load(bytes,{ignoreEncryption:false,updateMetadata:false,throwOnInvalidObject:true})
    if(doc.isEncrypted)throw new PdfProblem('locked')
    const count=doc.getPageCount()
    if(count<1 || count>LIMIT.pages)throw new PdfProblem('pages')
    return doc
  } catch(e) {
    if(e instanceof PdfProblem) throw e
    if(e instanceof Error && (e.name==='EncryptedPDFError' || /encrypted|password/i.test(e.message)))throw new PdfProblem('locked')
    throw new PdfProblem('format')
  }
}
const STATIC_KEYS=new Set(['Type','Parent','MediaBox','CropBox','BleedBox','TrimBox','ArtBox','Rotate','Contents','Resources','Group','UserUnit'])
// Fresh documents and static page content only. Not a redaction or PDF sanitizer.
export async function transform(docs: PDFDocument[], mode: PdfMode, range: string, angle:number):Promise<{bytes:Uint8Array;pages:number}> {
  if(!docs.length || (mode==='merge'? docs.length<2||docs.length>LIMIT.files : docs.length!==1))throw new PdfProblem('choose')
  const total=docs.reduce((s,d)=>s+d.getPageCount(),0)
  if(total>LIMIT.pages)throw new PdfProblem('pages')
  if(mode==='rotate' && ![90,180,270].includes(angle))throw new PdfProblem('angle')
  const result=await PDFDocument.create()
  for(const source of docs){
    const n=source.getPageCount(), chosen=mode==='merge'?selection('',n):selection(range,n)
    const ordered=mode==='split'?chosen:selection('',n)
    // Keep inherited resource/media/rotation lookup working until copyPages.
    for(const i of ordered){
      const leaf=source.getPage(i).node
      for(const [key] of leaf.entries()) if(!STATIC_KEYS.has(key.decodeText()))leaf.delete(PDFName.of(key.decodeText()))
    }
    const rotated=new Set(chosen)
    const copied=await result.copyPages(source,ordered)
    copied.forEach((page,j)=>{
      if(mode==='rotate' && rotated.has(ordered[j]!))page.setRotation(degrees(((page.getRotation().angle+angle)%360+360)%360))
      result.addPage(page)
    })
  }
  const bytes=await result.save()
  if(bytes.byteLength>LIMIT.output)throw new PdfProblem('output')
  return {bytes,pages:result.getPageCount()}
}