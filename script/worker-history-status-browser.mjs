// Run against script/input-menu-preview.mjs. Both transports use only synthetic tasks.
async page=>{
 const base=new URL(page.url()).origin;
 const out='output/playwright/worker-history-status';
 const check=(condition,message)=>{if(!condition)throw Error(message);};
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const original={id:'original',title:'Original Worker',runtime:'codex',createdAt:new Date().toISOString()};
 const other={...original,id:'other',title:'Other Worker',status:'running'};
 const empty={...original,id:'empty',title:'Empty Worker',status:'completed'};
 const startReceipts=[{...original,status:'running'},{...other,status:'unknown'},{...empty,status:'interrupted'}];
 const row=(id,kind,text,turnKey,status='completed')=>({id,historyId:id,kind,text,turnKey,status,artifacts:[]});
 const input=row('first-input','user','Fixture first input','turn-one');
 const reply=row('first-reply','assistant','Fixture first result','turn-one');
 const followup=row('next-input','user','Fixture follow-up','turn-two');
 const nextReply=row('next-reply','assistant','Fixture follow-up result','turn-two');
 let status,items,revision,mode,historyDown,release,enteredHold,attempts;
 const reset=()=>{
  status='completed';items=[input,reply];revision=1;mode='ready';historyDown=true;release=undefined;enteredHold=undefined;attempts=[];
 };
 reset();
 const change=next=>{status=next;revision++;};
 const task=()=>({...original,status});
 const read=async(method,args)=>{
  const [id]=args;
  attempts.push([method,...args]);
  if(method==='WorkerTasks')return [task(),other,empty];
  if(method==='UpdateWorkerTaskWindowTitle')return;
  check(id===original.id||id===empty.id,'read or action targeted a different Worker');
  if(method==='ContinueWorkerTask'){
   check(id===original.id&&args[1]&&args[2]===followup.text,'follow-up lost its task, request ID or text');
   items=[input,reply,followup];change('running');
   return {id:args[1],outcome:'accepted'};
  }
  if(method==='WorkerTaskHistory'){
   check(!args[1],'unexpected history cursor');
   if(id===empty.id&&historyDown)throw Error('fixture history failure');
   const rows=id===empty.id?[]:items;
   return {status:id===empty.id?empty.status:status,messages:rows.map(item=>({id:item.id,role:item.kind,text:item.text})),
    history:{items:rows,paged:true}};
  }
  if(mode==='fail-once'){
   mode='hold';throw Error('fixture transient observation failure');
  }
  if(mode==='hold')await new Promise(resolve=>{release=resolve;enteredHold?.();});
  if(mode==='down')throw Error('fixture sustained observation failure');
  const selected=id===empty.id?empty:task(),rows=id===empty.id?[]:items;
  return {observation:{
   task:selected,items:rows,revision:String(revision),canContinue:selected.status==='completed',
   activeTurnKey:status==='running'?'turn-two':undefined,stopToken:status==='running'?'original-stop-token':undefined,
  },rows:rows.map(item=>({id:item.id,revision:String(revision)}))};
 };
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const methods=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const workerMethods=['WorkerTasks','WorkerTaskUpdates','WorkerTaskHistory','ContinueWorkerTask','UpdateWorkerTaskWindowTitle'];
 const fixture=source.replace("case 'LanguagePreferences':return {preference:'zh-CN',locale:'zh-CN',revision:1};",
  "case 'LanguagePreferences':{const locale=params.get('fixtureLocale');return {preference:locale,locale,revision:1};}")
  +`\nwindow.fixtureTaskData(${JSON.stringify(startReceipts)});\n`;
 await page.exposeFunction('readWorkerStatusFixture',read);
 await page.addInitScript({content:fixture.replace('export const Call=','window.fixtureCall=')});
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:fixture.replace(
  'switch(method){',`switch(method){${workerMethods.map(method=>`case '${method}':`).join('')}return window.readWorkerStatusFixture(method,args);`
 )}));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-status',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  const method=methods[path],args=route.request().postDataJSON()?.args??[];
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  if(workerMethods.includes(method)){
   try{return await route.fulfill({json:{value:await read(method,args)}});}
   catch{return route.fulfill({status:503,json:{error:'fixture_connection_lost'}});}
  }
  const value=await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 const texts={
  en:{completed:'Completed',running:'Running',read:'Read again',continue:'Continue',stop:'Stop',
   updates:'Task updates are unavailable.',history:'Task history is unavailable.',empty:'No task messages are available to display.'},
  'zh-CN':{completed:'已完成',running:'运行中',read:'重新读取',continue:'继续',stop:'停止',
   updates:'暂时无法获取任务更新。',history:'暂时无法读取任务历史。',empty:'暂无可显示的任务消息。'},
 };
 await page.setViewportSize({width:1290,height:860});
 await page.emulateMedia({colorScheme:'light',reducedMotion:'no-preference'});
 const card=id=>page.locator(`[data-message-id="task-start:${id}"] .task-message-action`);
 const cardStatus=id=>card(id).locator('.task-message-status');
 const pane=page.locator('.worker-chat:visible'),header=pane.locator('.worker-chat-status');
 const notice=pane.locator('.worker-chat-notice'),composer=pane.locator('textarea');
 const toggle=page.locator('.desktop-split-toggle');
 const message=id=>pane.locator(`[data-worker-message="${id}"]`);
 const neutral=async entry=>{
  await cardStatus(entry.id).waitFor({state:'hidden'});
  check(await card(entry.id).getAttribute('aria-label')===entry.title,'historical badge leaked into the entry label');
  check(await card(entry.id).locator('.task-message-icon').evaluate(icon=>icon.querySelector('svg')&&icon.getAnimations({subtree:true}).length===0),'neutral entry has no static icon');
 };
 const oneNotice=async(text,retry)=>{
  await notice.getByText(text,{exact:true}).waitFor();
  check(await notice.count()===1&&await pane.locator('.worker-chat-empty').count()===0,'read failure appeared in multiple places');
  await notice.getByRole('button',{name:retry,exact:true}).waitFor();
 };
 for(const [locale,t] of Object.entries(texts)){
  reset();
  await page.goto(base+`/web.html?fixtureLocale=${locale}#/chat`);
  await page.waitForFunction(locale=>document.documentElement.lang===locale,locale);
  await card(original.id).waitFor();
  for(const entry of startReceipts)await neutral(entry);
  check(attempts.length===0,'chat capsules started their own Worker reads');
  await toggle.click();
  await cardStatus(original.id).getByText(t.completed,{exact:true}).waitFor();
  await cardStatus(other.id).getByText(t.running,{exact:true}).waitFor();
  check(attempts.every(([method])=>method==='WorkerTasks'),'the task list started a per-capsule read');
  await toggle.click();
  await neutral(original);
  await card(original.id).click();
  await header.getByText(t.completed,{exact:true}).waitFor();
  await cardStatus(original.id).getByText(t.completed,{exact:true}).waitFor();
  await neutral(other);
  await message(reply.id).waitFor();
  await page.screenshot({path:`${out}/${locale}-completed.png`});

  await composer.fill(followup.text);
  await pane.getByRole('button',{name:t.continue,exact:true}).click();
  await cardStatus(original.id).getByText(t.running,{exact:true}).waitFor();
  await message(followup.id).waitFor();
  await pane.getByRole('button',{name:t.stop,exact:true}).waitFor();
  items=[input,reply,followup,nextReply];change('completed');
  await cardStatus(original.id).getByText(t.completed,{exact:true}).waitFor();
  await message(nextReply.id).waitFor();

  await toggle.click();
  await neutral(original);
  mode='hold';
  const reopening=new Promise(resolve=>{enteredHold=resolve;});
  await card(original.id).click();
  await message(nextReply.id).waitFor();
  await neutral(original);
  await header.waitFor({state:'hidden'});
  await reopening;
  check(await pane.getByRole('button',{name:t.continue,exact:true}).isDisabled(),'reopen used a cached action guard');
  enteredHold=undefined;
  mode='ready';release();
  await header.getByText(t.completed,{exact:true}).waitFor();

  await pane.evaluate(node=>{
   window.workerReadNotices=[];
   new MutationObserver(()=>{
    const notice=node.querySelector('.worker-chat-notice');
    if(notice)window.workerReadNotices.push(notice.textContent);
   }).observe(node,{childList:true,subtree:true});
  });
  await composer.fill('Preserved fixture draft');
  release=undefined;mode='fail-once';
  await header.waitFor({state:'hidden'});
  await neutral(original);
  await message(nextReply.id).waitFor();
  check(await notice.count()===0,'one failed observation flashed a banner');
  // Let the pending read recover with the same revision and content.
  mode='ready';release?.();
  await header.getByText(t.completed,{exact:true}).waitFor();
  check((await page.evaluate(()=>window.workerReadNotices)).length===0,'transient recovery announced a failure');
  check(await composer.inputValue()==='Preserved fixture draft','transient recovery erased the Worker draft');

  mode='down';
  await oneNotice(t.updates,t.read);
  await header.waitFor({state:'hidden'});
  await neutral(original);
  await message(nextReply.id).waitFor();
  await page.screenshot({path:`${out}/${locale}-history-retained.png`});
  mode='ready';
  await notice.getByRole('button',{name:t.read,exact:true}).click();
  await notice.waitFor({state:'hidden'});
  await header.getByText(t.completed,{exact:true}).waitFor();
  check(await message(nextReply.id).count()===1&&await composer.inputValue()==='Preserved fixture draft','recovery duplicated history or lost the draft');
  check(attempts.filter(([method])=>method==='ContinueWorkerTask').length===1,'read recovery replayed the follow-up');

  await card(empty.id).click();
  await oneNotice(t.history,t.read);
  await header.getByText(t.completed,{exact:true}).waitFor();
  await cardStatus(empty.id).getByText(t.completed,{exact:true}).waitFor();
  await neutral(original);
  await page.screenshot({path:`${out}/${locale}-history-unavailable.png`});
  historyDown=false;
  const retryRead=page.waitForRequest(request=>request.url().endsWith('/worker-history')&&request.postDataJSON()?.args?.[0]===empty.id);
  await notice.getByRole('button',{name:t.read,exact:true}).click();
  await retryRead;
  await pane.getByText(t.empty,{exact:true}).waitFor();
  await notice.waitFor({state:'hidden'});
  check(attempts.filter(([method])=>method==='ContinueWorkerTask').length===1,'history retry replayed the follow-up');
  await toggle.click();
 }
 reset();
 await page.goto(base+'/?surface=worker-task&task=original&fixtureLocale=en');
 await header.getByText(texts.en.completed,{exact:true}).waitFor();
 await message(reply.id).waitFor();
 mode='down';
 await oneNotice(texts.en.updates,texts.en.read);
 await header.waitFor({state:'hidden'});
 check(attempts.findLast(([method])=>method==='UpdateWorkerTaskWindowTitle')?.[2]==='Original Worker · Codex',
  'standalone window title showed a stale status');
 mode='ready';
 await notice.waitFor({state:'hidden'});
 await header.getByText(texts.en.completed,{exact:true}).waitFor();
 check(errors.length===0,errors.join('\n'));
 return {web:Object.keys(texts),desktop:'standalone current status and silent read recovery',followupsPerWebLocale:1};
};
