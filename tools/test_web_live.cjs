// SPDX-License-Identifier: GPL-3.0-only
const assert=require('node:assert/strict');const path=require('node:path');const fs=require('node:fs');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||require.resolve('playwright',{paths:[path.resolve(__dirname,'../web')]}));
(async()=>{
 const locale='ja'; const origin=process.env.WEB_LIVE_ORIGIN;assert(origin&&origin.startsWith('https://'));
 const browser=await chromium.launch({headless:true});
 try{
  const context=await browser.newContext({ignoreHTTPSErrors:true,acceptDownloads:true,viewport:{width:390,height:844}});
  const page=await context.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.addInitScript(()=>{window.VSWebViewBridge={SetData:v=>window.liveResult=JSON.parse(v),CloseView:()=>window.liveClosed=true}});
  await page.goto(origin+'/web/account?web_token='+process.env.WEB_LIVE_TICKET+'&lang='+locale);
  await page.locator('#account-content').waitFor({state:'visible'});assert.equal(await page.locator('#pvid').innerText(),process.env.WEB_LIVE_PVID);assert(!page.url().includes('web_token'));
  const cookies=await context.cookies();const cookie=cookies.find(c=>c.name==='__Host-pv_web');assert(cookie&&cookie.secure&&cookie.httpOnly&&cookie.path==='/');
  await page.locator('#prepare-export').click();await page.locator('#export-ready').waitFor({state:'visible'});const link=await page.locator('#export-url').inputValue();
  const another=await browser.newContext({ignoreHTTPSErrors:true,acceptDownloads:true});const downloadPage=await another.newPage();await downloadPage.goto(link);await downloadPage.locator('#download-export').waitFor();
  const pending=downloadPage.waitForEvent('download');await downloadPage.locator('#download-export').click();const download=await pending;assert.equal(download.suggestedFilename(),'Blustone-Export.zip');assert.equal(fs.readFileSync(await download.path()).readUInt32LE(0),0x04034b50);
  const response=await another.request.post(origin+'/web-api/export/redeem',{headers:{Origin:origin},data:{ticket:new URL(link).hash.slice(1)}});assert.equal(response.status(),410);await another.close();
  await page.locator('#link-discord').click();await page.waitForURL('**/'+locale+'/complete.html#linked');await page.locator('#return-game:not([disabled])').waitFor();await page.locator('#return-game').click();assert.deepEqual(await page.evaluate(()=>window.liveResult),{result_code:1,action_type:0,ret_data:{}});
  assert(await page.evaluate(()=>window.liveClosed));
  await page.goto(origin+'/'+locale+'/account.html');await page.locator('#account-content').waitFor({state:'visible'});assert.equal(await page.locator('#pvid').innerText(),process.env.WEB_LIVE_PVID);assert.equal(await page.locator('#account-kind').innerText(),await page.locator('#page-messages').evaluate(t=>t.content.querySelector('[data-message="kind_linked"]').textContent));assert(await page.locator('#link-card').isHidden());
  await page.locator('#show-delete').click();await page.locator('#confirm-pvid').fill(process.env.WEB_LIVE_PVID);await page.locator('#confirm-delete').click();await page.locator('#account-content').waitFor({state:'hidden'});await page.locator('#deletion-receipt').waitFor({state:'visible'});assert(await page.locator('#guest-code').isHidden());
  assert.equal((await context.request.get(origin+'/web-api/me')).status(),401);assert.deepEqual(errors,[]);
  console.log('PASS: real local HTTPS session, native ticket, CSRF, PV-only download in a second browser, simulated Discord linking with same PVID, close-only bridge and confirmed deletion.');
 }finally{await browser.close()}
})().catch(e=>{console.error(e.message);process.exitCode=1});
