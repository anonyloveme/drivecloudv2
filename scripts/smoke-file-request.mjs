// Synthetic browser UI only; Go HTTP tests cover SQLite, authorization and quota.
import {chromium} from 'playwright'
import assert from 'node:assert/strict'
const base=process.env.DRIVECLOUD_SMOKE_URL||'http://127.0.0.1:4175'
const browser=await chromium.launch({executablePath:process.env.CHROMIUM_PATH,args:['--no-sandbox','--disable-dev-shm-usage']})
let checks=0
try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,locale:'vi-VN'})
  const page=await context.newPage()
  let created=false,revoked=false,uploads=0
  const errors=[];page.on('pageerror',e=>errors.push(e.message))
  const token='fixture-request-token'
  const folder={id:1,filename:'Audit upload folder',path:'/',size:0,mime_type:'',is_folder:true,owner:'audit',created_at:'2026-01-01T00:00:00Z',share_views:0,share_downloads:0}
  await page.route('**/api/**',async route=>{
   const req=route.request(),p=new URL(req.url()).pathname
   let data={},status=200
   if(p==='/api/system/status')data={admin_exists:true,ready:true,authenticated:true,is_admin:true}
   else if(p==='/api/files')data={files:[folder],storage_used:0}
   else if(p==='/api/folders/1/file-requests'){
    if(req.method()==='POST'){assert.deepEqual(req.postDataJSON(),{hours:24,max_mib:500,max_file_mib:50,password:'secret'});created=true;data={token};status=201}
    else data=created&&!revoked?[{token,expires_unix:1798214400,used_bytes:0,max_total_bytes:524288000,max_file_bytes:52428800,password_required:true}]:[]
   }else if(p==='/api/file-requests/'+token){revoked=true;status=204}
   else if(['/api/trash','/api/shares'].includes(p))data={files:[]}
   else if(['/api/tasks','/api/users'].includes(p))data=[]
   await route.fulfill({status,contentType:'application/json',body:status===204?'':JSON.stringify(data)})
  })
  await context.addCookies([{name:'csrf_token',value:'fixture',url:base}])
  await context.addInitScript(()=>localStorage.setItem("fileViewMode","grid"))
  await page.goto(base+'/')
  await page.getByText(folder.filename,{exact:true}).first().waitFor()
  // Share icon in row/grid is labeled in English or Vietnamese by i18n.
  const item=page.getByText(folder.filename,{exact:true}).first()
  await item.hover()
  const shareBtn=page.locator('[title*="Chia sẻ"],[title*="Share"],[aria-label*="Chia sẻ"],[aria-label*="Share"]').last()
  await shareBtn.click({timeout:5000})
  await page.getByText('Liên kết nhận tệp (chỉ tải lên)').waitFor()
  if(process.env.DRIVECLOUD_SCREENSHOT_DIR) await page.screenshot({path:process.env.DRIVECLOUD_SCREENSHOT_DIR+'/owner-'+viewport.width+'.png',fullPage:false})
  await page.getByText('Mật khẩu (không bắt buộc)',{exact:false}).locator('input').fill('secret')
  await page.getByRole('button',{name:'Tạo liên kết nhận tệp'}).click()
  await page.getByLabel('Liên kết nhận tệp',{exact:true}).waitFor()
  assert(created);checks++
  assert.equal(await page.getByLabel('Liên kết nhận tệp',{exact:true}).inputValue(),base+'/r/'+token);checks++
  await page.getByRole('button',{name:'Thu hồi',exact:true}).click()
  await page.getByLabel('Liên kết nhận tệp',{exact:true}).waitFor({state:'detached'})
  assert(revoked);checks++
  await page.route('**/r/'+token+'/**',async route=>{
   const req=route.request(),p=new URL(req.url()).pathname;let data={},status=200
   if(p.endsWith('/meta'))data={password_required:true,max_file_bytes:52428800,max_total_bytes:524288000,ready:true}
   else if(p.endsWith('/verify')){if(req.postDataJSON().password==='secret')data={session:'fixture-session'};else{status=401;data={error:'invalid_password'}}}
   else if(p.endsWith('/upload')){assert.equal(req.headers()['x-file-request-session'],'fixture-session');assert.equal(req.postDataBuffer().toString(),'synthetic');uploads++;status=201;data={status:'received'}}
   await route.fulfill({status,contentType:'application/json',body:JSON.stringify(data)})
  })
  await page.goto(base+'/r/'+token)
  await page.getByRole('heading',{name:'Gửi tệp vào thư mục'}).waitFor()
  await page.getByLabel('Mật khẩu',{exact:true}).fill('bad')
  await page.getByRole('button',{name:'Mở khóa'}).click()
  await page.getByText('Không xác thực được mật khẩu.',{exact:false}).waitFor();checks++
  await page.getByLabel('Mật khẩu',{exact:true}).fill('secret')
  await page.getByRole('button',{name:'Mở khóa'}).click()
  await page.getByLabel('Chọn tệp').setInputFiles({name:'fixture.txt',mimeType:'text/plain',buffer:Buffer.from('synthetic')})
  if(process.env.DRIVECLOUD_SCREENSHOT_DIR) await page.screenshot({path:process.env.DRIVECLOUD_SCREENSHOT_DIR+'/visitor-'+viewport.width+'.png',fullPage:false})
  await page.getByRole('button',{name:'Gửi tệp'}).click()
  await page.getByText('fixture.txt: Đã nhận',{exact:true}).waitFor()
  assert.equal(uploads,1);checks++
  assert((await page.evaluate(()=>document.documentElement.scrollWidth-innerWidth))<=1);checks++
  assert.deepEqual(errors,[]);checks++
  await context.close()
 }
 console.log(`PASS ${checks} file request browser assertions`)
}finally{await browser.close()}
