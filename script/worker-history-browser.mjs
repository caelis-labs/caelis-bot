// Run with playwright-cli run-code --filename against script/input-menu-preview.mjs.
// Exercises production standalone desktop and Web Worker views with synthetic data.
async page=>{
 const base=new URL(page.url()).origin;
 const check=(value,message)=>{if(!value)throw Error(message)};
 const errors=[];page.on('pageerror',error=>errors.push(error.message));
 const task={id:'fixture-history',title:'多轮工作台夹具',workspace:'',status:'completed',createdAt:new Date().toISOString()};
 const items=Array.from({length:22},(_,index)=>{
  const n=index+1,turnKey='turn-'+n;
  return [
   {id:turnKey+'-user',kind:'user',text:n===1?'初始委派：整理公开发布记录':'相同的后续输入'},
   {id:turnKey+'-tool',kind:'activity',text:'合成工具输出 '+n,workerTool:{kind:'execute',title:'检查记录 '+n}},
   {id:turnKey+'-final',kind:'assistant',workerPhase:'final_answer',text:'本轮结果 '+n},
  ].map(item=>({...item,historyId:'native-'+item.id,turnKey,status:'completed',artifacts:[]}));
 }).flat();
 const conversation={status:task.status,messages:items.filter(item=>item.kind!=='activity')
  .map(item=>({id:item.historyId,role:item.kind,text:item.text})),
 history:{items,elapsedMs:{'turn-1':63212,'turn-22':125000}}};
 // A cold observation knows only the last turn and lacks its initial input.
 const observation={task,items:[items.at(-1),items.at(-2)],revision:'last-turn-only',canContinue:true};
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const methods={
  WorkerTasks:[task],
  WorkerTaskConversation:conversation,
  WorkerTaskObservation:observation,
  WorkerTaskUpdates:{observation,rows:observation.items.map(row=>({id:row.id,revision:row.id}))},
 };
 await page.addInitScript({content:source.replace('export const Call=','window.fixtureCall=')});
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:source.replace(
  'switch(method){',`switch(method){case 'WorkerTasks':case 'WorkerTaskHistory':case 'WorkerTaskConversation':case 'WorkerTaskObservation':case 'WorkerTaskUpdates':return (${JSON.stringify(methods)})[method==='WorkerTaskHistory'?'WorkerTaskConversation':method];case 'UpdateWorkerTaskWindowTitle':return;`
 )}));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-history',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  const method=names[path]==='WorkerTaskHistory'?'WorkerTaskConversation':names[path],args=route.request().postDataJSON()?.args??[];
  if(Object.hasOwn(methods,method))return route.fulfill({json:{value:methods[method]}});
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 await page.setViewportSize({width:1280,height:900});
 const earlier=page.locator('.worker-chat-earlier');
 const firstInput=page.locator('[data-worker-message="native-turn-1-user"]');
 const verify=async surface=>{
  await page.locator('[data-worker-message="native-turn-22-final"]').waitFor();
  check(!await earlier.count(),'manual history control is still present');
  check(await firstInput.count()===0,surface+' rendered beyond the initial page');
  check(await page.locator('[data-worker-message="native-turn-22-final"]').count()===1,surface+' duplicated the latest result');
  await page.locator('.worker-chat-scroll').hover();
  await page.mouse.wheel(0,-100000);
  await firstInput.waitFor();
  const turns=await page.locator('.worker-turn').evaluateAll(nodes=>nodes.map(node=>({
   ids:[...node.querySelectorAll('article[data-worker-message]')].map(row=>row.dataset.workerMessage),
   process:node.querySelector('.worker-turn-process > button')?.textContent,
   expanded:node.querySelector('.worker-turn-process > button')?.getAttribute('aria-expanded'),
  })));
  check(turns.length===22,surface+' lost or fragmented a turn on pagination');
  for(const [i,turn] of turns.entries()){
   const prefix='native-turn-'+(i+1);
   check(turn.ids.join()===prefix+'-user,'+prefix+'-final',surface+' reordered turn '+(i+1));
   check(turn.expanded==='false',surface+' did not default completed turn '+(i+1)+' to collapsed');
   const expected=i===0?'用时 1m 3s':i===21?'用时 2m 5s':'已完成';
   check(turn.process===expected,surface+' displayed an incorrect or unsupported process summary on turn '+(i+1)+': '+turn.process);
  }
  const first=page.locator('.worker-turn').first();
  await first.locator('.worker-turn-process > button').click();
  check(await first.locator('.worker-tool-group').count()===0,surface+' nested a single command');
  await first.locator('.worker-tool-details > button').click();
  check(await first.getByText('合成工具输出 1',{exact:true}).isVisible(),surface+' lost the historical tool output');
  check(await first.getByText('本轮结果 1',{exact:true}).isVisible(),surface+' hid the final answer inside the tool process');
 };
 const openWeb=async()=>{
  await page.goto(base+'/web.html#/chat');
  await page.locator('.desktop-split-toggle').click();
  await page.locator('.desktop-worker-row').filter({hasText:task.title}).click();
 };
 const openDesktop=()=>page.goto(base+'/?surface=worker-task&task='+task.id);
 await openDesktop();await verify('desktop first open');
 await openDesktop();await verify('desktop reopen');
 await openWeb();await verify('Web first open');
 await page.reload();await verify('Web reopen');
 check(errors.length===0,'uncaught renderer errors: '+errors.join(', '));
 return {desktop:'first open, earlier page, reopen',web:'first open, earlier page, reopen',turns:22,observationTurns:1};
}
