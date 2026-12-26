// Run with playwright-cli run-code --filename against script/input-menu-preview.mjs
// in a fresh context so no split-pane selections are restored from a prior run.
// The desktop bridge and Web routes serve only synthetic Worker reads.
async page=>{
 const base=new URL(page.url()).origin;
 const check=(ok,message)=>{if(!ok)throw Error(message);};
 const errors=[];page.on('pageerror',error=>errors.push(error.message));
 const task={id:'original',title:'Original fixture Worker',status:'running',createdAt:new Date().toISOString()};
 const second={...task,id:'second',title:'Second fixture Worker'};
 const row=(id,kind,text,turnKey='active',status='completed')=>({id,historyId:id,kind,text,turnKey,status,artifacts:[]});
 const input=row('input','user','Original fixture input');
 const reply=row('reply','assistant',Array.from({length:46},(_,i)=>'Retained paragraph '+i).join('\n\n'),'active','inProgress');
 const secondReply=row('second-reply','assistant','Second fixture reply','second','inProgress');
 const earlier=row('earlier','assistant','Earlier native page','previous');
 const latest=row('catch-up','assistant','Recovered persisted output');
 const cursor='original-before',olderCursor='original-older';
 const transcript=(items,before='')=>({status:'running',messages:items.map(item=>({id:item.id,role:item.kind,text:item.text})),
  history:{items,paged:true,before}});
 // Historical interaction notices follow the bounded native rows and can
 // outgrow the host's incremental request limit on a long-lived Worker.
 const archived=Array.from({length:514},(_,i)=>({...row('notice-'+i,'approvalNotice','approval'),interactionAfter:input.id}));
 const incoming={...row('new-question','approvalNotice','question'),interactionAfter:reply.id,status:'answered'};
 const deltas=[];
 let checkingLimit=true;
 let attempts=[],earlierFailures=0,observationFailures=0,listFailures=0;
 let sseOffline=true,streamMisses=0,streamResets=0,persisted=false,revision=1;
 let pageStarted,releasePage,onEarlierErrors;
 const read=async(method,args=[])=>{
  const [id,before]=args;
  attempts.push([method,id,before]);
  switch(method){
   case 'WorkerTasks':
    if(listFailures>0){listFailures--;throw Error('fixture list timeout');}
    return [task,second];
   case 'WorkerTaskUpdates':{
    check(id===task.id||id===second.id,'observation changed the original target');
    if(id===task.id&&observationFailures>0){observationFailures--;throw Error('fixture observation timeout');}
    const items=id===task.id?[input,reply]:[secondReply];
    if(checkingLimit){
     const known=before??{},count=Object.keys(known).length;
     items.push(...archived);
     if(deltas.length)items.push(incoming);
     const changed=items.filter(item=>known[item.id]!=='original');
     deltas.push({count,changed:changed.length});
     if(count>512)throw Error('worker_observation_checkpoint_invalid');
     return {observation:{task,items:changed,activeTurnKey:input.turnKey,revision:'same-native-rows'},
      rows:items.map(item=>({id:item.id,revision:'original'}))};
    }
    return {observation:{task:id===task.id?task:second,items,activeTurnKey:items[0].turnKey,revision:String(revision)},
     rows:items.map(item=>({id:item.id,revision:String(revision)}))};
   }
   case 'WorkerTaskHistory':
    check(id===task.id||id===second.id,'history changed the original target');
    if(id===second.id)return transcript([secondReply]);
    if(before===olderCursor){
     await new Promise(resolve=>{releasePage=resolve;pageStarted?.();});
     return transcript([row('late','assistant','Late original page','older')]);
    }
    if(before===cursor){
     if(earlierFailures>0){if(--earlierFailures===0)onEarlierErrors?.();throw Error('fixture earlier page timeout');}
     return transcript([earlier],olderCursor);
    }
    check(!before,'unknown native cursor');
    return transcript(persisted?[input,reply,latest]:[input,reply],cursor);
  }
 };
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const workerMethods=['WorkerTasks','WorkerTaskUpdates','WorkerTaskHistory'];
 await page.exposeFunction('fixtureWorkerRead',read);
 await page.addInitScript({content:source.replace('export const Call=','window.fixtureCall=')});
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:source.replace(
  'switch(method){',`switch(method){${workerMethods.map(method=>`case '${method}':`).join('')}return window.fixtureWorkerRead(method,args);case 'UpdateWorkerTaskWindowTitle':return;`
 )}));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-recovery',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events'){
   if(sseOffline){streamMisses++;return route.abort('connectionreset');}
   streamResets++;
   return route.fulfill({contentType:'text/event-stream',body:'event: reset\ndata: {}\n\n'});
  }
  const method=names[path],args=route.request().postDataJSON()?.args??[];
  if(workerMethods.includes(method)){
   try{return await route.fulfill({json:{value:await read(method,args)}});}
   catch{return route.fulfill({status:503,json:{error:'fixture_connection_lost'}});}
  }
  check(!/\/tasks\/(?:worker-continue|worker-stop|start|send|interrupt)/.test(path),'observer called a Worker mutation');
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 await page.setViewportSize({width:1280,height:900});
 await page.emulateMedia({reducedMotion:'reduce'});
 const chat=page.locator('.worker-chat:visible'),notice=chat.locator('.worker-chat-notice'),scroll=chat.locator('.worker-chat-scroll');
 const visibleReply=chat.locator('[data-worker-message="reply"]');
 const anchor=chat.locator('[data-worker-message="input"]');
 const relativeTop=selector=>chat.locator(selector).evaluate(node=>{
  const viewport=node.closest('.worker-chat-scroll');
  return node.getBoundingClientRect().top-viewport.getBoundingClientRect().top;
 });
 const select=title=>page.locator('.desktop-worker-row').filter({hasText:title}).click();
 const watchNotice=()=>chat.evaluate(node=>{
  const samples=[];window.workerNoticeSamples=samples;
  new MutationObserver(()=>{
   const notice=node.querySelector('.worker-chat-notice');
   if(notice)samples.push(notice.textContent);
  }).observe(node,{childList:true,subtree:true});
 });
 const verifyRecovery=async surface=>{
  await visibleReply.waitFor();
  await watchNotice();
  observationFailures=1;
  reply.text+='\n\nResumed live observation '+surface;
  revision++;
  await visibleReply.getByText('Resumed live observation '+surface,{exact:true}).waitFor();
  check((await page.evaluate(()=>window.workerNoticeSamples)).length===0,surface+' flashed a notice after one observation error');
  earlierFailures=2;
  const earlierErrors=new Promise(resolve=>{onEarlierErrors=resolve;});
  await scroll.hover();await page.mouse.wheel(0,-10000);
  await earlierErrors;
  check(await notice.count()===0,surface+' showed a failed page banner');
  await anchor.waitFor();
  const previous=await relativeTop('[data-worker-message="input"]');
  check(await visibleReply.count()===1,surface+' lost messages while history was unavailable');
  check(await chat.getAttribute('data-updates')==='available',surface+' marked live observation unavailable after a page failure');
  reply.text+='\n\nLive while earlier reading retries '+surface;
  revision++;
  await visibleReply.getByText('Live while earlier reading retries '+surface,{exact:true}).waitFor();
  await chat.locator('[data-worker-message="earlier"]').waitFor({state:'attached'});
  await notice.waitFor({state:'hidden'});
  check(await chat.locator('[data-worker-message="earlier"]').count()===1,surface+' duplicated the recovered page');
  check(await visibleReply.count()===1,surface+' duplicated the live reply');
  check(Math.abs(await relativeTop('[data-worker-message="input"]')-previous)<=1,surface+' moved the reading anchor during page recovery');
  check(attempts.filter(([method,id,before])=>method==='WorkerTaskHistory'&&id===task.id&&before===cursor).length===3,
   surface+' did not retry the exact cursor once per attempt');
  check((await page.evaluate(()=>window.workerNoticeSamples)).length===0,surface+' announced retrying an earlier page');
 };
 await page.goto(base+'/?surface=worker-task&task='+task.id);
 const newQuestion=chat.locator('[data-worker-message="new-question"]');
 await page.waitForFunction(()=>document.querySelector('[data-worker-message="new-question"],.worker-chat[data-updates="unavailable"]'));
 check(deltas[1]?.count===512,'Worker checkpoint rejected or incremental reads disabled: '+JSON.stringify(deltas));
 check(deltas[1].changed===5,'only rows outside the checkpoint should be retransmitted');
 check(await newQuestion.count()===1&&await visibleReply.count()===1,'incremental window lost the live reply or latest interaction');
 checkingLimit=false;
 await page.reload();
 await verifyRecovery('desktop window');
 attempts=[];
 await page.goto(base+'/?surface=context');
 await page.locator('.desktop-split-toggle').click();
 await select(task.title);
 await verifyRecovery('desktop split pane');
 // Keep SSE disconnected through Web startup. The read routes still own Worker updates.
 attempts=[];listFailures=1;
 await page.goto(base+'/web.html#/chat');
 await page.evaluate(()=>{
  window.fixtureListNotice=false;
  new MutationObserver(()=>{
   if(document.querySelector('.desktop-worker-list-scroll .text-action'))window.fixtureListNotice=true;
  }).observe(document.body,{childList:true,subtree:true});
 });
 await page.locator('.desktop-split-toggle').click();
 await select(task.title);
 check(!await page.evaluate(()=>window.fixtureListNotice),'one missed list read flashed a notice');
 await verifyRecovery('Web');
 check(streamMisses>0,'Web fixture did not exercise an SSE disconnect');
 const beforeReconnect=await scroll.evaluate(node=>node.scrollTop);
 persisted=true;sseOffline=false;
 await chat.locator('[data-worker-message="catch-up"]').waitFor();
 check(streamResets>0,'Web fixture never reconnected the SSE stream');
 check(Math.abs(await scroll.evaluate(node=>node.scrollTop)-beforeReconnect)<=1,'SSE recovery moved the reading position');
 check(await visibleReply.count()===1,'SSE recovery duplicated the same message ID');
 // Hold an original page until after selecting a different Worker.
 const pendingPage=new Promise(resolve=>{pageStarted=resolve;});
 await scroll.hover();await page.mouse.wheel(0,-10000);
 await pendingPage;
 const aborted=page.waitForEvent('requestfailed',{predicate:request=>request.url().endsWith('/worker-history')&&request.postDataJSON()?.args?.[1]===olderCursor});
 await page.locator('.desktop-worker-pane .worker-tab-add').click();
 await select(second.title);
 await chat.locator('[data-worker-message="second-reply"]').waitFor();
 await aborted;
 releasePage();
 check(await chat.locator('[data-worker-message="late"],[data-worker-message="reply"]').count()===0,'late original page landed on another task');
 check(await notice.count()===0,'original task notice leaked to another task');
 check(errors.length===0,errors.join('\n'));
 return {desktop:'window and split-pane observation and earlier-page recovery',web:'same recovery plus SSE reconnect and late page fencing'};
}
