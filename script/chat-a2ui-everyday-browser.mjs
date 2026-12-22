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
 await row.screenshot({path:join(output,name+'.png')});
 // Reuse a screenshot from a separate, synthetic prototype authoring page.
 const prototype=await browser.newPage({viewport:{width:540,height:360}});
 await prototype.setContent(`<style>body{margin:0;padding:32px;background:#f3f8fa;color:#173c48;font:22px system-ui}strong{display:block;font-size:46px}section{height:166px;margin-top:28px;display:flex;gap:18px;align-items:end;border-bottom:2px solid #a0c4ca}i{flex:1;background:#69b4bb;border-radius:9px 9px 0 0}i:last-child{background:#11646a}</style>
  本周营业额<strong>¥12,800</strong><section>${[38,64,55,72,60,85,100].map(h=>'<i style="height:'+h+'%"></i>').join('')}</section>`);
 const png=await prototype.screenshot();
 await prototype.close();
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
 await page.addInitScript(installFiles,shot);
 await page.goto(origin+(entry==='desktop'?'/?surface=worker-task&task=demo':'/web.html?fixture=worker#/task/demo'));
 await page.locator('.worker-message .html-file').first().waitFor();
 await page.evaluate(mode=>document.documentElement.dataset.mode=mode, mode);
 await checkFiles(page,entry,'worker-'+name,true);
 assert.deepEqual(errors,[]);
 console.log('PASS',name);
 await page.close();
}

function installFiles(shot){
 const worker=location.search.includes('worker-task')||location.hash==='#/task/demo';
 const prefix=worker?'task-file:':'';
 const files=[{name:'report.html',id:prefix+'prototype'},{name:'shot.png',id:prefix+'image'},
  {name:'schedule.HTM',id:prefix+'schedule'},{name:'summary.html',id:prefix+'summary'}];
 const item={kind:'assistant',id:'files',turnKey:'test',status:'completed',
  text:'[![本周经营概览](shot.png)](report.html)\n\n[下周排班试用版与跨门店人员调度计划（ShanghaiRegionalOperationsPreview）](schedule.HTM)\n\n[![](shot.png)](summary.html)',
  links:files.map((file,i)=>({destination:file.name,file,image:i===1?{id:file.id,name:file.name}:undefined})),
  artifacts:worker?files:[]};
 const task={id:'demo',title:'试用原型',status:'completed',statusCurrent:true,createdAt:new Date().toISOString()};
 const prior=window.fixtureCall;
 window.opened=[];
 window.fixtureCall=async(method,args)=>{
  switch(method){
   case 'WorkerList':case 'WorkerTasks':return [task];
   case 'WorkerTaskHistory':case 'WorkerTaskConversation':return {status:'completed',messages:[]};
   case 'WorkerObservation':case 'WorkerTaskObservation':return {task,items:[item],revision:'first'};
   case 'WorkerUpdates':case 'WorkerTaskUpdates':return null;
   case 'MediaImage':
    if(location.search.includes('worker-task')&&(args[0]!=='task-file:image'||args[1]!==true))throw Error('unexpected Worker thumbnail');
    return shot;
   case 'WorkerFileCopy':return {cached:true,fetchedAt:Date.now()};
   case 'RevealArtifact':case 'CopyArtifactPath':case 'CopyArtifactContent':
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

async function checkFiles(page,entry,name,worker=false){
 const prefix=worker?'task-file:':'';
 const cards=page.locator('.html-file');
 await cards.nth(2).waitFor();
 assert.equal(await cards.count(),3);
 await cards.locator('img').evaluateAll(images=>Promise.all(images.map(img=>img.decode())));
 assert.equal(await cards.locator('img').count(),2);
 assert.equal(await cards.nth(1).locator('.html-cover svg').count(),1);
 assert.deepEqual(await cards.allTextContents(),['本周经营概览','下周排班试用版与跨门店人员调度计划（ShanghaiRegionalOperationsPreview）','summary.html']);
 assert.equal(await page.locator('iframe').count(),0);
 assert.deepEqual(await page.evaluate(()=>window.opened),[]);
 const overflow=await cards.evaluateAll(nodes=>nodes.flatMap(node=>[node,...node.querySelectorAll('button,strong')])
  .filter(el=>el.scrollWidth>el.clientWidth+1||el.getBoundingClientRect().right>innerWidth||el.getBoundingClientRect().left<0)
  .map(el=>[el.tagName,el.clientWidth,el.scrollWidth,el.getBoundingClientRect().left,el.textContent]));
 assert.deepEqual(overflow,[]);
 await cards.first().locator('..').locator('..').screenshot({path:join(output,'html-'+name+'.png')});
 const button=cards.first().getByRole('button',{name:'本周经营概览',exact:true});
 if(entry==='web'){
  for(const [id,file,activate] of [
   ['prototype','report.html',()=>button.click()],
   ['schedule','schedule.HTM',()=>cards.nth(1).getByRole('button').press('Enter')],
   ['summary','summary.html',()=>cards.last().getByRole('button').press('Space')],
  ]){
   const [download]=await Promise.all([page.waitForEvent('download'),activate()]);
   assert.equal(download.suggestedFilename(),file);
   assert.equal(download.url(),origin+'/api/v1/artifacts/'+encodeURIComponent(prefix+id));
  }
  await button.click({button:'right'});
  assert.equal(await page.getByRole('menuitem',{name:'另存为…'}).count(),1);
  assert.equal(await page.getByRole('menuitem',{name:/复制路径|在访达中显示|显示文件位置|复制内容/}).count(),0);
  await page.keyboard.press('Escape');
 }else{
  const calls=()=>page.evaluate(()=>window.opened);
  const expected=[];
  for(const [label,action] of [[/在访达中显示|显示文件位置/,'RevealArtifact'],['复制路径','CopyArtifactPath'],['复制内容','CopyArtifactContent']]){
   await button.locator('img').click({button:'right'});
   const item=page.getByRole('menuitem',{name:label});
   await item.waitFor();
   if(action==='RevealArtifact')await page.screenshot({path:join(output,'menu-'+name+'.png')});
   await item.click();
   expected.push([action,prefix+'prototype']);
   assert.deepEqual(await calls(),expected);
  }
  await button.click({position:{x:4,y:20}});
  await cards.nth(1).getByRole('button').press('Enter');
  await cards.last().getByRole('button').press('Space');
  assert.deepEqual(await calls(),[...expected,...['prototype','schedule','summary'].map(id=>['OpenHTMLDocument',prefix+id])]);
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
