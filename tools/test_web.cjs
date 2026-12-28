// SPDX-License-Identifier: GPL-3.0-only
// Run against Caddy (not a file:// URL). APIs below use explicit synthetic
// fixtures; Go tests separately exercise real SQLite/account authorization.
const assert=require('node:assert/strict');
const path=require('node:path');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||require.resolve('playwright',{paths:[path.resolve(__dirname,'../web')]}));
const base=process.env.WEB_TEST_URL||'http://127.0.0.1:18088';
const out=process.env.WEB_SCREENSHOTS||path.resolve(__dirname,'../.tools/web-preview');
const fs=require('node:fs');fs.mkdirSync(out,{recursive:true});
const stats={joined_at:'2026-11-02T12:00:00Z',account_age_days:42,discord_linked_at:null,discord_linked_days:null,tracking_since:'2026-11-02T12:00:00Z',days_adventuring:18,last_login_at:'2026-12-14T10:00:00Z',previous_login_at:'2026-12-12T10:00:00Z',seconds_since_previous_login:172800,worlds_visited:3,world_timeline:[{server_id:1,first_at:'2026-11-02T12:00:00Z',last_at:'2026-12-14T10:00:00Z'},{server_id:4,first_at:'2026-11-14T12:00:00Z',last_at:'2026-12-14T10:00:00Z'},{server_id:7,first_at:'2026-12-05T12:00:00Z',last_at:'2026-12-14T10:00:00Z'}],world_history_since_creation:true};
(async()=>{
 const browser=await chromium.launch({headless:true});
 try{
  const context=await browser.newContext({viewport:{width:1280,height:1000},reducedMotion:'reduce'});
  const page=await context.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.route('**/web-api/**',route=>{
   const name=new URL(route.request().url()).pathname;
   let value={};if(name.endsWith('/me'))value={deletion_grace_seconds:604800,pvid:123456789,display_name:'Aster · Guest adventurer',profile_url:'',discord_linked:false,statistics:stats,csrf_token:'synthetic-csrf-token',support_contact:'mailto:support@example.invalid'};
   if(name.endsWith('/delete'))value={delete_at:'2030-01-01T00:00:00Z',cancel_code:'G'.repeat(43)};
   if(name.endsWith('/export'))value={download_url:base+'/export.html#'+'x'.repeat(43),scope:'platform-v'};
   if(name.endsWith('/support'))value={support_contact:'mailto:support@example.invalid'};
   if(name.endsWith('/complete'))value={result_code:1,action_type:1,ret_data:{pvid:123456789,vs_token:'synthetic-test-only'}};
   return route.fulfill({status:200,contentType:'application/json',body:JSON.stringify(value)});
  });
  for(const width of [1280,390]){
   await page.setViewportSize({width,height:width===390?844:1000});
   for(const name of ['login','account','complete','support','export']){
    await page.goto(base+'/'+name+'.html'+(name==='export'?'#'+'x'.repeat(43):''));
    await page.waitForLoadState('networkidle');
    if(name==='account')await page.locator('#account-content').waitFor({state:'visible'});
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'horizontal overflow '+name+' '+width);
    await page.screenshot({path:path.join(out,name+'-'+width+'.png'),fullPage:true});
   }
  }
  await page.goto(base+'/account.html');await page.locator('#account-content').waitFor({state:'visible'});
  await page.locator('#prepare-export').click();await page.locator('#export-ready').waitFor({state:'visible'});
  assert.equal(await page.locator('#export-url').inputValue(),base+'/export.html#'+'x'.repeat(43));
  await page.getByRole('button',{name:'Delete my account',exact:true}).click();await page.locator('#confirm-pvid').fill('wrong');await page.getByRole('button',{name:'Schedule deletion'}).click();await page.waitForTimeout(50);assert.match(await page.locator('#status').innerText(),/exactly/);
  await page.locator('#confirm-pvid').fill('123456789');await page.getByRole('button',{name:'Schedule deletion'}).click();await page.locator('#account-content').waitFor({state:'hidden'});
  assert.equal(await page.locator('#recovery-code').inputValue(),'G'.repeat(43));
  await page.goto(base+'/support.html');
  await page.locator('#cancel-code').fill('G'.repeat(43));
  await page.locator('#recover-guest').click();
  await page.locator('#recover-result:not(:empty)').waitFor();
  assert.match(await page.locator('#recover-result').innerText(),/cancelled/);
  // Native bridge accepts a serialized string; no credential enters page text.
  await page.addInitScript(()=>{window.VSWebViewBridge={SetData:v=>{window.testBridge=JSON.parse(v)},CloseView:()=>{window.testClosed=true}}});
  await page.goto(base+'/complete.html');await page.locator('#return-game:not([disabled])').waitFor();await page.locator('#return-game').click();assert.equal(await page.evaluate(()=>window.testBridge.action_type),1);assert.equal(await page.evaluate(()=>window.testClosed),true);assert(!(await page.locator('body').innerText()).includes('synthetic-test-only'));
  // Maintenance is real static output; no backend or mocked API is needed.
  for(const lang of ['en','ja','ko','zh-CN','zh-TW']){
   await page.goto(base+'/maintenance/'+lang+'/');await page.waitForLoadState('networkidle');
   assert.equal(await page.locator('html').getAttribute('lang'),lang);
   assert.equal(new URL(await page.locator('script[type="module"]').getAttribute('src'),page.url()).pathname,'/maintenance/assets/main.js');
   const elapsed=Math.floor((Date.now()-Date.parse('2023-07-07T00:00:00Z'))/86400000);
   assert(Math.abs(Number(await page.locator('#days').innerText())-elapsed)<=1,'real maintenance count-up changed');
   assert(await page.locator('.background__frame[data-active="true"]').evaluate(img=>img.complete&&img.naturalWidth>0));
   assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  }
  await page.goto(base+'/maintenance/en/');await page.screenshot({path:path.join(out,'maintenance-390.png'),fullPage:true});
  const stableAsset=await context.request.get(base+'/maintenance/assets/main.js');assert.equal(stableAsset.status(),200);assert.equal(stableAsset.headers()['cache-control'],'no-cache');assert(!(await stableAsset.text()).includes('import.meta.env'));
  assert.deepEqual(errors,[]);
  const response=await context.request.get(base+'/web-api/probe?web_token=synthetic-private-canary');assert.equal(response.status(),502);
  const missing=await context.request.get(base+'/missing-file');assert.equal(missing.status(),404);
  console.log('PASS: five account pages at desktop/phone widths, export/deletion UI, serialized native bridge, five maintenance languages, artwork, no page errors or horizontal overflow; backend-down behavior verified.');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
