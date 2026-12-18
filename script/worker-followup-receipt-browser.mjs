// Run with playwright-cli run-code --filename against script/input-menu-preview.mjs.
async page => {
 const origin=new URL(page.url()).origin;
 const source=await (await page.request.get(origin+'/wails/runtime.js')).text();
 const task={id:'followup-identity',title:'Original Worker',status:'completed',statusCurrent:true,workspace:'',createdAt:new Date().toISOString()};
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const workerMethods=`switch(method){
  case 'WorkerTasks':return [${JSON.stringify(task)}];
  case 'WorkerTaskHistory':case 'WorkerTaskConversation':return {status:'completed',messages:[]};
  case 'WorkerTaskUpdates':return null;
  case 'WorkerTaskObservation':return window.followupFixture.observation();
  case 'SteerWorkerTask':return window.followupFixture.steer(...args);
  case 'StopWorkerTask':return window.followupFixture.stop(...args);
  case 'ContinueWorkerTask':return window.followupFixture.send(args[1],args[2]);
  case 'WorkerTaskReceipt':return window.followupFixture.receipt(args[1]);
  case 'UpdateWorkerTaskWindowTitle':return;`;
 const runtime=source.replace('switch(method){',workerMethods);
 await page.addInitScript({content:runtime.replace('export const Call=','window.fixtureCall=')});
 await page.addInitScript(task=>{
  let request='',pending=false,live=false,mode='',steers=[],stops=[],proof,submissions=[],checks=[],failCheck=false,row;
  let hold,marker,owner='current-owner',second=false;
  const history=[
   {id:'first',historyId:'first',requestId:'first',turnKey:'previous',kind:'user',status:'completed',text:'First assignment'},
   {id:'answer',historyId:'answer',turnKey:'previous',kind:'assistant',status:'completed',text:'First result'},
  ];
  const tool={id:'read',historyId:'read',turnKey:'next',kind:'tool',status:'running',text:'Checking changes',workerTool:{kind:'read',title:'fixture.go'}};
  window.followupFixture={
   holdReceipt:()=>{hold=Promise.withResolvers();},
   releaseReceipt:()=>{hold.resolve();hold=undefined;},
   markTarget:(label,token)=>{
    mode=token?'steer':'';
    owner=token;
    task.status=token?'working':'completed';
    marker={id:label,kind:'assistant',text:label,turnKey:'original',status:'completed'};
   },
   secondRound:()=>{
    second=true;
    request='second-send';pending=true;live=true;proof={id:request,outcome:'unknown',pending:true};
    task.status='running';task.canPromptWhileActive=true;
    row={id:request,historyId:request,requestId:request,turnKey:'next',kind:'user',text:'Review the changes',status:'pending'};
   },
   disconnect:()=>{
    proof={id:request,outcome:'unknown'};row={...row,status:'unknown'};
    task.status='unknown';task.statusCurrent=false;live=false;task.canPromptWhileActive=false;
   },
   observation:()=>second?{task,items:[...history,row,...(live?[tool]:[])],revision:task.status,activeTurnKey:live?'next':undefined,
    steerToken:live?'next-steer':undefined,stopToken:live?'next-stop':undefined,canContinue:live,
    pendingFollowup:pending?request:undefined,followupReceipt:proof}:{task,items:marker?[marker]:row?[row]:[],revision:marker?.id??'fixed-native-revision',canContinue:mode?mode==='steer'&&!pending:live||!pending,
    steerToken:mode==='steer'&&!pending?owner:undefined,
    stopToken:pending||live||mode?'active-turn':undefined,pendingFollowup:pending?request:undefined,followupReceipt:proof},
   running:value=>{mode=value;live=false;task.canPromptWhileActive=false;task.status='working';},
   steer:async(target,id,text,token)=>{
    request=id;steers.push({target,id,text,token});
    if(hold){await hold.promise;return {id,outcome:'accepted'};}
    if(steers.length===1)return {id,outcome:'rejected',rejection:'worker_turn_changed'};
    pending=true;proof={id,outcome:'unknown'};return proof;
   },
   stop:(target,token)=>{stops.push({target,token});return 'accepted';},
   actions:()=>({steers,stops,submissions}),
   send:(id,text)=>{
    request=id;pending=true;proof=live?{id,outcome:'unknown',pending:true}:undefined;
    if(live)row={id,historyId:id,requestId:id,kind:'user',text,status:'pending',turnKey:'waiting-input'};
    submissions.push(id);
    return proof??{id,outcome:'unknown'};
   },
   receipt:id=>{
    checks.push(id);
    if(failCheck)throw Error('fixture receipt unavailable');
    return proof?.id===id?proof:{id,outcome:'unknown'};
   },
   failCheck:()=>{failCheck=true;},
   checks:()=>checks,
   accept:()=>{pending=false;proof={id:request,outcome:'accepted'};if(row)row={...row,status:'completed',turnKey:'active-turn'};},
   refuse:()=>{pending=false;proof={id:request,outcome:'rejected',rejection:'worker_auth_required'};if(row)row={...row,status:'rejected'};},
   activate:()=>{live=true;task.canPromptWhileActive=true;task.status='awaiting_approval';},
   submissions:()=>submissions,
  };
 },task);
 const routesForSurface=async()=>{
  await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:runtime}));
  await page.route('**/api/v1/**',async route=>{
   const path=new URL(route.request().url()).pathname;
   if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-worker-followup',capabilities:{web:true},fixture:true}});
   if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
   if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
   const method=names[path]==='WorkerTaskHistory'?'WorkerTaskConversation':names[path],args=route.request().postDataJSON()?.args??[];
   if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
   try{
    const value=await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
    return route.fulfill({json:{value}});
   }catch(error){
    if(method!=='WorkerTaskReceipt')throw error;
    return route.fulfill({status:503,json:{error:'fixture_receipt_unavailable'}});
   }
  });
 };
 const editor=page.locator('.worker-compose textarea');
 const send=page.locator('.worker-compose button').last();
 const status=page.locator('.worker-action-feedback');
 const check=status.locator('.worker-receipt-check');
 // Drive the actual button across committed observations and a delayed receipt.
 // locator.click() would wait for the disabled button to become enabled.
 const heldPresses=async surface=>{
  const text='Keep this edit';
  const target=async(label,token)=>{
   await page.evaluate(([label,token])=>window.followupFixture.markTarget(label,token),[label,token]);
   await page.getByText(label,{exact:true}).waitFor();
  };
  const down=async(disabled=false)=>{
   if(await send.isDisabled()!==disabled)throw Error(surface+' wrong action availability at press');
   const rect=await send.boundingBox();
   await page.mouse.move(rect.x+rect.width/2,rect.y+rect.height/2);
   await page.mouse.down();
  };
  const up=async()=>{
   await send.evaluate(button=>{
    window.releasedOnButton=false;
    button.addEventListener('pointerup',()=>{window.releasedOnButton=true;},{once:true});
   });
   await page.mouse.up();
   if(!await page.evaluate(()=>window.releasedOnButton))throw Error(surface+' missed the button on release');
  };
  const unchanged=async label=>{
   const {steers,stops,submissions}=await page.evaluate(()=>window.followupFixture.actions());
   if(await send.isDisabled()||await editor.inputValue()!==text||steers.length||stops.length||submissions.length)
    throw Error(surface+' fired a stale press after '+label);
  };
  await target('Running original','original');
  await editor.fill(text);
  await down();
  await target('Finished original',null);
  await up();
  await unchanged('completion');
  await target('Running next','next');
  await down();
  await target('Replaced target','replacement');
  await up();
  await unchanged('target replacement');
  await down();
  await editor.fill('Different nonempty edit');
  await editor.fill(text);
  await up();
  await unchanged('same-text edit');
  await send.focus();
  await page.keyboard.down('Space');
  await target('Running last','last');
  await page.keyboard.up('Space');
  await unchanged('keyboard target replacement');
  await page.evaluate(()=>window.followupFixture.holdReceipt());
  await editor.press('Enter');
  await page.waitForFunction(()=>window.followupFixture.actions().steers.length===1);
  if(await editor.inputValue()!==text||await send.locator('.composer-stop').count())throw Error(surface+' expected pending submission');
  await down(true);
  await page.evaluate(()=>window.followupFixture.releaseReceipt());
  await send.locator('.composer-stop').waitFor();
  await up();
  const {steers,stops,submissions}=await page.evaluate(()=>window.followupFixture.actions());
  if(await send.isDisabled()||await editor.inputValue()||steers.length!==1||steers[0].token!=='last'||steers[0].text!==text||stops.length||submissions.length)
   throw Error(surface+' converted the original receipt into another action');
 };
 const run=async surface=>{
  const original='Same text after editing';
  await editor.fill(original);
  await send.click();
  await check.waitFor();
  await page.evaluate(()=>window.followupFixture.failCheck());
  await check.click();
  await page.waitForFunction(()=>window.followupFixture.checks().length>0);
  await status.getByText(/正在核对|Checking delivery/).waitFor();
  await status.getByText(/核对失败|check failed/).waitFor();
  await check.waitFor();
  const attempted=await page.evaluate(()=>({checks:window.followupFixture.checks(),sent:window.followupFixture.submissions()}));
  if(attempted.checks.length!==1||attempted.checks[0]!==attempted.sent[0])throw Error(surface+' repeated or changed a failed receipt check');
  await page.evaluate(()=>window.dispatchEvent(new Event('online')));
  await editor.fill('');
  await editor.fill(original);
  await page.evaluate(()=>window.followupFixture.accept());
  await check.waitFor({state:'hidden'});
  await status.waitFor({state:'hidden'});
  if(await editor.inputValue()!==original)throw Error(surface+' cleared a new draft with the same text');
  await send.press('Space');
  await check.waitFor();
  await page.evaluate(()=>window.followupFixture.accept());
  await check.waitFor({state:'hidden'});
  await status.waitFor({state:'hidden'});
  if(await editor.inputValue()!=='')throw Error(surface+' retained the exact submitted edit');
  const ids=await page.evaluate(()=>window.followupFixture.submissions());
  if(ids.length!==2||ids[0]===ids[1])throw Error(surface+' replayed or lost a submission');
  await page.evaluate(()=>window.followupFixture.running('busy'));
  await send.locator('.composer-stop').waitFor();
  await editor.fill('Blocked while busy');
  await status.getByText(/Continue when this run finishes|本轮结束后可继续/).waitFor();
  await editor.press('Enter');
  await send.evaluate(button=>button.click());
  if(!await send.isDisabled()||await send.locator('.composer-stop').count()||await editor.inputValue()!=='Blocked while busy')throw Error(surface+' unsafe busy action');
  await editor.fill(' ');
  if(!await send.isDisabled()||await send.locator('.composer-stop').count())throw Error(surface+' whitespace exposed Stop');
  await editor.fill('Stay on this Turn');
  await page.evaluate(()=>window.followupFixture.running('steer'));
  await status.waitFor({state:'hidden'});
  await editor.press('Enter');
  await status.getByText(/original run is no longer available|原来的执行已结束/).waitFor();
  if(await editor.inputValue()!=='Stay on this Turn')throw Error(surface+' lost stale Turn draft');
  await send.click();
  await check.waitFor();
  await editor.press('Enter');
  if(await editor.inputValue()!=='Stay on this Turn'||!await send.isDisabled()||await send.locator('.composer-stop').count())throw Error(surface+' exposed stop while checking a steer');
  const {steers,stops,submissions}=await page.evaluate(()=>window.followupFixture.actions());
  if(steers.length!==2||steers[0].id===steers[1].id||steers.some(call=>call.target!==task.id||call.token!=='current-owner'||call.text!=='Stay on this Turn')||stops.length||submissions.length!==2)throw Error(surface+' changed steer target or replayed a write');
  await page.evaluate(()=>window.followupFixture.accept());
  await send.locator('.composer-stop').waitFor();
  if(await editor.inputValue()!=='')throw Error(surface+' retained accepted steer');
  // Deliver the second click only after the response has changed the action.
  await send.dispatchEvent('click',{detail:2});
  if(await send.getAttribute('aria-busy')==='true'||await status.isVisible())throw Error(surface+' double-click stopped the running Worker');
  // Wait for a rendered capability change on both surfaces. The same button
  // stays mounted across successive observations.
  await page.evaluate(()=>window.followupFixture.running('busy'));
  await editor.fill('An instruction while waiting');
  await status.getByText(/Continue when this run finishes|本轮结束后可继续/).waitFor();
  await page.evaluate(()=>{window.followupFixture.running('');window.followupFixture.activate();});
  await status.waitFor({state:'hidden'});
  if(surface==='desktop renderer')await page.locator('.worker-chat-status').getByText(/approval|审批/i).waitFor();
  await send.click();
  const quiet=async text=>{
   await page.locator('.worker-user-text').filter({hasText:text}).waitFor();
   await send.locator('.composer-stop').waitFor();
   if(await editor.inputValue()||await send.isDisabled()||await page.locator('.worker-input-status,.worker-action-feedback').count())
    throw Error(surface+' normal delivery added feedback or blocked Stop');
  };
  await quiet('An instruction while waiting');
  await editor.fill('Preserve this draft after refusal');
  if(await send.isDisabled())throw Error(surface+' held v2 prompt blocked a new instruction');
  await page.evaluate(()=>window.followupFixture.accept());
  const after=await page.evaluate(()=>window.followupFixture.submissions());
  if(after.length!==3||new Set(after).size!==3)throw Error(surface+' held prompt was replayed');
  await send.click();
  await quiet('Preserve this draft after refusal');
  await page.evaluate(()=>window.followupFixture.refuse());
  await page.locator('.worker-input-status').getByText(/Sign in to the Worker|请先在原执行环境登录/).waitFor();
  if(await status.count()||await editor.inputValue()!=='Preserve this draft after refusal')throw Error(surface+' duplicated guidance or lost the refused input');
  await editor.fill('');
  await send.locator('.composer-stop').waitFor();
  await send.click();
  await page.waitForFunction(()=>window.followupFixture.actions().stops.length>0);
  const stopped=await page.evaluate(()=>window.followupFixture.actions().stops);
  if(stopped.length!==1||stopped[0].target!==task.id||stopped[0].token!=='active-turn')throw Error(surface+' changed explicit Stop');
 };
 const secondRound=async surface=>{
  await editor.waitFor();
  await page.evaluate(()=>window.followupFixture.secondRound());
  await page.locator('.worker-user-text').filter({hasText:'Review the changes'}).waitFor();
  await page.locator('[data-worker-message="read"]').first().waitFor();
  await send.locator('.composer-stop').waitFor();
  if(await send.isDisabled()||await page.locator('.worker-input-status,.worker-action-feedback').count()||/Sending|正在发送/.test(await page.locator('.worker-chat').innerText()))
   throw Error(surface+' live second turn produced a delivery line or disabled stop');
  await editor.fill('New instruction');
  if(await send.isDisabled())throw Error(surface+' live receipt blocked an independent steer');
  await page.evaluate(()=>window.followupFixture.disconnect());
  await check.waitFor();
  if(await page.locator('.worker-receipt-check').count()!==1||await editor.inputValue()!=='New instruction')
   throw Error(surface+' lost draft or duplicated uncertainty after disconnect');
  await check.click();
  await status.getByText(/仍无法确认|still unconfirmed/).waitFor();
  const result=await page.evaluate(()=>({checks:window.followupFixture.checks(),...window.followupFixture.actions()}));
  if(result.checks.join()!=='second-send'||result.steers.length||result.stops.length||result.submissions.length)
   throw Error(surface+' changed the original receipt or attempted a write');
 };
 for(const verify of [heldPresses,run,secondRound]){
  await routesForSurface();
  await page.goto(origin+'/?surface=worker-task&task='+task.id);
  await verify('desktop renderer');
  await page.goto(origin+'/web.html#/chat');
  await page.locator('.desktop-split-toggle').click();
  await page.locator('.desktop-worker-row').filter({hasText:task.title}).click();
  await verify('Web Workbench');
  // Let fixture reads finish in their own document before navigating away.
  await page.unrouteAll({behavior:'wait'});
 }
 return {desktop:'passed',web:'passed',secondRound:true,heldPresses:true,sameTextEditPreserved:true,submittedEditCleared:true,silentHeldV2:true,authenticationRefusal:true,blockedDraft:true,originalSteer:true,explicitStop:true};
}
