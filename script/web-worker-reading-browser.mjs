// Run on script/input-menu-preview.mjs with playwright-cli run-code --filename.
// Synthetic protocol edge cases complement the separately recorded live Worker.
async page=>{
 const base=new URL(page.url()).origin,out='output/playwright/web-workbench-fixture',errors=[];
 const check=(value,message)=>{if(!value)throw Error(message)};
 page.on('pageerror',error=>errors.push(error.message));
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,r])=>[r.path,name.split('.').at(-1)]));
 await page.addInitScript({content:source.replace('export const Call=','window.fixtureCall=')});
 const tasks=[...Array.from({length:18},(_,i)=>({id:'past-'+i,title:'历史记录 '+i,status:'completed',createdAt:'2026-10-28T12:00:00Z'})),{id:'current',title:'当前阅读验证：核对公开资料中的长标题与文件路径，不挤占状态和返回入口',status:'running',createdAt:'2026-10-28T11:00:00Z'},{id:'unknown',title:'等待原回执',status:'unknown',createdAt:'2026-10-28T10:00:00Z'}];
 // Make one retained task recent so it is available from the compact list.
 tasks[17].lastActivityAt=new Date().toISOString();
 const task=tasks.find(t=>t.id==='current');
 let text=Array.from({length:60},(_,i)=>`段落 ${i+1}：原始内容保持顺序，可上翻阅读，不被后续输出打断。`).join('\n\n'),itemStatus='inProgress';
 let listFails=true,revision=0,lastObservation;
 const calls=[];
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;calls.push(path);
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-reading',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(path==='/api/v1/tasks/worker-list'&&listFails)return route.fulfill({status:503,json:{error:'fixture_read_failure'}});
  if(path==='/api/v1/tasks/worker-list')return route.fulfill({json:{value:tasks}});
  const args=route.request().postDataJSON()?.args??[],selected=tasks.find(t=>t.id===args[0]);
  if(path==='/api/v1/tasks/worker-updates')return route.fulfill({json:{value:null}});
 if(path==='/api/v1/tasks/worker-observation'){
   const observation=JSON.stringify({id:selected?.id,status:selected?.status,text,itemStatus});
   if(observation!==lastObservation){lastObservation=observation;revision++;}
   return route.fulfill({json:{value:{task:selected,items:args[0]==='current'?[{id:'live',historyId:'reply',kind:'assistant',text,status:itemStatus}]:[],revision:String(revision)}}});
  }
  if(path==='/api/v1/tasks/worker-conversation'||path==='/api/v1/tasks/worker-history')return route.fulfill({json:{value:{status:selected?.status,messages:args[0]==='current'?[]:[{id:'past-reply',role:'assistant',text:'保留的完整历史内容'}]}}});
  const method=names[path];if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await page.evaluate(async({method,args})=>fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 await page.setViewportSize({width:1440,height:900});await page.emulateMedia({colorScheme:'dark',reducedMotion:'no-preference'});
 await page.goto(base+'/web.html#/chat');await page.locator('.desktop-split-toggle').click();
 const pane=page.locator('.desktop-worker-pane'),scroll=pane.locator('.worker-chat-scroll'),body=pane.locator('[data-worker-message="reply"] .markdown-body');
 await pane.locator('.desktop-worker-list-scroll .text-action').waitFor();
 listFails=false;
 await pane.locator('.desktop-worker-list-scroll .text-action').click();
 const newTab=pane.locator('.worker-tab-add');
 const select=title=>pane.locator('.desktop-worker-row').filter({hasText:title}).click();
 await select(task.title);
 await body.waitFor();
 check((await body.innerText()).includes('段落 60'),'initial observation replayed history');
 await page.waitForFunction(()=>document.querySelector('.worker-chat-scroll').hasAttribute('data-following'));
 await scroll.hover({position:{x:50,y:130}});
 await page.mouse.wheel(0,-620);
 await page.waitForFunction(()=>{
  const n=document.querySelector('.worker-chat-scroll');
  return !n.hasAttribute('data-following')&&n.scrollHeight-n.clientHeight-n.scrollTop>100;
 });
 const before=await scroll.evaluate(node=>{
  window.replyNode=document.querySelector('[data-worker-message="reply"]');
  return node.scrollTop;
 });
 const sample=async duration=>page.evaluate(duration=>new Promise(resolve=>{
  const start=performance.now(),values=[];function frame(now){const node=document.querySelector('.worker-chat-scroll'),body=document.querySelector('[data-worker-message="reply"] .markdown-body');values.push({ms:Math.round(now-start),length:body.textContent.length,top:node.scrollTop,gap:node.scrollHeight-node.clientHeight-node.scrollTop});if(now-start<duration)requestAnimationFrame(frame);else resolve(values)}requestAnimationFrame(frame);
 }),duration);
 text+='\n\n'+('新增字素 👩🏽‍💻 保持连续。'.repeat(22));
 const reading=await sample(6000);
 check(reading.every(v=>Math.abs(v.top-before)<=1),'stream stole history position '+JSON.stringify({before,first:reading[0],last:reading.at(-1),firstMoved:reading.find(v=>Math.abs(v.top-before)>1)}));
 check(new Set(reading.map(v=>v.length)).size>8,'stream updates still arrive in whole polling batches');
 check(await page.evaluate(()=>replyNode===document.querySelector('[data-worker-message="reply"]')),'message identity was replaced');
 // Switching to retained history and back restores this task's reading intent
 // and displays its cached prefix directly, rather than replaying its history.
 await newTab.click();await pane.locator('.worker-history-toggle').click();await select('历史记录 17');
 await pane.locator('[data-worker-message="past-reply"]').waitFor();
 await newTab.click();await select(task.title);await body.waitFor();
 check(Math.abs(await scroll.evaluate(n=>n.scrollTop)-before)<=1,'switching tasks lost the original reading position');
 check((await body.textContent()).replace(/\s/g,'')===text.replace(/\s/g,''),'switching tasks replayed or lost the cached prefix');
 await page.evaluate(()=>{window.replyNode=document.querySelector('[data-worker-message="reply"]')});
 const beforeCorrection=(await body.textContent()).length;
 text+='\n\n'+('尚在呈现的旧增量。'.repeat(250));
 await page.waitForFunction(length=>document.querySelector('[data-worker-message="reply"] .markdown-body').textContent.length>length,beforeCorrection);
 check((await body.textContent()).replace(/\s/g,'')!==text.replace(/\s/g,''),'correction fixture did not create a reveal backlog');
 text=Array.from({length:60},(_,i)=>`修正段落 ${i+1}：权威正文替换此前内容，不保留旧的呈现积压。`).join('\n\n');
 await page.waitForFunction(expected=>document.querySelector('[data-worker-message="reply"] .markdown-body').textContent.replace(/\s/g,'')===expected.replace(/\s/g,''),text);
 check(await page.evaluate(()=>replyNode===document.querySelector('[data-worker-message="reply"]')),'correction replaced the native message identity');
 await scroll.evaluate(n=>{n.scrollTop=n.scrollHeight});await page.waitForTimeout(100);
 text+='\n\n'+('继续在底部自然跟随。'.repeat(20));
 const following=await sample(4500);
 check(following.at(-1).gap<=2,'manual return to bottom did not resume following');
 await page.emulateMedia({reducedMotion:'reduce'});
 await page.waitForFunction(expected=>document.querySelector('[data-worker-message="reply"] .markdown-body')?.textContent.replace(/\s/g,'')===expected.replace(/\s/g,''),text);
 const reducedBefore=(await body.textContent()).length;
 text+='\n\n'+('减少动态效果直接呈现。'.repeat(30));
 const reduced=await sample(4000);
 const reducedAfter=(await body.textContent()).length;
 check(reducedAfter>reducedBefore&&reduced.every(v=>v.length===reducedBefore||v.length===reducedAfter),'reduced-motion output was paced');
 check((await body.textContent()).replace(/\s/g,'')===text.replace(/\s/g,''),'reduced-motion output missing text');
 await page.emulateMedia({reducedMotion:'no-preference'});
 // End with a backlog: completion must expose all authoritative text immediately.
 // The task can end while its last item still carries an in-progress label.
 text+='\n\n'+('完成正文不重播。'.repeat(150));task.status='completed';
 await page.waitForFunction(()=>document.querySelector('[data-worker-message="reply"] .markdown-body')?.textContent.endsWith('完成正文不重播。'));
 await page.waitForTimeout(2700);
 check(page.url().endsWith('/current'),'completion changed selected task');
 check(await page.evaluate(()=>replyNode===document.querySelector('[data-worker-message="reply"]')),'completion remounted selected content');
 for(const mode of ['light','dark'])for(const width of [1440,390]){
  await page.emulateMedia({colorScheme:mode});await page.setViewportSize({width,height:900});
  check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'horizontal overflow');
  await page.screenshot({path:`${out}/fixture-${mode}-${width}.png`});
 }
 await page.locator('.desktop-split-toggle').click();
 await page.locator('.history-surface .composer-editor').waitFor();
 check(!calls.some(path=>/tasks\/(start|send|interrupt|cancel|report|ack)/.test(path)),'observer called execution endpoint');
 check(errors.length===0,errors.join('\n'));
 return {fixture:true,listRetry:true,taskSwitchRestoresReading:true,correctionFlushesBacklog:true,reducedMotionDirect:true,terminalTaskFlushesLiveItem:true,stableSelectionOnCompletion:true,readingTop:before,readingFrames:reading.length,readingStages:new Set(reading.map(v=>v.length)).size,followingFrames:following.length,finalBottomGap:following.at(-1).gap,errors};
}
