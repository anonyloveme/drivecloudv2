import { checkFiles, inspect, transform, PdfProblem, LIMIT } from './pdfCore'
import type { PDFDocument } from '@cantoo/pdf-lib'
import type { PdfMode } from './pdfCore'
export type In = {type:'inspect';files:File[];mode:PdfMode} | {type:'run';mode:PdfMode;range:string;angle:number}
let docs: PDFDocument[]=[]
let busy=false
self.onmessage=async(e:MessageEvent<In>)=>{
  if(busy)return
  busy=true
  try{
    const msg=e.data
    if(msg.type==='inspect'){
      docs=[];checkFiles(msg.files,msg.mode);let total=0
      for(const file of msg.files){
        const doc=await inspect(new Uint8Array(await file.arrayBuffer()));total+=doc.getPageCount()
        if(total>LIMIT.pages)throw new PdfProblem('pages')
        docs.push(doc);self.postMessage({type:'progress',done:docs.length,total:msg.files.length})
      }
      self.postMessage({type:'ready',counts:docs.map(d=>d.getPageCount())})
    }else{
      const out=await transform(docs,msg.mode,msg.range,msg.angle)
      const buffer=Uint8Array.from(out.bytes).buffer
      self.postMessage({type:'result',buffer,pages:out.pages},{transfer:[buffer]})
    }
  }catch(e){const code=e instanceof PdfProblem?e.code:'failed';const retryable=e instanceof PdfProblem && e.code==='range' && docs.length>0;if(!retryable)docs=[];self.postMessage({type:'error',code,retryable})}
  finally{busy=false}
}