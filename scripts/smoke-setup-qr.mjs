// Browser UI synthetic only: no real Telegram, credentials, or preview mutation.
import {chromium} from 'playwright'
import assert from 'node:assert/strict'
const base=process.env.DRIVECLOUD_SMOKE_URL||'http://127.0.0.1:4175'
const browser=await chromium.launch({executablePath:process.env.CHROMIUM_PATH,args:['--no-sandbox','--disable-dev-shm-usage']})
let checks=0
try{
 for(const viewport of [{width:1440,height:900},{width:390,height:844}]){
  const context=await browser.newContext({viewport,locale:'en-US'})
  const page=await context.newPage()
  const errors=[];page.on('pageerror',e=>errors.push(e.message))
  let startCount=0,cancelCount=0,configCount=0,mode='network'
  const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLttAAAAABJRU5ErkJggg==','base64')
  await context.addCookies([{name:'csrf_token',value:'fixture',url:base}])
  await page.route('**/api/**',async route=>{
   const req=route.request(),path=new URL(req.url()).pathname
   let data={}
   if(path==='/api/system/status')data={admin_exists:false,ready:false,authorized:false,authenticated:false,has_default_api:true}
   else if(path==='/api/setup/config'){configCount++;data={status:'success'}}
   else if(path==='/api/setup/tg/qr'){startCount++;data={status:'success'}}
   else if(path==='/api/setup/tg/cancel'){cancelCount++;data={status:'success'}}
   else if(path==='/api/setup/tg/qr/image'){await route.fulfill({status:200,contentType:'image/png',body:png});return}
   else if(path==='/api/setup/tg/status'){
    if(mode==='network')data={authorized:false,authState:'error',error:'NETWORK_UNAVAILABLE'}
    else if(mode==='invalid')data={authorized:false,authState:'error',error:'API_ID_INVALID'}
    else if(mode==='pending')data={authorized:false,authState:'qr'}
    else if(mode==='qr')data={authorized:false,authState:'qr_ready',qr_url:'1'}
    else if(mode==='success')data={authorized:true,authState:'success'}
   }
   await route.fulfill({status:200,contentType:'application/json',body:JSON.stringify(data)})
  })
  await page.goto(base+'/v2/setup/telegram')
  await page.getByRole('button',{name:/Use Built-in Default|Dùng mặc định/i}).click()
  await page.getByRole('button',{name:/^QR Code$|^Mã QR$/i}).click()
  await page.getByRole('alert').filter({hasText:/MTProto/}).waitFor();checks++
  assert.equal(startCount,1);checks++
  mode='qr'
  await page.getByRole('button',{name:/^Retry$|^Thử lại$/i}).click()
  const image=page.getByRole('img',{name:/^QR Code$|^Mã QR$/i});await image.waitFor()
  assert.equal(startCount,2);checks++
  // URL only contains the opaque QR revision, never raw QR token.
  assert.match(await image.getAttribute('src'),/t=1$/);checks++
  mode='success'
  await page.getByRole('heading',{name:/Log Group/}).waitFor();checks++
  // New browser navigation resets wizard state, mocked config retains no secrets.
  mode='invalid'
  await page.goto(base+'/v2/setup/telegram')
  await page.getByRole('button',{name:/Use Built-in Default|Dùng mặc định/i}).click()
  await page.getByRole('button',{name:/^QR Code$|^Mã QR$/i}).click()
  await page.getByRole('alert').filter({hasText:/API.*hash|API.*Hash/i}).waitFor();checks++
  assert.equal(await page.getByRole('button',{name:/^Retry$|^Thử lại$/i}).count(),0);checks++
  await page.getByRole('button',{name:/Check API credentials|Kiểm tra thông tin API/i}).click()
  await page.getByRole('heading',{name:/Telegram API Configuration|Cấu hình Telegram API/i}).waitFor()
  assert.equal(configCount,2);assert.equal(cancelCount,1);checks++
  mode='pending'
  await page.clock.install()
  await page.getByRole('button',{name:/Use Built-in Default|Dùng mặc định/i}).click()
  await page.getByRole('button',{name:/^QR Code$|^Mã QR$/i}).click()
  await page.getByRole('heading',{name:/Scan QR Code|Quét mã QR/i}).waitFor()
  await page.waitForTimeout(100)
  await page.clock.fastForward(51000)
  await page.getByRole('alert').filter({hasText:/MTProto/}).waitFor();checks++
  await page.getByRole('button',{name:/^Cancel$|^Hủy$/i}).click()
  await page.getByRole('heading',{name:/Login Method|Phương thức đăng nhập/i}).waitFor();checks++
  assert.equal(cancelCount,2);checks++
  assert.deepEqual(errors,[]);checks++
  assert((await page.evaluate(()=>document.documentElement.scrollWidth-innerWidth))<=1);checks++
  await context.close()
 }
 console.log(`PASS ${checks} setup QR browser assertions`)
}finally{await browser.close()}
