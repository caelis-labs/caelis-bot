// Run after npm run build with the same Playwright settings as the author preview.
import assert from 'node:assert/strict';
import {mkdir} from 'node:fs/promises';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';

const {chromium} = await import(pathToFileURL(resolve(process.env.A2UI_PLAYWRIGHT_MODULE)));
const output = resolve(process.argv[2] || 'output/playwright/flow');
await mkdir(output, {recursive:true});
const browser = await chromium.launch({channel:process.env.A2UI_BROWSER_CHANNEL || undefined});
try {
 const page = await browser.newPage();
 const errors = [];
 page.on('pageerror', error => errors.push(error.message));
 await page.goto(pathToFileURL(resolve('frontend/dist/a2ui-authoring/a2ui-preview.html')).href);
 const input = page.getByLabel('Open .a2ui file');
 await input.setInputFiles('script/fixtures/a2ui/flow-claim.a2ui');
 const flow = page.locator('.chat-a2ui-flow');
 await flow.waitFor();
 assert.equal(await flow.getAttribute('data-a2ui-width'),'fill');
 const paths = flow.locator('.chat-a2ui-paths');
 assert.deepEqual(await paths.locator('li > div').allTextContents(), [
  ' → 2. 查票据', '缺票 → 3. 退回补齐后重交', '票据齐全 → 4. 主管审批',
  '通过且＞2000元 → 5. 总监复审', '通过且≤2000元 → 6. 财务打款', '不通过 → 7. 不通过退回',
  '通过 → 6. 财务打款', '不通过 → 7. 不通过退回',
 ]);
 for (const width of [360,940]) for (const colorScheme of ['light','dark']) {
  await page.emulateMedia({colorScheme});
  await page.setViewportSize({width,height:950});
  assert.equal(await flow.locator('.chat-a2ui-node:visible').count(),7);
  assert.equal(await flow.locator('.chat-a2ui-through').count(),2);
  assert.deepEqual(await flow.locator('.chat-a2ui-links span').allTextContents(),
   ['缺票','票据齐全','通过且≤2000元','通过且＞2000元','不通过','通过','不通过']);
  assert.deepEqual(await flow.locator('svg').evaluateAll(items => items.map(svg => svg.children.length)),[1,2,2,3,3,4,4]);
  assert.ok(await flow.evaluate(root => [root,...root.querySelectorAll('.chat-a2ui-node, .chat-a2ui-links span')]
   .every(el => el.scrollWidth <= el.clientWidth + 1)));
  await flow.screenshot({path:join(output,`claim-${width}-${colorScheme}.png`)});
 }
 await page.setViewportSize({width:220,height:950});
 assert.equal(await flow.locator('.chat-a2ui-diagram').isVisible(),false);
 assert.ok(await paths.evaluate(el => el.offsetHeight > 100 && el.scrollWidth <= el.clientWidth + 1));
 await page.setViewportSize({width:330,height:950});
 await input.setInputFiles('script/fixtures/a2ui/flow-approval.a2ui');
 await flow.locator('.chat-a2ui-bridge').first().waitFor({state:'attached'});
 assert.equal(await flow.locator('.chat-a2ui-node:visible').count(),10);
 assert.equal(await paths.locator('li > div').count(),12);
 assert.ok(await flow.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
 await flow.screenshot({path:join(output,'approval-narrow.png')});
 await input.setInputFiles({name:'linear.a2ui',mimeType:'text/plain',buffer:Buffer.from('root = FlowChart(["Start","End"])')});
 await flow.getByText('Start',{exact:true}).first().waitFor();
 assert.equal(await flow.locator('svg path').count(),1);
 assert.deepEqual(errors,[]);
} finally {
 await browser.close();
}
