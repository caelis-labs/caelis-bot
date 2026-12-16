import assert from 'node:assert/strict';
import {mkdir} from 'node:fs/promises';
import {resolve} from 'node:path';
import {pathToFileURL} from 'node:url';

const {chromium} = await import(pathToFileURL(resolve(process.env.A2UI_PLAYWRIGHT_MODULE)));
const output = resolve(process.argv[2] || 'output/playwright/prototypes');
await mkdir(output, {recursive:true});
const browser = await chromium.launch({channel:process.env.A2UI_BROWSER_CHANNEL || undefined});
try {
 for (const width of [360,960]) for (const mode of ['light','dark']) {
  const page = await browser.newPage({viewport:{width,height:940},colorScheme:mode});
  page.setDefaultTimeout(4000);
  await page.goto(pathToFileURL(resolve('frontend/dist/a2ui-authoring/a2ui-preview.html')).href);
  await page.evaluate(mode => document.documentElement.dataset.mode = mode, mode);
  const card = page.locator('.chat-a2ui-surface');
  const open = name => page.locator('input[type=file]').first().setInputFiles('script/fixtures/a2ui/'+name+'.a2ui');
  const click = name => page.getByText(name,{exact:true}).click();
  const shot = async name => {
   assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
   await card.screenshot({path:resolve(output,name+'-'+width+'-'+mode+'.png')});
  };
  await open('workbench');
  await click('用时 38 秒');
  assert.equal(await page.getByText('已读取 metrics.json').isVisible(), false);
  await click('用时 38 秒');
  await click('已运行 node scripts/compare.mjs --quarter Q3');
  await page.getByText('成功 · 退出码 0').waitFor();
  await page.getByRole('button',{name:'显示设置'}).click();
  await click('显示季度合计');
  await page.getByText('366 条').waitFor();
  await shot('workbench');
  await open('settings');
  await click('播放声音');
  await click('方案 B · 摘要');
  await click('启用摘要');
  await page.getByText('已暂停').waitFor();
  await click('恢复默认');
  await page.getByText('已启用').waitFor();
  await click('方案 A · 实时');
  await shot('settings');
  await open('study');
  await click('1/2');
  await card.locator('fieldset input:not([type=radio])').fill(' 3 ');
  await click('对');
  await click('Check answers');
  await page.getByText('Correct 2 / 3').waitFor();
  await page.getByText('每次独立', {exact:false}).waitFor();
  await shot('study');
  const response = page.getByPlaceholder('假设每次抛掷相互独立');
  await response.fill('下一次抛掷独立。');
  assert.ok(await page.getByRole('button',{name:'发送简答给 Bot 批改'}).isDisabled());
  await click('Try again');
  assert.equal(await response.inputValue(), '下一次抛掷独立。');
  await page.getByText('Answered 0 / 3').waitFor();
  assert.ok(await page.getByText('Check answers').isDisabled());
  await open('memory');
  await click('3');
  await click('2');
  await click('Check answers');
  await page.getByText('Correct 1 / 1').waitFor();
  await click('最小的质数？');
  await page.getByText('2 是唯一的偶质数。').waitFor();
  await shot('memory');
  await page.close();
 }
} finally {
 await browser.close();
}
