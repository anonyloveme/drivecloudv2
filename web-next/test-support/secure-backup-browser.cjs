'use strict'
// Optional end-to-end fixture. Use only a fresh profile, a dynamically bound
// loopback Go fixture, and the real browser executable provided by the tester.
const fs=require('node:fs'),p=require('node:path'),cp=require('node:child_process'),assert=require('node:assert/strict');
const origin=process.argv[2],profile=process.env.BACKUP_TEST_PROFILE,chrome=process.env.BACKUP_TEST_CHROME;
if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin)||!profile||!chrome||fs.existsSync(profile))throw Error('invalid fixture');
const loc=p.join(__dirname,'..','src','locales'),vi=JSON.parse(fs.readFileSync(p.join(loc,'vi.json'),'utf8')),en=JSON.parse(fs.readFileSync(p.join(loc,'en.json'),'utf8')),wait=ms=>new Promise(r=>setTimeout(r,ms));
let child,ws,seq=0;const pending=new Map();
function send(method,params={}){
 const id=++seq;return new Promise((resolve,reject)=>{const timer=setTimeout(()=>{pending.delete(id);reject(Error('CDP timeout '+method))},45000);pending.set(id,{resolve,reject,timer});ws.send(JSON.stringify({id,method,params}))})
}
async function ev(expression){const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error('browser evaluate failed');return r.result.value}
async function until(expr,n=80){for(let i=0;i<n;i++){try{if(await ev(expr))return}catch{}await wait(150)}throw Error('Fixture UI condition not reached')}
async function clickText(text){
 const q=JSON.stringify(text);
 await until('Array.from(document.querySelectorAll("button")).some(b=>b.textContent.trim()==='+q+'&&!b.disabled)');
 const pt=await ev('(()=>{const b=Array.from(document.querySelectorAll("button")).find(b=>b.textContent.trim()==='+q+'&&!b.disabled);b.scrollIntoView({block:"center",inline:"nearest"});const r=b.getBoundingClientRect(),x=r.x+r.width/2,y=r.y+r.height/2;return {x,y,h:r.height,hit:b.contains(document.elementFromPoint(x,y))}})()');
 if(!pt.hit||pt.h<40)throw Error('button obstructed or undersized '+text);
 await send('Input.dispatchMouseEvent',{type:'mousePressed',x:pt.x,y:pt.y,button:'left',clickCount:1});
 await send('Input.dispatchMouseEvent',{type:'mouseReleased',x:pt.x,y:pt.y,button:'left',clickCount:1})
}
(async()=>{
 fs.mkdirSync(profile,{recursive:true});
 child=cp.spawn(chrome,['--headless=new','--no-first-run','--no-default-browser-check','--disable-background-networking','--disable-sync','--disable-crash-reporter','--disable-breakpad','--disable-component-update','--disable-extensions','--disable-background-timer-throttling','--disable-renderer-backgrounding','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{windowsHide:true,stdio:'ignore',env:process.env});
 let debugPort=0;for(let i=0;i<150;i++){try{debugPort=Number(fs.readFileSync(p.join(profile,'DevToolsActivePort'),'utf8').split(/\r?\n/)[0]);if(debugPort)break}catch{}await wait(100)}
 if(!debugPort)throw Error('isolated Chrome did not start');
 const targets=await(await fetch('http://127.0.0.1:'+debugPort+'/json/list')).json();const tab=targets.find(t=>t.type==='page');if(!tab)throw Error('isolated target missing');
 ws=new WebSocket(tab.webSocketDebuggerUrl);
 await new Promise((resolve,reject)=>{ws.addEventListener('open',resolve,{once:true});ws.addEventListener('error',reject,{once:true})});
 ws.addEventListener('message',e=>{const j=JSON.parse(e.data);if(j.id&&pending.has(j.id)){const q=pending.get(j.id);pending.delete(j.id);clearTimeout(q.timer);if(j.error)q.reject(Error(j.error.message));else q.resolve(j.result)}});
 await send('Page.enable');await send('Runtime.enable');await send('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await send('Page.navigate',{url:origin+'/settings'});
 await clickText(vi.backup_and_security);await clickText('Kiểm tra nhanh');await until('document.body.innerText.includes("Kiểm tra nhanh SQLite: đạt.")');
 await until('document.body.innerText.includes("Thiết lập khóa khôi phục độc lập")');
 await clickText('Tạo khóa ngẫu nhiên');
 const generated=await ev('(()=>{const e=document.getElementById("backup-recovery-key");window.__syntheticSaved=e.value;return /^[0-9a-f]{64}$/.test(e.value)})()');assert(generated);
 await ev('Array.from(document.querySelectorAll("input[type=checkbox]")).find(x=>x.parentElement.textContent.includes("Tôi đã lưu")).click()');
 await clickText('Lưu cấu hình khóa');
 await until('document.body.innerText.includes("Xác nhận khóa đã lưu")');
 await ev('(()=>{const e=document.getElementById("backup-recovery-key");const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value").set;set.call(e,window.__syntheticSaved);e.dispatchEvent(new Event("input",{bubbles:true}));window.__syntheticSaved="";return true})()');
 await clickText('Xác nhận khóa');
 await until('document.body.innerText.includes("Sao lưu hàng ngày")');

 assert(await ev('Array.from(document.querySelectorAll("button")).find(b=>b.textContent.trim()==="Bật tự động").disabled'), 'Daily before manual+preview');
await clickText('Sao lưu ngay');await until('document.body.innerText.includes("Tệp tham chiếu")',200);
 await clickText('Kiểm chứng khôi phục');await until('document.body.innerText.includes("Kiểm chứng khôi phục gần nhất")',200);
 await clickText('Bật tự động');await clickText('Tắt tự động');
await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});await wait(200);const dims=await ev('({scroll:document.documentElement.scrollWidth,view:innerWidth})');assert(dims.scroll<=dims.view+1,'mobile horizontal overflow');
 await ev('localStorage.setItem("locale","en")');await send('Page.reload');await clickText(en.backup_and_security);await until('document.body.innerText.includes("Last verified restore")');await clickText('Run quick check');await until('document.body.innerText.includes("SQLite quick check passed.")');
 console.log('PASS actual Chrome UI -> real Go HTTP -> SQLite fixture -> encrypted multipart mock store -> isolated restore; database quick_check VI/EN desktop/mobile');
})().catch(e=>{console.error(e.message);process.exitCode=1}).finally(async()=>{try{if(ws&&ws.readyState===1)await send('Browser.close')}catch{}try{ws?.close()}catch{}if(child&&child.exitCode===null&&child.signalCode===null){await Promise.race([new Promise(r=>child.once('exit',r)),wait(3000)]);if(child.exitCode===null&&child.signalCode===null){try{child.kill()}catch{}}};await wait(1200)});