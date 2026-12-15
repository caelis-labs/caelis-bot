// Run with playwright-cli run-code --filename against script/input-menu-preview.mjs.
// Synthetic IDs, timing and content with the native sequence of interest.
async page=>{
 const base=new URL(page.url()).origin,out='output/playwright/worker-timeline-order',errors=[];
 const check=(value,message)=>{if(!value)throw Error(message)};
 page.on('pageerror',error=>errors.push(error.message));
 const row=(id,turnKey,kind,text,extra={})=>({id,historyId:id,turnKey,kind,text,status:'completed',artifacts:[],...extra});
 const reply=(id,turn,text,workerPhase)=>row(id,turn,'assistant',text,{workerPhase});
 const tool=(id,turn,title,text,status='completed')=>row(id,turn,'activity',text,{status,workerTool:{kind:'execute',title}});
 const original=tool('a-tool','a','fixture-check','截至目前，已检查 3 条记录');
 const updated={...original,text:'原工具补齐结果：4 条记录通过'};
 const liveTool=tool('c-tool','c','fixture-verify','正在读取测试记录','inProgress');
 const doneTool={...liveTool,text:'检查完成：记录齐全',status:'completed'};
 const first=[
  row('a-input','a','user','整理测试报告，列出待核对的记录。'),
  reply('a-progress','a','我会先核对已有记录。','commentary'),
  original,
  row('a-steer','a','user','补充要求：时间统一用 UTC。'),
  reply('a-progress-2','a','正在按 UTC 验证记录。','commentary'),
  tool('a-second','a','fixture-check-utc','UTC 格式通过'),
  reply('a-final','a','报告已统一使用 UTC，核对完成。','final_answer'),
  tool('a-cleanup','a','fixture-cleanup','先前启动的进程在本轮结束后关闭','failed'),
 ];
 const second=[
  row('b-input','b','user','接着检查发布清单。'),
  tool('b-tool','b','fixture-check-list','清单格式正确'),
  reply('b-final','b','发布清单已核对。','final_answer'),
 ];
 const third=[
  row('c-input','c','user','复查归档索引。'),
  liveTool,
  row('c-steer','c','user','只检查最近一项。'),
  reply('c-progress','c','已找到最近一项，正在确认。','commentary'),
 ];
 const final=reply('c-final','c','最近一项已归档。','final_answer');
 const task={id:'fixture-timeline',title:'Worker 多轮顺序回放',workspace:'',status:'running'};
 const approval={id:'fixture-timeline-approval',owner:'task',taskTitle:task.title,title:'查看合成归档索引',status:'pending',questions:[],
  choices:[{id:'allow',label:'允许这一次',scope:'allow_once'},{id:'deny',label:'拒绝',scope:'reject_once'}]};
 const expiredReceipt={shortId:'Q1',binding:'fixture-expired-receipt',state:'unknown',reason:'deadline',expiresAt:1};
 const conversation=(status,items,elapsedMs)=>({status,history:{items,elapsedMs},messages:items
  .filter(i=>i.kind==='user'||i.kind==='assistant').map(i=>({id:i.id,role:i.kind,text:i.text}))});
 const elapsed={'a':63000,'b':2050};
 const before=[...first,...second],settled=[...before.map(i=>i.id===original.id?updated:i),...third.map(i=>i.id===liveTool.id?doneTool:i),final];
 const stages=[
  [second.at(-1),...third.slice(0,2)],
  [second.at(-1),...third],
  [...third,{...final,status:'inProgress',text:'正在归档…'},updated],
  [doneTool,final],
 ];
 const fixtures=stages.map((observed,stage)=>{
  const finished=stage===3,current={...task,status:finished?'completed':'running'};
  const nativeRows=finished?settled:[...before,third[0]];
  const observation={task:current,items:observed,revision:'fixture-'+stage,activeTurnKey:finished?undefined:'c',canContinue:finished,
   approvals:finished?[]:[approval],questions:[expiredReceipt]};
  return {WorkerTasks:[current],WorkerTaskConversation:conversation(current.status,nativeRows,finished?{...elapsed,c:7100}:elapsed),
   WorkerTaskObservation:observation,WorkerTaskUpdates:{observation,rows:observed.map(row=>({id:row.id,revision:stage+':'+row.id}))}};
 });
 let stage=0;
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 // Reopening the workbench must not destroy in-flight web fixture calls.
 const runtime=await page.context().newPage();
 await runtime.addScriptTag({content:source.replace('export const Call=','window.fixtureCall=')});
 await page.bringToFront();
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:source.replace(
  'switch(method){',`switch(method){case 'WorkerTasks':case 'WorkerTaskHistory':case 'WorkerTaskConversation':case 'WorkerTaskObservation':case 'WorkerTaskUpdates':return (${JSON.stringify(fixtures)})[Number(sessionStorage.getItem('timeline-stage')||0)][method==='WorkerTaskHistory'?'WorkerTaskConversation':method];case 'UpdateWorkerTaskWindowTitle':return;`
 )}));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-timeline',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  const method=names[path]==='WorkerTaskHistory'?'WorkerTaskConversation':names[path],args=route.request().postDataJSON()?.args??[];
  if(Object.hasOwn(fixtures[stage],method))return route.fulfill({json:{value:fixtures[stage][method]}});
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await runtime.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  if(method==='ChatSnapshot'&&value.snapshot){
   value.snapshot.approvals=fixtures[stage].WorkerTaskObservation.approvals;
  }
  return route.fulfill({json:{value}});
 });
 const setStage=async next=>{stage=next;await page.evaluate(v=>sessionStorage.setItem('timeline-stage',v),String(next));};
 const at=id=>page.locator(`.worker-chat [data-worker-message="${id}"]`);
 const scroll=page.locator('.worker-chat .worker-chat-scroll');
 const turnProcess=index=>page.locator('.worker-turn').nth(index).locator(':scope > .worker-turn-process > button');
 const checkSegments=async(index,...expected)=>{
  const states=await turnProcess(index).evaluateAll(buttons=>buttons.map(b=>b.getAttribute('aria-expanded')==='true'));
  check(states.join()===expected.join(),`turn ${index} process states: expected ${expected}, got ${states}`);
 };
 const openTurn=async index=>{
  for(const trigger of await turnProcess(index).all()){
   if(await trigger.getAttribute('aria-expanded')==='false')await trigger.click();
  }
 };
 const verifyTimeline=async finished=>{
  await at('a-input').waitFor();
  await at('a-final').waitFor();
  await at('b-input').waitFor();
  await at('b-final').waitFor();
  await at('c-input').waitFor();
  if(finished){
   await at('c-final').waitFor();
   check(await turnProcess(2).filter({hasText:'用时 7s'}).count()===1,'completed turn c duration missing or repeated');
  }else{
   await at('c-steer').waitFor();
   await at('c-progress').waitFor();
  }
  check(await turnProcess(0).filter({hasText:'用时 1m 3s'}).count()===1,'native elapsed time lost or repeated');
  check(await page.locator('.worker-group-count').count()===0,'tool group count leaked into summary');
  check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'workbench overflows horizontally');
 };
 const openToolInTurn=async (turnIndex,id)=>{
  await openTurn(turnIndex);
  const groupButtons=page.locator('.worker-turn').nth(turnIndex).locator('.worker-tool-group > button');
  const count=await groupButtons.count();
  for(let i=0;i<count;i++){
   const trigger=groupButtons.nth(i);
   if(await trigger.getAttribute('aria-expanded')==='false')await trigger.click();
   if(await at(id).count())break;
  }
  const button=at(id).locator('> button');
  if(await button.getAttribute('aria-expanded')==='false')await button.click();
 };
 const live=async surface=>{
  await at('c-input').waitFor();
  await turnProcess(2).first().waitFor();
  await checkSegments(0,false);
  await checkSegments(2,true);
  await turnProcess(2).first().click();
  await setStage(1);
  await verifyTimeline(false);
  await checkSegments(2,false);
  await page.reload();
  await verifyTimeline(false);
  await checkSegments(2,true);
  await page.locator('.worker-turn[data-turn-state="running"] .worker-tool-group').waitFor();
  await page.screenshot({path:out+'/'+surface+'-steer.png'});
  const bell=page.locator('.interaction-trigger');
  const drawer=page.locator('.approval-dock-panel');
  await page.locator('[data-interaction-drawer][data-count="1"]').waitFor();
  check(await bell.count()===1,'Worker approval entry duplicated outside the header');
  await bell.click();
  await drawer.getByRole('button',{name:'拒绝 · 一次',exact:true}).waitFor();
  await verifyTimeline(false);
  await page.screenshot({path:out+'/'+surface+'-header-approval.png'});
  await page.keyboard.press('Escape');
  await drawer.waitFor({state:'hidden'});
  await openToolInTurn(0,'a-tool');
  await page.evaluate(()=>window.originalTool=document.querySelector('[data-worker-message="a-tool"]'));
  await turnProcess(2).first().click();
  await setStage(2);
  await at(final.id).getByText('正在归档…',{exact:true}).waitFor();
  await checkSegments(2,false);
  await turnProcess(2).first().click();
  await at('a-tool').getByText(updated.text,{exact:true}).waitFor();
  check(await page.evaluate(()=>window.originalTool===document.querySelector('[data-worker-message="a-tool"]')),surface+' recreated the original item on a late update');
  await checkSegments(0,true);
  await at('a-steer').waitFor();
  await at('a-progress-2').waitFor();
  check(await page.locator('.worker-turn').first().locator('[data-worker-message="a-final"]').count()===1,surface+' duplicated final reply');
  // The post-final operation remains accessible inside the expanded turn process.
  await openToolInTurn(0,'a-cleanup');
  await at('a-cleanup').getByText('先前启动的进程在本轮结束后关闭',{exact:true}).waitFor();
  await at('a-final').evaluate(el=>el.scrollIntoView({block:'center'}));
  await page.screenshot({path:out+'/'+surface+'-expanded.png'});
  await setStage(3);
  await page.locator('.worker-turn > [data-worker-message="c-final"]').getByText(final.text,{exact:true}).waitFor();
  await checkSegments(2,true);
  await checkSegments(0,true);
  check(await at(final.id).count()===1,surface+' duplicated the settled reply');
  await at(final.id).scrollIntoViewIfNeeded();
  await page.screenshot({path:out+'/'+surface+'-settled.png'});
  await page.reload();
  await verifyTimeline(true);
  await checkSegments(0,false);
  await checkSegments(2,false);
  await bell.waitFor({state:'detached'});
  check(await at(final.id).count()===1,'reopen lost or duplicated the final reply');
  await page.screenshot({path:out+'/'+surface+'-reopen.png'});
 };
 await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
 await page.setViewportSize({width:1240,height:976});
 await setStage(0);
 await page.goto(base+'/?surface=worker-task&task='+task.id);
 await live('desktop-bridge');
 await setStage(0);
 await page.goto(base+'/web.html#/task/'+task.id);
 await page.locator('.desktop-worker-pane .worker-chat').waitFor();
 await live('web-split');
 await page.setViewportSize({width:390,height:850});
 await page.locator('.desktop-chat-pane').waitFor({state:'hidden'});
 await page.locator('.desktop-worker-pane').waitFor();
 await verifyTimeline(true);
 await turnProcess(0).focus();
 await page.locator('.worker-tab-tooltip').waitFor({state:'hidden'});
 await openToolInTurn(0,'a-cleanup');
 await at('a-cleanup').getByText('先前启动的进程在本轮结束后关闭',{exact:true}).waitFor();
 await scroll.evaluate(el=>el.scrollTop=0);
 await page.screenshot({path:out+'/web-narrow.png'});
 await turnProcess(0).last().click();
 await at('a-cleanup').waitFor({state:'hidden'});
 await verifyTimeline(true);
 await page.unrouteAll({behavior:'wait'});
 await runtime.close();
 check(errors.length===0,'uncaught renderer errors: '+errors.join(', '));
 return {desktop:'live, turn collapse, manual preserve, reopen, header approval',web:'live, turn collapse, manual preserve, reopen, 390px narrow',rows:settled.length,errors:errors.length};
}
