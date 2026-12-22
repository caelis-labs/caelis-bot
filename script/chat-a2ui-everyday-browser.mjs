// Run against both built History entry points with a disposable synthetic bridge.
import assert from 'node:assert/strict';
import {mkdir} from 'node:fs/promises';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {preview} from 'vite';
import {installFixture} from './chat-a2ui-scroll-fixture.mjs';

const {chromium, webkit} = await import(pathToFileURL(resolve(process.env.A2UI_PLAYWRIGHT_MODULE)));
const output = resolve('output/playwright/a2ui-everyday');
await mkdir(output, {recursive:true});
const server = await preview({configFile:false, root:resolve('frontend'), preview:{host:'127.0.0.1', port:0}});
const origin = 'http://127.0.0.1:' + server.httpServer.address().port;
const wrap = call => '<a2ui>\nroot = ' + call + '\n</a2ui>';
const examples = [
 'Status([["done","单元测试"],["running","打包 macOS 应用"],["blocked","签名等待证书"],["pending","提交审核"]])',
 'Metrics([["营业额","¥12,800"],["转化率","20%"],["客单价","¥200"]])',
 'Table(["路线","全程","费用"],[["动车","1 小时","¥73"],["汽车","2 小时","¥45"]])',
 'Details("估算依据","按过去七天的用量估算，每天 50 克。")',
];

async function check(browser, entry, width, mode) {
 const page = await browser.newPage({viewport:{width,height:900}, reducedMotion:'reduce'});
 page.setDefaultTimeout(6000);
 const errors = [];
 page.on('request',request=>{
  if(request.url().startsWith('https://untrusted.invalid/')) errors.push('remote image fetched');
 });
 page.on('pageerror', e => errors.push(e.message));
 await page.addInitScript(installFixture);
 await page.route('**/wails/runtime.js', route => route.fulfill({contentType:'text/javascript',
  body:"export const Call={ByName:(name,...args)=>window.fixtureCall(name.split('.').pop(),args)},Events={On:()=>()=>{},Emit:()=>{}},Window={},System={};"}));
 await page.goto(origin + (entry === 'desktop' ? '/?surface=context' : '/web.html#/chat'));
 await page.locator('.chat-scroll').waitFor();
 await page.evaluate(mode => document.documentElement.dataset.mode = mode, mode);
 const show = (text, status='inProgress') => page.evaluate(({text,status}) => {
  const {snapshot} = window.fixture;
  snapshot.items = [{kind:'assistant',id:'daily',turnKey:'test',text,status,artifacts:[]}];
  snapshot.currentTurn = status === 'inProgress' ? 'test' : '';
  snapshot.phase = snapshot.currentTurn ? 'working' : 'completed';
  snapshot.revision++;
  window.dispatchEvent(new Event('conversation-reset'));
 },{text,status});
 const row = page.locator('[data-message-id=daily] .markdown-body');
 for (const [i,selector] of ['.a2ui-status > div','.a2ui-metrics > div','tbody tr'].entries()) {
  const block = wrap(examples[i]);
  const first = block.indexOf('],[',block.indexOf('[[')) + 1;
  await show(block.slice(0,first+4));
  await row.locator(selector).first().waitFor();
  assert.equal(await row.locator(selector).count(),1);
  await show(block.slice(0,-10));
  await row.locator(selector).nth(1).waitFor();
  const partial = await row.locator('.chat-a2ui-surface').textContent();
  await show(block+'\n\n完毕','completed');
  await row.getByText('完毕').waitFor();
  await row.locator(selector).nth(1).waitFor();
  assert.equal(await row.locator('.chat-a2ui-surface').textContent(),partial);
 }
 const unfinished = '进度\n\n'+wrap(examples[0]).slice(0,-12);
 await show(unfinished);
 await row.getByText('进度').waitFor();
 await row.locator('.a2ui-status').waitFor();
 await show(unfinished,'interrupted');
 await row.locator('.chat-a2ui-slot').waitFor({state:'detached'});
 assert.equal((await row.innerText()).trim(),'进度');
 // The terminal snapshot can replace a speculative prefix.
 await show(wrap(examples[0]).slice(0,-12));
 await row.locator('.a2ui-status').waitFor();
 await show(wrap('Status([["failed","构建失败"]])'),'completed');
 await row.getByText('构建失败').waitFor();
 assert.equal(await row.locator('.a2ui-status > div').count(),1);
 await show(examples.map(wrap).join('\n\n'),'completed');
 const toggle = row.getByRole('button',{name:'估算依据'});
 await toggle.waitFor();
 assert.equal(await toggle.getAttribute('aria-expanded'),'false');
 await toggle.press('Enter');
 await row.getByText(/每天 50 克/).waitFor();
 assert.equal(await row.locator('.chat-a2ui-surface').count(),4);
 assert.equal(await row.evaluate(node => node.scrollWidth > node.clientWidth+1),false);
 assert.equal(await page.evaluate(() => window.fixture.sends),0);
 assert.deepEqual(errors,[]);
 const name = [browser.browserType().name(),entry,width,mode].join('-');
 const png=await row.screenshot({path:join(output,name+'.png')});
 const shot='data:image/png;base64,'+png.toString('base64');
 await page.evaluate(installFiles, shot);
 await checkFiles(page,entry,name);
 await page.evaluate(()=>{
  const {snapshot}=window.fixture;
  const item=snapshot.items[0];
  item.text='[![外部封面](https://untrusted.invalid/shot.png)](report.html)';
  snapshot.revision++;
  window.dispatchEvent(new Event('conversation-reset'));
 });
 await page.getByText('外部封面',{exact:true}).waitFor();
 assert.equal(await page.locator('.html-file img').count(),0);
 assert.equal(await page.locator('.html-cover svg').count(),1);
 if(entry==='desktop'){
  await page.addInitScript(installFiles,shot);
  await page.goto(origin+'/?surface=worker-task&task=demo');
  await page.locator('.worker-message .html-file').first().waitFor();
  await page.evaluate(mode=>document.documentElement.dataset.mode=mode, mode);
  await checkFiles(page,'worker','worker-'+name);
 }
 assert.deepEqual(errors,[]);
 console.log('PASS',name);
 await page.close();
}

