// SPDX-License-Identifier: GPL-3.0-only
// Regression: static maintenance pages must work at / and under a release prefix.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || require.resolve('playwright', { paths: [path.resolve(__dirname, '../web')] }));
const site = path.resolve(__dirname, '../web/site');
const locales = ['en', 'ko', 'ja', 'zh-CN', 'zh-TW'];
const pages = [...locales.map(l => l + '/maintenance.html'), 'maintenance/index.html', ...locales.map(l => 'maintenance/' + l + '/index.html')];
const mime = { '.html': 'text/html; charset=utf-8', '.css': 'text/css', '.js': 'text/javascript', '.json': 'application/json', '.png': 'image/png' };
(async () => {
 const browser = await chromium.launch({ headless: true });
 try {
  for (const prefix of ['/', '/platformv/releases/test/']) {
   const server = http.createServer((req, res) => {
    const url = new URL(req.url, 'http://localhost');
    const filename = path.resolve(site, decodeURIComponent(url.pathname.slice(prefix.length)));
    if (!url.pathname.startsWith(prefix) || !filename.startsWith(site + path.sep) || !fs.existsSync(filename) || !fs.statSync(filename).isFile()) {
     res.writeHead(404); res.end(); return;
    }
    res.writeHead(200, { 'Content-Type': mime[path.extname(filename)] || 'application/octet-stream' });
    fs.createReadStream(filename).pipe(res);
   });
   await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
   const base = 'http://127.0.0.1:' + server.address().port;
   const context = await browser.newContext({ reducedMotion: 'reduce', viewport: { width: 1280, height: 900 } });
   try {
    const page = await context.newPage(); const errors = [];
    page.on('pageerror', e => errors.push(e.message));
    page.on('response', r => { if (r.status() >= 400) errors.push(r.status() + ' ' + r.url()); });
    for (const filename of pages) {
     await page.goto(base + prefix + filename);
     await page.locator('#countdown').waitFor({ state: 'visible' });
     await page.waitForLoadState('networkidle');
     assert(await page.locator('.background__frame[data-active="true"]').evaluate(img => img.complete && img.naturalWidth === 640), filename);
     assert.equal(await page.evaluate(() => getComputedStyle(document.body).display), 'grid');
     const refs = await page.locator('[src], link[rel="stylesheet"], .maintenance-languages a').evaluateAll(nodes => nodes.map(n => n.src || n.href));
     for (const ref of refs) assert(new URL(ref).pathname.startsWith(prefix), 'resource/navigation escaped release: ' + ref);
    }
    await page.goto(base + prefix + 'en/maintenance.html');
    await page.getByRole('link', { name: '日本語', exact: true }).click();
    assert.equal(await page.locator('html').getAttribute('lang'), 'ja');
    assert(page.url().startsWith(base + prefix));
    assert.deepEqual(errors, []);
    const moving = await context.newPage(); const frameResponses = new Set();
    moving.on('response', r => { if (/frame-[1-4]\.png$/.test(r.url()) && r.status() === 200) frameResponses.add(r.url()); });
    await moving.emulateMedia({ reducedMotion: 'no-preference' });
    await moving.goto(base + prefix + 'en/maintenance.html');
    await moving.locator('#countdown').waitFor({ state: 'visible' });
    await moving.waitForFunction(() => document.querySelector('.background__frame[data-active="true"]')?.src.includes('frame-2.png'));
    await moving.waitForLoadState('networkidle');
    assert.equal(frameResponses.size, 4, 'all four animation frames must load');
    console.log('PASS ' + prefix + ': 11 maintenance pages, styles, images, timer, language navigation and four-frame animation.');
   } finally { await context.close(); await new Promise(resolve => server.close(resolve)); }
  }
 } finally { await browser.close(); }
})().catch(e => { console.error(e); process.exitCode = 1; });
