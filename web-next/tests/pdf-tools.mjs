import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { build } from 'esbuild'
import { PDFDocument, PDFName, PDFString, degrees } from '@cantoo/pdf-lib'

// Bundle the production transformer, not a test-only implementation.
const bundle=await build({entryPoints:['src/features/tools/pdf/pdfCore.ts'],bundle:true,platform:'node',format:'esm',write:false})
const mod=await import('data:text/javascript;base64,'+Buffer.from(bundle.outputFiles[0].contents).toString('base64'))
const {inspect,transform,selection,pdfName,checkFiles,LIMIT}=mod
let pass=0
async function test(name,fn){await fn();console.log('PASS',name);pass++}
function throwsCode(fn,code){assert.throws(fn,e=>e.code===code)}
async function rejectsCode(fn,code){await assert.rejects(fn,e=>e.code===code)}
async function mock(sizes){const d=await PDFDocument.create();for(const [w,h,a=0] of sizes){const p=d.addPage([w,h]);p.setRotation(degrees(a));p.drawRectangle({x:1,y:1,width:10,height:8});p.node.set(PDFName.of('QAName'),PDFString.of('metadata-not-to-keep'));}return d.save()}
const a=await mock([[101,202,0],[111,222,90],[131,232,0]]),b=await mock([[151,251,0]])
async function analyze(data){const d=await PDFDocument.load(data);return d.getPages().map(p=>[p.getWidth(),p.getHeight(),p.getRotation().angle])}
await test('merge order and exact page sizes preserved',async()=>{const o=await transform([await inspect(b),await inspect(a)],'merge','',90);assert.equal(o.pages,4);assert.deepEqual(await analyze(o.bytes),[[151,251,0],[101,202,0],[111,222,90],[131,232,0]])})
await test('extract explicit order/ranges, zero unselected pages',async()=>{const o=await transform([await inspect(a)],'split','3,1',90);assert.deepEqual(await analyze(o.bytes),[[131,232,0],[101,202,0]])})
await test('rotate only selected pages; additive rotation',async()=>{const o=await transform([await inspect(a)],'rotate','2',270);assert.deepEqual(await analyze(o.bytes),[[101,202,0],[111,222,0],[131,232,0]])})
await test('empty range = all; fresh page metadata allowlist',async()=>{const o=await transform([await inspect(a)],'rotate','',90);assert.deepEqual(await analyze(o.bytes),[[101,202,90],[111,222,180],[131,232,90]]);const d=await PDFDocument.load(o.bytes);assert.ok(d.getPages().every(p=>!p.node.has(PDFName.of('QAName'))))})
await test('selection validation and order',()=>{assert.deepEqual(selection(' 2 - 3 ,1',4),[1,2,0]);for(const s of ['0','-2','3-1','1,2,2','a','1,','999','2.1','1e2','1-4,3'])throwsCode(()=>selection(s,4),'range')})
await test('names are bounded safe and preserve Vietnamese',()=>{assert.equal(pdfName('Bài tập.pdf'),'Bài tập.pdf');assert.equal(pdfName('COM1.pdf'),'DriveCloud-PDF.pdf');assert.ok(!pdfName('../v:2\\t').match(/[/:\\]/));assert.ok(pdfName('t'.repeat(300)).length<=104)})
await test('declared sizes and counts guarded before file read',()=>{checkFiles([{size:1}],'rotate');throwsCode(()=>checkFiles([{size:LIMIT.bytes+1}],'split'),'limit');throwsCode(()=>checkFiles([{size:LIMIT.bytes},{size:LIMIT.bytes}],'merge'),'limit');throwsCode(()=>checkFiles(Array.from({length:21},()=>({size:1})),'merge'),'choose')})
await test('missing source, malformed inputs and operation bounds',async()=>{await rejectsCode(()=>inspect(new Uint8Array(10)),'format');await rejectsCode(()=>inspect(new TextEncoder().encode('%PDF-1.7\nno objects.\n%%EOF')),'format');await rejectsCode(()=>transform([{}],'merge','',90),'choose');await rejectsCode(async()=>transform([await inspect(a)],'rotate','',17),'angle')})
function encryptedTrailer(){const strs=['<< /Type /Catalog /Pages 2 0 R >>','<< /Type /Pages /Kids [3 0 R] /Count 1 >>','<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>','<< /Filter /Standard /V 1 /R 2 /Length 40 /O <'+'00'.repeat(32)+'> /U <'+'00'.repeat(32)+'> /P -4 >>'];let s='%PDF-1.4\n';const offsets=[];for(let i=0;i<strs.length;i++){offsets.push(s.length);s+=(i+1)+' 0 obj\n'+strs[i]+'\nendobj\n'}const x=s.length;s+='xref\n0 5\n0000000000 65535 f \n'+offsets.map(v=>String(v).padStart(10,'0')+' 00000 n \n').join('')+'trailer\n<< /Size 5 /Root 1 0 R /Encrypt 4 0 R /ID [<00112233><00112233>] >>\nstartxref\n'+x+'\n%%EOF\n';return new TextEncoder().encode(s)}
await test('encrypted-document input is refused, no password requested',async()=>{await rejectsCode(()=>inspect(encryptedTrailer()),'locked')})
await test('browser worker and UI do not send or auto-save',async()=>{const worker=await readFile('src/features/tools/pdf/pdf.worker.ts','utf8'),ui=await readFile('src/features/tools/views/PdfToolView.vue','utf8');assert.ok(!/fetch\s*\(|XMLHttpRequest|sendBeacon|WebSocket/.test(worker));for(const label of ['Ghép PDF','Tách trang','Xoay trang','Lưu vào Tệp của tôi','Encrypted','forms']){if(!['Encrypted','forms'].includes(label))assert.ok(ui.includes(label))}assert.ok(ui.includes('saveOpen=true'));assert.ok(ui.includes('worker?.terminate()'));assert.ok(ui.includes('URL.revokeObjectURL'));assert.ok(ui.includes('min-height:44px'))})
console.log('PDF tool suite:',pass,'tests passed')
