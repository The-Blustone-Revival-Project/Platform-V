// SPDX-License-Identifier: GPL-3.0-only
// Compare modern layout with the declarations an older WebView can parse.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || require.resolve('playwright', { paths: [path.resolve(__dirname, '../web')] }));
const site = path.resolve(__dirname, '../web/site');
const locales = ['en', 'ko', 'ja', 'zh-CN', 'zh-TW'];
const mime = { '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript', '.json': 'application/json', '.png': 'image/png' };

(async () => {
  const server = http.createServer((req, res) => {
    const file = path.resolve(site, new URL(req.url, 'http://localhost').pathname.slice(1));
    if (!file.startsWith(site + path.sep) || !fs.existsSync(file)) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'Content-Type': mime[path.extname(file)] || 'application/octet-stream' });
    fs.createReadStream(file).pipe(res);
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const browser = await chromium.launch({ headless: true });
  try {
    for (const viewport of [{ width: 390, height: 844 }, { width: 900, height: 1600 }, { width: 1280, height: 900 }]) {
      const layouts = [];
      for (const legacy of [false, true]) {
        const context = await browser.newContext({ viewport, reducedMotion: 'reduce' });
        try {
          if (legacy) {
            await context.route('**/maintenance/assets/styles.css', async route => {
              const response = await route.fetch();
              // Unsupported declarations are discarded by the old CSS parser.
              const body = (await response.text()).replace(/\/\*[\s\S]*?\*\//g, '').split('\n').filter(line => !/cqw|container-type|100dvh/.test(line)).join('\n');
              await route.fulfill({ response, body });
            });
          }
          const page = await context.newPage();
          const errors = [];
          page.on('pageerror', error => errors.push(error.message));
          page.on('response', response => { if (response.status() >= 400) errors.push(String(response.status())); });
          const mode = [];
          for (const locale of locales) {
            await page.goto(`http://127.0.0.1:${server.address().port}/${locale}/maintenance.html`);
            await page.locator('#countdown').waitFor({ state: 'visible' });
            const boxes = await page.evaluate(() => {
              const box = selector => {
                const node = document.querySelector(selector), r = node.getBoundingClientRect();
                return { x: r.x, y: r.y, width: r.width, height: r.height, font: parseFloat(getComputedStyle(node).fontSize) };
              };
              return { artwork: box('.composition'), alert: box('.alert'), title: box('.alert__title'), message: box('.message'), timer: box('.countdown-section') };
            });
            assert(boxes.alert.height > 30, `${locale}: collapsed alert`);
            assert(boxes.message.y >= boxes.alert.y + boxes.alert.height, `${locale}: message overlaps alert`);
            assert(boxes.timer.y >= boxes.message.y + boxes.message.height, `${locale}: timer overlaps message`);
            assert(boxes.title.font > 10 && boxes.message.font > 10, `${locale}: unreadable text`);
            mode.push(boxes);
          }
          assert.deepEqual(errors, []);
          layouts.push(mode);
        } finally { await context.close(); }
      }
      for (let i = 0; i < locales.length; ++i) {
        for (const region of Object.keys(layouts[0][i])) {
          for (const field of ['x', 'y', 'width', 'height', 'font']) {
            assert(Math.abs(layouts[0][i][region][field] - layouts[1][i][region][field]) < 1, `${locales[i]} ${region}.${field}: fallback layout changed`);
          }
        }
      }
      console.log(`PASS ${viewport.width}x${viewport.height}: five locales, modern/fallback parity and no overlapping content.`);
    }
  } finally { await browser.close(); await new Promise(resolve => server.close(resolve)); }
})().catch(error => { console.error(error); process.exitCode = 1; });
