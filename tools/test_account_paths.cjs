// SPDX-License-Identifier: GPL-3.0-only
// Static hosting must work at the origin root and below a CDN release prefix.
const assert=require('node:assert/strict'),fs=require('node:fs'),http=require('node:http'),path=require('node:path');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||require.resolve('playwright',{paths:[path.resolve(__dirname,'../web')]}));
const site=path.resolve(__dirname,'../web/site');
// Policy documents are intentionally script-free and never load account config.
// This check exercises the account application's config/API/navigation contract.
const pages=fs.readdirSync(site,{recursive:true}).filter(p=>p.endsWith('.html')&&!p.includes('maintenance')&&!p.replaceAll(path.sep,'/').startsWith('policies/'));
(async()=>{
 const browser=await chromium.launch();
 try{for(const prefix of ['/','/platformv/releases/test/']){
  const server=http.createServer((req,res)=>{
   const url=new URL(req.url,'http://localhost');
   if(!url.pathname.startsWith(prefix)){res.writeHead(404);return res.end();}
   const file=path.resolve(site,decodeURIComponent(url.pathname.slice(prefix.length)));
   if(!file.startsWith(site+path.sep)||!fs.existsSync(file)||!fs.statSync(file).isFile()){res.writeHead(404);return res.end();}
   res.setHeader('Content-Type',({'.html':'text/html','.js':'text/javascript','.css':'text/css','.json':'application/json','.png':'image/png'})[path.extname(file)]||'application/octet-stream');
   res.end(fs.readFileSync(file));
  });
  await new Promise(r=>server.listen(0,'127.0.0.1',r));
  const base='http://127.0.0.1:'+server.address().port,context=await browser.newContext();
  try{
   const page=await context.newPage(),errors=[],configs=[];
   page.on('pageerror',e=>errors.push(e.message));
   page.on('response',r=>{if(r.status()>=400)errors.push(r.status()+' '+r.url());if(r.url().endsWith('/config.json'))configs.push(r.url());});
   await page.route('https://profiles.example.invalid/**',route=>route.fulfill({status:200,contentType:'image/png',body:fs.readFileSync(path.resolve(__dirname,'../internal/avatar/default-profile.png'))}));
   await page.route('**/web-api/**',route=>{
    assert(new URL(route.request().url()).pathname.startsWith('/web-api/'),'API must retain same-origin root');
    const name=new URL(route.request().url()).pathname;
    if(name==='/web-api/contact'){
     assert.equal(route.request().method(),'POST');
     assert.match(route.request().headers()['idempotency-key'],/^[a-f0-9]{32}$/);
     assert.deepEqual(route.request().postDataJSON(),{email:'test@example.org',message:'Test support'});
     return route.fulfill({status:202,json:{status:'queued',reference:'ABCDEF0123456789'}});
    }
    const statistics={joined_at:'2026-12-01T00:00:00Z',account_age_days:15,days_adventuring:2,worlds_visited:0,world_timeline:[],world_history_since_creation:true};
    const data=name.endsWith('/me')?{pvid:123456789,display_name:'Aster',profile_url:'https://profiles.example.invalid/profiles/default-v1.png',profile_origin:'https://profiles.example.invalid',discord_linked:false,statistics,csrf_token:'synthetic'}:name.endsWith('/support')?{support_contact:'mailto:support@example.invalid'}:{result_code:1,action_type:1,ret_data:{pvid:123456789,vs_token:'synthetic'}};
    return route.fulfill({status:200,contentType:'application/json',body:JSON.stringify(data)});
   });
   for(const filename of pages){
    await page.goto(base+prefix+filename);await page.waitForLoadState('networkidle');
    for(const ref of await page.locator('link[href],script[src],img[src],a[href]').evaluateAll(ns=>ns.map(n=>n.src||n.href))){
     const u=new URL(ref);if(u.origin===base&&!u.hash)assert(u.pathname.startsWith(prefix),'static link escaped prefix: '+ref);
    }
    assert(await page.locator('.brand img').evaluate(i=>i.complete&&i.naturalWidth>0),filename+' icon');
    if(filename.endsWith('contact.html')){
     await page.setViewportSize({width:360,height:740});
     assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'contact mobile width');
     await page.fill('#email','test@example.org');
     await page.fill('#message','Test support');
     await page.click('#contact button');
     await page.locator('#result[data-state="done"]').waitFor({timeout:3000});
     assert.match(await page.textContent('#result'),/ABCDEF0123456789/);
     await page.setViewportSize({width:1280,height:720});
    }
    if(await page.locator('body').getAttribute('data-page')==='account'){
     await page.locator('#account-content').waitFor({state:'visible'});
     assert.equal(await page.locator('#avatar').getAttribute('src'),'https://profiles.example.invalid/profiles/default-v1.png');
     assert(await page.locator('#avatar').evaluate(i=>i.complete&&i.naturalWidth>0),'external profile image');
    }
   }
   assert.equal(configs.length,pages.filter(p=>!p.endsWith("contact.html")).length);assert(configs.every(u=>u===base+prefix+'config.json'));
   assert.deepEqual(errors,[]);console.log('PASS '+prefix+': '+pages.length+' account pages; assets, config, navigation and synthetic My Info.');
  }finally{await context.close();await new Promise(r=>server.close(r));}
 }}finally{await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
