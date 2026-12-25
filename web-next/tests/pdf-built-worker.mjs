import {readFile,readdir} from 'node:fs/promises'
import {Worker} from 'node:worker_threads'
import {strict as assert} from 'node:assert'
import {PDFDocument} from '@cantoo/pdf-lib'
const names=await readdir('dist/assets'),file=names.find(n=>/^pdf\.worker-[\w-]+\.js$/.test(n))
if(!file)throw Error('Missing bundled transformation worker')
const code=await readFile('dist/assets/'+file,'utf8')
const shim="const{parentPort}=require('node:worker_threads');globalThis.self=globalThis; globalThis.postMessage=(m,o)=>parentPort.postMessage(m,o?.transfer); globalThis.fetch=()=>{throw Error('unwanted network')}; parentPort.on('message',m=>globalThis.onmessage({data:m}));\n"
const w=new Worker(shim+code,{eval:true});const receive=(pred)=>new Promise((res,rej)=>{const timeout=setTimeout(()=>done(new Error('worker timeout')),12000);function done(e,v){clearTimeout(timeout);w.off('message',msg).off('error',bad);if(e)rej(e);else res(v)}function msg(x){if(pred(x))done(null,x)}function bad(e){done(e)}w.on('message',msg).once('error',bad)})
try{
const source=await PDFDocument.create();source.addPage([145,220]);source.addPage([180,240]);const bytes=await source.save();const ready=receive(x=>x.type==='ready'||x.type==='error');w.postMessage({type:'inspect',mode:'rotate',files:[new File([bytes],'mẫu.pdf',{type:'application/pdf'})]});assert.deepEqual((await ready).counts,[2])
const bad=receive(x=>x.type==='error');w.postMessage({type:'run',mode:'rotate',range:'3',angle:90});const err=await bad;assert.equal(err.code,'range');assert.equal(err.retryable,true)
const done=receive(x=>x.type==='result'||x.type==='error');w.postMessage({type:'run',mode:'rotate',range:'2',angle:90});const out=await done;assert.equal(out.type,'result');assert.equal(out.pages,2);const pdf=await PDFDocument.load(out.buffer);assert.deepEqual(pdf.getPages().map(p=>p.getRotation().angle),[0,90]);console.log('PASS bundled worker: real File → inspect → invalid range → corrected output; no network use')
}finally{await w.terminate()}
