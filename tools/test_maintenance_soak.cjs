// SPDX-License-Identifier: GPL-3.0-only
// Loaded animation must not depend on refetching frames after cache eviction.
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path'), http = require('node:http');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE || require.resolve('playwright',{paths:[path.resolve(__dirname,'../web')]}));
const site=path.resolve(__dirname,'../web/site');
(async()=>{
 let rejectFrames=false;const frameRequests=[],errors=[];
 const server=http.createServer((req,res)=>{
  const pathname=new URL(req.url,'http://localhost').pathname;
  const file=path.resolve(site,pathname.slice(1));
  if(!file.startsWith(site+path.sep)||!fs.existsSync(file)||!fs.statSync(file).isFile()){res.writeHead(404);res.end();return}
  if(/frame-[1-4]\.png$/.test(pathname)){
   frameRequests.push({path:pathname,late:rejectFrames});
   if(rejectFrames){res.writeHead(404);res.end();return}
  }
  const types={'.html':'text/html','.js':'text/javascript','.css':'text/css','.json':'application/json','.png':'image/png'};
  res.writeHead(200,{'Content-Type':types[path.extname(file)]||'application/octet-stream','Cache-Control':'no-cache'});fs.createReadStream(file).pipe(res);
 });
 await new Promise(r=>server.listen(0,'127.0.0.1',r));
 const browser=await chromium.launch({headless:true});
 try{
  const page=await browser.newPage({reducedMotion:'no-preference'});
  page.on('pageerror',e=>errors.push(e.message));
  page.on('response',r=>{if(r.status()>=400)errors.push(r.status()+' '+r.url())});
  page.on('requestfailed',r=>errors.push(r.failure()?.errorText+' '+r.url()));
  await page.goto('http://127.0.0.1:'+server.address().port+'/en/maintenance.html');
  await page.locator('#countdown').waitFor({state:'visible'});
  await page.waitForLoadState('networkidle');
  const initial=frameRequests.length;assert(initial>=4&&initial<=8);
  rejectFrames=true;
  const cdp=await page.context().newCDPSession(page);
  await cdp.send('Network.clearBrowserCache');
  await cdp.send('HeapProfiler.collectGarbage');
  const seconds=Number(process.env.MAINTENANCE_SOAK_SECONDS||5);
  await page.waitForTimeout(seconds*1000);
  assert.equal(frameRequests.length,initial,'animation refetched images after cache eviction');
  assert.deepEqual(errors,[],'late failed image requests');
  // Changing the motion preference must not re-fetch frames or leave duplicate loops.
  await page.emulateMedia({reducedMotion:'reduce'});
  await page.waitForTimeout(200);
  await page.emulateMedia({reducedMotion:'no-preference'});
  await page.waitForTimeout(500);
  assert.equal(frameRequests.length,initial,'motion changes re-fetched frames');
  const active=page.locator('.background__frame[data-active="true"]');
  assert.equal(await active.count(),1);
  assert(await active.evaluate(img=>img.complete&&img.naturalWidth===640));
  console.log('PASS: '+seconds+'s animation, cache eviction/GC, unavailable image origin and motion changes; no post-load frame requests.');
 }finally{await browser.close();await new Promise(r=>server.close(r));}
})().catch(e=>{console.error(e.message);process.exitCode=1});
