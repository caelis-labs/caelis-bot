async first=>{
 const context=first.context(), origin=new URL(first.url()).origin;
 await first.goto(origin+'/acceptance');
 const fixture=await(await first.request.get(origin+'/wails/runtime.js')).text();
 const routes=await first.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 let channel, oldPage, freezeOld, current, calls, cleanupCalls, pending, configured;
 const refusals=new Set();
 const recognized=new Set(['TelegramStatus','WeixinStatus','ForgetTelegram','ForgetWeixin','FinishTelegramRemoval','FinishWeixinRemoval']);
 const cleanupID='fixture-removal-receipt';
 const dispatch=(page,method,args)=>{
  if(method.endsWith('Status')){
   const target=page===oldPage&&freezeOld?'generation-A':current;
   return {
    enabled:configured, paired:configured, phase:configured?'connected':'unconfigured',
    owner:configured?'Same Fixture Owner':'', bot:configured?'fixture_bot':'', issue:'',
    candidate:'', pairURL:'', qrImage:'', expiresAt:0,
    ...(configured?{removalTarget:target}:pending?{removalId:cleanupID}:{})
   };
  }
  if(method.startsWith('Forget')){
   calls.push(args);
   if(args.length!==1||args[0]!==current){
    freezeOld=false;
    return null;
   }
   pending=true;
   configured=false;
  }else{
   cleanupCalls.push(args);
   if(args.length!==1||args[0]!==cleanupID)throw Error('Cleanup did not use its original removal ID');
   pending=false;
  }
  return dispatch(page,channel==='weixin'?'WeixinStatus':'TelegramStatus',[]);
 };
 await context.exposeBinding('fixtureChannelCall',({page},method,args)=>dispatch(page,method,args));
 await context.addInitScript({content:'(()=>{'+fixture.replace('export const Call=','window.fixtureCall=')+'})();'});
 await context.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE',capabilities:{web:true}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(path.startsWith('/api/v1/operations/')&&refusals.has(path.split('/').at(-1))){
   return route.fulfill({json:{state:'complete',error:'operation_rejected',detail:'channel_removal_changed'}});
  }
  const method=names[path];
  if(path==='/api/v1/channels/start-weixin-pairing')throw Error('Unexpected automatic pairing');
  if(method==='WorkerTasks')return route.fulfill({json:{value:[]}});
  const request=route.request().postDataJSON();
  const args=request?.args??[];
  if(recognized.has(method)){
   const value=dispatch(route.request().frame().page(),method,args);
   if(value===null){
    refusals.add(request.id);
    return route.fulfill({status:409,json:{error:'operation_rejected',detail:'channel_removal_changed'}});
   }
   return route.fulfill({json:{value}});
  }
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await route.request().frame().page().evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 const results={};
 for(const selected of ['telegram','weixin']){
  channel=selected;
  for(const surface of ['native-renderer','web']){
   current='generation-A';freezeOld=true;configured=true;pending=false;calls=[];cleanupCalls=[];
   oldPage=await context.newPage();
   const otherPage=await context.newPage();
   const url=origin+(surface==='web'?'/web.html#/settings/'+channel:'/acceptance?channel='+channel);
   const pane=page=>page.locator('section[aria-labelledby='+channel+'-title]');
   const open=page=>pane(page).getByRole('button',{name:/^Remove connection$|^移除连接$/});
   const confirmation=pane(oldPage).locator('.telegram-forget button').first();
   await oldPage.goto(url);
   await pane(oldPage).getByText(/Same Fixture Owner/).waitFor();
   await open(oldPage).click();

   // The first page still shows A when the other entry sees B.
   current='generation-B';
   await otherPage.goto(url);
   await pane(otherPage).getByText(/Same Fixture Owner/).waitFor();
   await otherPage.close();
   await confirmation.click();
   await pane(oldPage).getByRole('alert').getByText(/The connection changed|连接已变更/).waitFor();
   await confirmation.waitFor({state:'hidden'});
   if(!configured||calls.length!==1||JSON.stringify(calls[0])!==JSON.stringify(['generation-A'])){
    throw Error('Before refresh, the stale click did not keep A as its only target');
   }

   // The names stay identical. Polling a different generation alone must fold
   // the B confirmation with zero additional calls until the user opens it again.
   await open(oldPage).click();
   await confirmation.waitFor();
   current='generation-C';
   await confirmation.waitFor({state:'hidden'});
   if(calls.length!==1)throw Error('Refreshing the status dispatched removal');
   await open(oldPage).click();
   await confirmation.click();
   const retry=pane(oldPage).getByRole('button',{name:/Finish removing connection|完成连接移除/});
   await retry.waitFor();
   if(await open(oldPage).count()||await pane(oldPage).getByRole('button',{name:/Get pairing code|获取配对码/}).count()){
    throw Error('Pending cleanup exposed another pairing action');
   }
   if(calls.length!==2||JSON.stringify(calls[1])!==JSON.stringify(['generation-C'])){
    throw Error('Explicit confirmation did not target the refreshed C connection');
   }
   await retry.click();
   await retry.waitFor({state:'hidden'});
   if(pending||cleanupCalls.length!==1)throw Error('Retry did not finish its pending cleanup');
   results[channel+'-'+surface]={staleRejected:true,refreshedConfirmationClosed:true,explicitRemoval:true,pendingCleanupRetried:true};
   await oldPage.close();
  }
 }
 return results;
}
