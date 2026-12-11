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
  case 'ContinueWorkerTask':return window.followupFixture.send(args[1]);
  case 'WorkerTaskReceipt':return window.followupFixture.receipt(args[1]);
  case 'UpdateWorkerTaskWindowTitle':return;`;
 const runtime=source.replace('switch(method){',workerMethods);
 await page.addInitScript({content:runtime.replace('export const Call=','window.fixtureCall=')});
 await page.addInitScript(task=>{
  let request='',pending=false,live=false,proof,submissions=[],checks=[],failCheck=false,row;
  window.followupFixture={
   observation:()=>({task,items:row?[row]:[],revision:'fixed-native-revision',canContinue:live||!pending,
    stopToken:pending||live?'active-turn':undefined,pendingFollowup:pending?request:undefined,followupReceipt:proof}),
   send:id=>{
    request=id;pending=true;proof=live?{id,outcome:'unknown',pending:true}:undefined;
    if(live)row={id,historyId:id,requestId:id,kind:'user',text:'An instruction while waiting',status:'pending',turnKey:'waiting-input'};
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
 const editor=page.locator('.worker-compose textarea');
 const send=page.locator('.worker-compose button').last();
 const status=page.locator('.worker-action-feedback');
 const check=status.locator('.worker-receipt-check');
 const run=async surface=>{
  const original='Same text after editing';
  await editor.fill(original);
  await send.click();
  await check.waitFor();
  await page.evaluate(()=>window.followupFixture.failCheck());
  await check.click();
  await page.waitForFunction(()=>window.followupFixture.checks().length>0);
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
  await send.click();
  await check.waitFor();
  await page.evaluate(()=>window.followupFixture.accept());
  await check.waitFor({state:'hidden'});
  await status.waitFor({state:'hidden'});
  if(await editor.inputValue()!=='')throw Error(surface+' retained the exact submitted edit');
  const ids=await page.evaluate(()=>window.followupFixture.submissions());
  if(ids.length!==2||ids[0]===ids[1])throw Error(surface+' replayed or lost a submission');
  await page.evaluate(()=>window.followupFixture.activate());
  if(surface==='desktop renderer')await page.locator('.worker-chat-status').getByText(/approval|审批/i).waitFor();
  else await page.locator('.worker-compose button').last().waitFor();
  await editor.fill('An instruction while waiting');
  await send.click();
  const pendingRow=page.locator('.worker-input-status[data-state="pending"]');
  await pendingRow.waitFor();
  if(!/Sending|正在发送/.test(await pendingRow.innerText())||await check.count())throw Error(surface+' exposed uncertainty while sending');
  await page.evaluate(()=>window.followupFixture.accept());
  await pendingRow.waitFor({state:'hidden'});
  const after=await page.evaluate(()=>window.followupFixture.submissions());
  if(after.length!==3||new Set(after).size!==3)throw Error(surface+' held prompt was replayed');
  await editor.fill('Preserve this draft after refusal');
  await send.click();
  await pendingRow.waitFor();
  await page.evaluate(()=>window.followupFixture.refuse());
  await status.getByText(/Sign in to the Worker|请先在原执行环境登录/).waitFor();
  if(await editor.inputValue()!=='Preserve this draft after refusal')throw Error(surface+' lost the refused input');

 };
 await page.goto(origin+'/?surface=worker-task&task='+task.id);
 await run('desktop renderer');
 await page.goto(origin+'/web.html#/chat');
 await page.locator('.desktop-split-toggle').click();
 await page.locator('.desktop-worker-row').filter({hasText:task.title}).click();
 await run('Web Workbench');
 return {desktop:'passed',web:'passed',sameTextEditPreserved:true,submittedEditCleared:true,blockedV2Sending:true,authenticationRefusal:true};
}
