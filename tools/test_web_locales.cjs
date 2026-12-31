// SPDX-License-Identifier: GPL-3.0-only
// Static localization acceptance: inspect first-paint HTML with JS disabled,
// then exercise all localized pages and runtime messages with synthetic APIs.
const assert=require('node:assert/strict'),path=require('node:path'),fs=require('node:fs');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||require.resolve('playwright',{paths:[path.resolve(__dirname,'../web')]}));
const base=process.env.WEB_TEST_URL||'http://127.0.0.1:18088';
const out=process.env.WEB_SCREENSHOTS||path.resolve(__dirname,'../.tools/web-preview');fs.mkdirSync(out,{recursive:true});
const locales={en:['A familiar world.','My Info'],ko:['익숙한 세계에서,','내 정보'],ja:['懐かしい世界で、','マイページ'],'zh-CN':['熟悉的世界，','我的信息'],'zh-TW':['熟悉的世界，','我的資訊']};
const stats={like_count:128,records:[{name:'Test',server_id:1,chat:{Social:372,Guild:88,Days:26,Best:14},honor:true,ranked_on:'2026-12-25',top:{resets:1,days:5,ratio:10,fuel_used:15,recruits:16,chatSocial:1,support_requested:9,gem_daily:18,fuel_wealth:7},leaders:{invites_held:[1250,990,990,200,10].map((amount,i)=>({place:[1,2,2,4,5][i],name:'Scout'+i,amount})),fuel_wealth:[{place:1,name:'Sora',amount:47820},{place:2,name:'Echo',amount:100}],days:[{place:1,name:'<b>Scout</b>'}]},snapshot:{hunter_names:{'009':'Akasha','008':'Undiscovered'},resets:3,lifetime:{club_best:{rank:2,date:"2027-01-15",team:{refs:["009","004_1"],power:12345}},counts:{days:17,longest:12,highest_stage:83,dispatches:81,mirage_depth:143,club_attack_wins:74,blitz_attack_losses:51,support_requested:62,support_provided:70,pull_GC11:9,random:100,rare:20,fuel_received:1700,fuel_used:1450,rupees_received:67000,rupees_used:55000,helium_received:50,helium_used:36,invites_held:256,invites_week_used:37,invites_best_week:112,invites_received:80,invites_used:42,manda_received:4200,manda_used:3000,recruit_rank_1:87,recruit_rank_2:28,recruit_rank_3:5,recruit_rank_4:20,pull_manda:120,pull_daily:6,pull_GC2:15,gem_daily:2,gem_rank_3:23,gem_type_12_3:23},hunters:{"009":"2026-11-02"}},run:{counts:{days:1}}}},
{name:"Next",server_id:2,honor:false,snapshot:{resets:0,lifetime:{},run:{}}}],joined_at:'2026-11-02T12:00:00Z',account_age_days:42,discord_linked_at:null,discord_linked_days:null,tracking_since:'2026-11-02T12:00:00Z',days_adventuring:18,last_login_at:'2026-12-14T10:00:00Z',previous_login_at:'2026-12-12T10:00:00Z',seconds_since_previous_login:172800,worlds_visited:1,world_timeline:[{server_id:1,first_at:'2026-11-02T12:00:00Z',last_at:'2026-12-14T10:00:00Z'}],world_history_since_creation:true};
(async()=>{
 const browser=await chromium.launch({headless:true});
 try{
  for(const [locale,headings]of Object.entries(locales)){
   if(process.env.WEB_TEST_LOCALES&&!process.env.WEB_TEST_LOCALES.split(",").includes(locale))continue;
   const plain=await browser.newContext({javaScriptEnabled:false,viewport:{width:390,height:844}});
   const raw=await plain.newPage();
   for(const [name,heading]of [['login',headings[0]],['account',headings[1]],['maintenance',null]]){
    await raw.goto(base+'/'+locale+'/'+name+'.html');assert((await raw.locator('h1').innerText()).trim().length>0,'empty static heading');
    assert.equal(await raw.locator('html').getAttribute('lang'),locale);if(heading)assert((await raw.locator('h1').innerText()).includes(heading));
    if(name==='maintenance'){assert(await raw.locator('#headline').isVisible());assert((await raw.locator('#message').innerText()).length>10);assert(await raw.locator('.background__frame').evaluate(img=>img.complete&&img.naturalWidth>0));}
   }
   await plain.close();
   const context=await browser.newContext({viewport:{width:390,height:844},reducedMotion:'reduce'});const page=await context.newPage();const errors=[];
   page.on('pageerror',e=>errors.push(e.message));
   // Clean checkouts have no operator artwork. Exercise the same URLs with a local test image.
   const faces=path.resolve(__dirname,'../web/site/site-assets/hunters');
   if(!require('node:fs').existsSync(faces)) await page.route('**/site-assets/hunters/*',route=>
     route.fulfill({path:path.resolve(__dirname,'../web/site/profiles/default-v1.png')}));
   let meLocale, linked=false, logoutCount=0, failLogout=false;
   await page.route('**/web-api/**',route=>{
    const name=new URL(route.request().url()).pathname;let data={};
    if(name.endsWith('/me')){meLocale=route.request().headers()['x-page-language'];data={deletion_grace_seconds:604800,pvid:123456789,display_name:'Aster',profile_url:'',discord_linked:linked,statistics:stats,csrf_token:'test-csrf'};}
    if(name.endsWith('/logout')){
     assert.equal(route.request().method(),'POST');
     assert.equal(route.request().headers()['x-csrf-token'],'test-csrf');
     logoutCount++;
     if(failLogout)return route.fulfill({status:503,json:{error:'service_unavailable'}});
     data={signed_out:true};
    }
    if(name.endsWith('/support'))data={support_contact:'mailto:support@example.invalid'};
    if(name.endsWith('/complete'))data=linked?{result_code:1,action_type:0,ret_data:{}}:{result_code:1,action_type:1,ret_data:{pvid:123456789,vs_token:'synthetic'}};
    return route.fulfill({status:200,contentType:'application/json',body:JSON.stringify(data)});
   });
   for(const width of [390,1280]){
    await page.setViewportSize({width,height:width===390?844:1000});
    for(const name of ['login','account','complete','export','support','maintenance']){
     await page.goto(base+'/'+locale+'/'+name+'.html'+(name==='export'?'#'+'x'.repeat(43):''));await page.waitForLoadState('networkidle');
     assert.equal(await page.locator('html').getAttribute('lang'),locale);
     assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'overflow '+locale+' '+name+' '+width);
     if(name==='account'){
      assert(await page.locator('#game-switch').isHidden());
      await page.locator('#account-content').waitFor({state:'visible'});assert.equal(meLocale,locale);
      assert((await page.locator('#record-data').innerText()).includes('372'),'chat statistics');assert.equal(await page.locator('.record-line.honor strong').innerText(),'3');
      assert.equal(await page.locator('.record-line strong').nth(1).innerText(),'17');
      assert.equal(await page.locator('.rank-badge').count(),7);
      for (const tier of ['gold','silver','bronze']) assert.equal(await page.locator('.rank-badge.'+tier).count(),tier==='bronze'?2:1);
      assert.match(await page.locator('.rank-date').innerText(),/2026/);
      const records=page.locator('#record-data');
      assert.equal(await page.locator('#like-count').innerText(),'128');
      assert.equal(await records.locator('summary').count(),0);
      assert(!(await records.innerText()).includes('2026-11-02'));
      assert(await records.locator('.rank-badge').evaluateAll(buttons => buttons.every(b => {
        const v=b.previousElementSibling.getBoundingClientRect(), r=b.getBoundingClientRect();
        return v.bottom > r.top && v.top < r.bottom;
      })), 'rank wrapped '+locale+' '+width);
      for (const selector of ['.record-result strong','.rank-badge']) {
        const edges=await records.locator(selector).evaluateAll(nodes=>nodes.map(n=>n.getBoundingClientRect().right));
        assert(Math.max(...edges)-Math.min(...edges)<1,'misaligned '+selector+' '+locale+' '+width);
      }
      assert.equal(await records.locator('.jewel-stats').count(),2);
      assert.deepEqual(await records.locator('.jewel-stats').last().locator('td').allTextContents(),['0','0','23','0','0']);
      assert(!/[=＝]/.test((await records.locator('h3').allTextContents()).join('')));
      assert.equal(await records.locator('.record-line:has(+ .jewel-stats, + .record-leaders + .jewel-stats) strong').count(),2);
      assert.deepEqual(await records.locator('.record-line:has(+ .jewel-stats, + .record-leaders + .jewel-stats) strong').allTextContents(),['150','25']);
      assert.equal(await records.locator('.jewel-stats .rank-badge').count(),0);
      const table=records.locator('.jewel-stats').first();
      assert.deepEqual(await table.locator('td').allTextContents(),['87','28','5','20']);
      assert.equal(await records.locator('.record-line:has(.rank-badge)').count(),7);
      assert(await records.locator('.rank-badge').evaluateAll(nodes=>nodes.every(n=>!n.textContent.match(/[0-9%]/))));
      const held = records.locator('button.record-line').filter({has:page.locator('strong',{hasText:'256'})});
      await held.click();
      assert.deepEqual(await records.locator('.record-leaders:visible div strong').allTextContents(),
        [1250,990,990,200,10].map(n=>new Intl.NumberFormat(locale).format(n)));
      await held.click();
      const wealth = records.locator('button.record-line').filter({has:page.locator('.rank-badge.bronze')}).first();
      await wealth.click();
      assert.equal(await records.locator('.record-leaders:visible div strong').innerText(),new Intl.NumberFormat(locale).format(47820));
      await wealth.click();
      assert.equal(await records.locator('.club-team img').count(),2);
      assert(await records.locator('.club-team img').evaluateAll(imgs=>imgs.every(i=>i.naturalWidth>0)));
      assert.equal(await records.locator('.club-team').innerText(),'');
      assert.match(await records.locator('.club-team img').last().getAttribute('src'),/hunters\/C004.png$/);
      assert.match(await records.locator('.club-record').innerText(),/2027/);
      const content=await records.innerText();
      assert(!/Akasha|Undiscovered|#009|GC11/.test(content));
      for (const value of [256,37,112,83,81,143,74,51,62,70,250]) assert(content.includes(String(value)));
      const badge=records.locator('button.record-line:has(.rank-badge.silver)');
      await badge.locator('span').first().click();
      assert.match(await records.locator('.record-leaders:visible strong').first().innerText(),/5%/);
      assert.equal(await records.locator('.record-leaders:visible div').innerText(),'#1  <b>Scout</b>');
      await badge.press('Enter');
      assert.equal(await records.locator('.record-leaders:visible').count(),0);
      await page.selectOption('#record-run','run');
      assert.equal(await page.locator('.rank-badge,.rank-date,.club-team').count(),0);
      assert.equal(await page.locator('.record-line strong').nth(1).innerText(),'1');
      await page.selectOption('#record-world','1');
      assert.equal(await page.locator('.record-line.honor').count(),0);
      await page.selectOption('#record-run','lifetime');
      assert.equal(await page.locator('.rank-badge').count(),0);
      await page.selectOption('#record-world','0');
      await page.locator('#show-delete').click();await page.locator('#confirm-pvid').fill('wrong');await page.locator('#confirm-delete').click();
      const expected=await page.locator('#page-messages').evaluate(t=>t.content.querySelector('[data-message="confirm_error"]').textContent);
      await page.waitForFunction(text=>document.getElementById('status').textContent===text,expected);
      await page.locator('#cancel-delete').click();
      const joined=await page.locator('#joined-date').innerText();if(locale==='ko')assert(joined.includes('년'));if(locale==='ja'||locale.startsWith('zh'))assert(joined.includes('年'));
     }
     if(name==='maintenance'){
      const elapsed=Math.floor((Date.now()-Date.parse('2023-07-07T00:00:00Z'))/86400000);assert(Math.abs(Number(await page.locator('#days').innerText())-elapsed)<=1);
     }
     if(width===390||name==='account')await page.screenshot({path:path.join(out,locale+'-'+name+'-'+width+'.png'),fullPage:true});
    }
   }
   await page.setViewportSize({width:360,height:640});
   await page.addInitScript(()=>{
    window.calls=[];
    window.VSWebViewBridge={SetData:value=>window.calls.push(JSON.parse(value)),CloseView:()=>window.calls.push('closed')};
   });
   for(const hasDiscord of [false,true]){
    linked=hasDiscord;
    const count=logoutCount;
    await page.goto(base+'/'+locale+'/account.html');
    await page.click('#switch-account');
    assert.equal(await page.isVisible('#switch-guest'),!hasDiscord);
    assert.equal(await page.isVisible('#switch-linked'),hasDiscord);
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await page.click('#cancel-switch');
    assert(await page.isHidden('#switch-panel'));
    assert.equal(logoutCount,count);
    await page.click('#switch-account');
    failLogout=true;
    await page.click('#confirm-switch');
    await page.waitForSelector('#switch-error');
    assert.deepEqual(await page.evaluate(()=>window.calls),[]);
    failLogout=false;
    await page.click('#confirm-switch');
    await page.waitForFunction(()=>window.calls.length===2);
    assert.deepEqual(await page.evaluate(()=>window.calls),[{result_code:1,action_type:7,ret_data:{}},'closed']);
    assert.equal(logoutCount,count+2);
   }
   for(const outcome of ['login','linked','cancelled']){
    await page.goto('about:blank');
    linked=outcome==='linked';
    await page.goto(base+'/'+locale+'/complete.html#'+outcome);
    await page.locator('#return-game:enabled').waitFor();
    assert.equal(await page.locator('#linked-instructions').isVisible(),linked);
    if(linked){
     assert.match(await page.locator('#completion-heading').innerText(),/Discord/);
     assert.equal(await page.locator('#linked-instructions strong').count(),1);
     assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth &&
       document.querySelector('#linked-instructions').getBoundingClientRect().bottom<=document.querySelector('#return-game').getBoundingClientRect().top));
    }
    await page.click('#return-game');
    assert.equal(await page.evaluate(()=>window.calls[0].action_type),outcome==='login'?1:0);
    if(linked)assert.deepEqual(await page.evaluate(()=>window.calls),[{result_code:1,action_type:0,ret_data:{}},'closed']);
   }
   assert.deepEqual(errors,[],locale);await context.close();console.log('PASS '+locale+': six static pages, no-JS headings/maintenance, phone/desktop layout, date formatting and local error messages.');
  }
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
