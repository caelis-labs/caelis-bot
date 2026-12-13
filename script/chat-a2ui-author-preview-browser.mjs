import assert from 'node:assert/strict';
import {mkdir, readFile} from 'node:fs/promises';
import {createServer} from 'node:http';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {companionImage, remoteImage} from './chat-a2ui-media-fixture.mjs';

const modulePath = process.env.A2UI_PLAYWRIGHT_MODULE;
if (!modulePath) throw new Error('Set A2UI_PLAYWRIGHT_MODULE to the installed Playwright index.mjs.');
const {chromium} = await import(pathToFileURL(resolve(modulePath)));
const output = resolve(process.argv[2] || 'output/playwright/a2ui-authoring');
const preview = resolve('frontend/dist/a2ui-authoring/a2ui-preview.html');
const fixtures = resolve('script/fixtures/a2ui');
const remote = 'https://example.invalid/media-preview.png';
await mkdir(output, {recursive:true});

const server = createServer(async (request, response) => {
 if (request.url === '/companion-landscape.svg') {
  response.setHeader('Content-Type','image/svg+xml');
  response.end(companionImage);
 } else if (request.url === '/') {
  response.setHeader('Content-Type','text/html');
  response.end(await readFile(preview));
 } else {
  response.writeHead(404).end();
 }
});
await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
const address = 'http://127.0.0.1:'+server.address().port;
const browser = await chromium.launch({channel:process.env.A2UI_BROWSER_CHANNEL||undefined});
const context = await browser.newContext({viewport:{width:940,height:690}});
let requests = 0;
let networkOff = false;
await context.route(remote, async route => {
 requests++;
 if (networkOff) await route.abort('internetdisconnected');
 else await route.fulfill({contentType:'image/svg+xml',headers:{'Cache-Control':'no-store'},body:remoteImage});
});
const page = await context.newPage();
const pageErrors = [];
page.on('pageerror', error => pageErrors.push(error.message));
const openCard = () => page.getByLabel('Open .a2ui file').setInputFiles(join(fixtures,'media-sources.a2ui'));
const decoded = (alt, width, prefix) => page.waitForFunction(({alt,width,prefix}) => {
 const image = document.querySelector('img[alt="'+alt+'"]');
 return image?.complete && image.naturalWidth === width && image.currentSrc.startsWith(prefix);
},{alt,width,prefix});
const click = label => page.getByRole('button',{name:label,exact:true}).click();

try {
 await page.goto(address);
 await openCard();
 await decoded('Selected picture',144,'data:image/svg+xml,');
 await decoded('Green mountain landscape',180,address+'/companion-landscape.svg');
 await click('Show remote sample');
 await decoded('Selected picture',180,remote);
 assert.equal(requests,1);
 await page.screenshot({path:join(output,'author-preview-online.png')});

 networkOff = true;
 await context.setOffline(true);
 await page.setViewportSize({width:420,height:720});
 await page.goto(pathToFileURL(preview).href);
 await openCard();
 await decoded('Selected picture',144,'data:image/svg+xml,');
 await page.locator('.chat-a2ui-image-fallback').getByText('Green mountain landscape').waitFor();
 await page.getByLabel('Choose companion images').setInputFiles(join(fixtures,'companion-landscape.svg'));
 await decoded('Green mountain landscape',180,'blob:');
 await click('Show remote sample');
 await page.locator('.chat-a2ui-image-fallback').getByText('Selected picture').waitFor();
 assert.equal(requests,2);
 await page.screenshot({path:join(output,'author-preview-offline-remote.png')});
 await click('Show inline sample');
 await decoded('Selected picture',144,'data:image/svg+xml,');
 await decoded('Green mountain landscape',180,'blob:');
 await page.screenshot({path:join(output,'author-preview-offline-local.png')});
 await page.getByLabel('Open .a2ui file').setInputFiles(join(fixtures,'flow-timeline.a2ui'));
 await page.locator('.chat-a2ui-flow').waitFor();
 assert.equal(await page.locator('.chat-a2ui-node').count(),4);
 assert.equal(await page.locator('.chat-a2ui-timeline li').count(),3);
 assert.equal(await page.locator('.chat-a2ui-chart-point').count(),30);
 for (const [width,colorScheme] of [[360,'dark'],[940,'light']]) {
  await page.emulateMedia({colorScheme});
  await page.setViewportSize({width,height:1024});
  await page.waitForFunction(() => {
   const svg = document.querySelector('.chat-a2ui-chart-svg');
   return svg.viewBox.baseVal.width === Math.round(svg.getBoundingClientRect().width);
  });
  const ticks = await page.locator('.chat-a2ui-chart-label').allTextContents();
  assert.equal(ticks[0],'1');
  assert.equal(ticks.at(-1),'30');
  assert.ok(ticks.every(tick => /^\d+$/.test(tick)));
  assert.ok(await page.locator('.chat-a2ui-surface').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await page.locator('.chat-a2ui-card').screenshot({path:join(output,`flow-timeline-${colorScheme}.png`)});
 }
 assert.deepEqual(pageErrors,[]);
 console.log(JSON.stringify({ok:true,checks:[
  'hosted preview loaded inline, relative and synthetic HTTPS pixels',
  'offline file preview loaded inline and explicitly selected companion pixels',
  'offline cache miss showed image description and still allowed state changes',
  'branching flow, dated timeline and 30-day chart fit dark and light layouts',
 ],requests}));
} finally {
 await browser.close();
 await new Promise(resolve=>server.close(resolve));
}