function installFiles(shot){
 const worker=location.search.includes('worker-task');
 const prefix=worker?'task-file:':'';
 const files=[{name:'report.html',id:prefix+'prototype'},{name:'shot.png',id:prefix+'image'},{name:'summary.HTM',id:prefix+'summary'}];
 const item={kind:'assistant',id:'files',turnKey:'test',status:'completed',
  text:'[![本周经营概览](shot.png)](report.html)\n\n[下周排班试用版](summary.HTM)',
  links:files.map((file,i)=>({destination:file.name,file,image:i===1?{id:file.id,name:file.name}:undefined})),
  artifacts:worker?files:[]};
 const task={id:'demo',title:'试用原型',status:'completed',statusCurrent:true,createdAt:new Date().toISOString()};
 const prior=window.fixtureCall;
 window.opened=[];
 window.fixtureCall=async(method,args)=>{
  switch(method){
   case 'WorkerTasks':return [task];
   case 'WorkerTaskHistory':case 'WorkerTaskConversation':return {status:'completed',messages:[]};
   case 'WorkerTaskObservation':return {task,items:[item],revision:'first'};
   case 'WorkerTaskUpdates':return null;
   case 'MediaImage':
    if(worker&&(args[0]!=='task-file:image'||args[1]!==true))throw Error('unexpected Worker thumbnail');
    return shot;
   case 'WorkerFileCopy':return {cached:true,fetchedAt:Date.now()};
   case 'PreviewArtifact':case 'ShowArtifactPreview':case 'ArtifactExcerpt':case 'OpenArtifact':case 'OpenHTMLDocument':
    window.opened.push([method,args[0]]);return;
   default:return prior(method,args);
  }
 };
 if(!worker){
  window.fixture.snapshot.items=[item];
  window.fixture.snapshot.revision++;
  window.dispatchEvent(new Event('conversation-reset'));
 }
}

async function checkFiles(page,entry,name){
 const cards=page.locator('.html-file');
 await cards.nth(1).waitFor();
 assert.equal(await cards.count(),2);
 await cards.first().locator('img').evaluate(img=>img.decode());
 assert.equal(await cards.last().locator('.html-cover svg').count(),1);
 assert.equal(await cards.first().locator('strong').textContent(),'本周经营概览');
 assert.equal(await page.locator('iframe').count(),0);
 assert.deepEqual(await page.evaluate(()=>window.opened),[]);
 assert.equal(await cards.evaluateAll(nodes=>nodes.every(node=>node.scrollWidth<=node.clientWidth+1&&node.getBoundingClientRect().right<=innerWidth)),true);
 await cards.first().locator('..').locator('..').screenshot({path:join(output,'html-'+name+'.png')});
 const button=cards.first().getByRole('button',{name:entry==='web'?'下载网页':'在浏览器中打开'});
 if(entry==='web'){
  const download=page.waitForEvent('download');
  await button.click();
  assert.equal((await download).suggestedFilename(),'report.html');
  assert.equal((await download).url(),origin+'/api/v1/artifacts/prototype');
 }else{
  await button.press('Enter');
  assert.deepEqual(await page.evaluate(()=>window.opened),[['OpenHTMLDocument',entry==='worker'?'task-file:prototype':'prototype']]);
 }
}

try {
 for (const engine of [chromium, webkit]) {
  const browser = await engine.launch();
  try {
   for (const entry of ['desktop','web']) {
    await check(browser,entry,820,'light');
    await check(browser,entry,360,'dark');
   }
  } finally { await browser.close(); }
 }
} finally { await server.close(); }
