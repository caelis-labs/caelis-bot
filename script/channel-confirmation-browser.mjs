async first=>{
 const context=first.context(), origin=new URL(first.url()).origin;
 await first.goto(origin+'/acceptance');
 const fixture=await(await first.request.get(origin+'/wails/runtime.js')).text();
 const routes=await first.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 let channel, current, oldPage, freezeOld, connected, accepted, calls;
 const stale={confirmationId:'fixture-generation-A',label:'Fixture Alice'};
 const fresh={confirmationId:'fixture-generation-B',label:'Fixture Bob'};
 const recognized=new Set(['TelegramStatus','WeixinStatus','ConfirmTelegram','ConfirmWeixinPairing']);
 const dispatch=(page,method,args)=>{
  if(method.endsWith('Status')){
   const {confirmationId,label}=page===oldPage&&freezeOld?stale:current;
   return {
    enabled:channel==='telegram'||connected, paired:connected, phase:connected?'connected':'confirm',
    owner:channel==='weixin'||connected?label:'', bot:'fixture_bot', issue:'',
    candidate:channel==='telegram'&&!connected?label:'', ...(connected?{}:{confirmationId}),
    pairURL:connected?'':'https://t.me/fixture_bot?start=synthetic', qrImage:'', expiresAt:0
   };
  }
  calls.push(args[0]??null);
  if(args[0]!==current.confirmationId){
   freezeOld=false;
   return null;
  }
  connected=true;
  accepted++;
  return dispatch(page,channel==='weixin'?'WeixinStatus':'TelegramStatus',[]);
 };
 await context.exposeBinding('fixtureChannelCall',({page},method,args)=>dispatch(page,method,args));
 await context.addInitScript({content:'(()=>{'+fixture.replace('export const Call=','window.fixtureCall=')+'})();'});
 await context.route('**/wails/runtime.js',route=>route.fulfill({contentType:'application/javascript',body:
  fixture.replace('export const Call=','const fallback=')+`
  export const Call={...fallback,async ByName(name,...args){
   const method=name.split('.').at(-1);
   if(!${JSON.stringify([...recognized])}.includes(method))return fallback.ByName(name,...args);
   const result=await window.fixtureChannelCall(method,args);
   if(result===null)throw Error('channel_pairing_changed');
   return result;
  }};
  `
 }));
 await context.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE',capabilities:{web:true}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  const method=names[path];
  if(method==='WorkerTasks')return route.fulfill({json:{value:[]}});
  const args=route.request().postDataJSON()?.args??[];
  if(recognized.has(method)){
   const value=dispatch(route.request().frame().page(),method,args);
   if(value===null)return route.fulfill({status:409,json:{error:'operation_rejected',detail:'channel_pairing_changed'}});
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
   current=stale;freezeOld=true;connected=false;accepted=0;calls=[];
   oldPage=await context.newPage();
   const otherPage=await context.newPage();
   const path=surface==='web'?'/web.html#/settings/'+channel:'/acceptance?channel='+channel;
   const pane=page=>page.locator('section[aria-labelledby='+channel+'-title]');
   const confirm=page=>pane(page).locator('.telegram-step button.primary');
   await oldPage.goto(origin+path);
   await pane(oldPage).getByText(/Fixture Alice/).waitFor();
   current=fresh;
   await otherPage.goto(origin+path);
   await pane(otherPage).getByText(/Fixture Bob/).waitFor();
   await confirm(oldPage).click();
   await pane(oldPage).getByText(/Fixture Bob/).waitFor();
   await pane(oldPage).getByRole('alert').getByText(/Pairing changed|配对已更新/).waitFor();
   if(accepted||calls.length!==1||calls[0]!==stale.confirmationId)throw Error('Old click was rebound or replayed');
   await confirm(oldPage).click();
   await pane(oldPage).locator('.telegram-state-connected').waitFor();
   if(accepted!==1||calls.length!==2||calls[1]!==fresh.confirmationId)throw Error('Fresh explicit confirmation did not bind the refreshed pairing');
   results[channel+'-'+surface]={oldRejected:true,freshAccepted:true};
   await oldPage.close();
   await otherPage.close();
  }
 }
 return results;
}
