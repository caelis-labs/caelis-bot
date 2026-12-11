async page=>{
 const origin=new URL(page.url()).origin;
 await page.goto(origin+'/acceptance');
 const source=await(await page.request.get(origin+'/wails/runtime.js')).text();
 await page.addInitScript({content:'(()=>{'+source.replace('export const Call=','window.fixtureCall=')+'})();'});
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const methods=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const connected={phase:'connected',enabled:true,paired:true,owner:'fixt…chat',bot:'fixt…bot',issue:'',qrImage:'',expiresAt:0};
 let readCount=0, failStatus=false, pauseCount=0, pauseID='';
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE',capabilities:{web:true}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(pauseID&&path==='/api/v1/operations/'+pauseID){
   return route.fulfill({json:{state:'complete',error:'operation_rejected'}});
  }
  const method=methods[path];
  if(method==='WorkerTasks')return route.fulfill({json:{value:[]}});
  if(method==='WeixinStatus'){
   readCount++;
   if(failStatus){failStatus=false;return route.fulfill({status:503,json:{error:'fixture_unavailable'}});}
   return route.fulfill({json:{value:connected}});
  }
  if(method==='PauseWeixin'){
   pauseCount++;
   pauseID=route.request().postDataJSON().id;
   return route.fulfill({status:409,json:{error:'operation_rejected'}});
  }
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const args=route.request().postDataJSON()?.args??[];
  const value=await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 await page.goto(origin+'/web.html#/settings/weixin');
 const pane=page.locator('section[aria-labelledby=weixin-title]');
 const connectedState=pane.locator('.telegram-state-connected'), warning=pane.locator('.telegram-notice');
 await connectedState.waitFor();
 const readResponse=()=>page.waitForResponse(res=>new URL(res.url()).pathname===routes['desktop.WeixinStatus'].path);
 failStatus=true;
 const failed=await readResponse();
 if(failed.status()!==503)throw Error('Did not observe injected read failure');
 await failed.finished();
 const warningAfterFailure=await warning.count();
 await readResponse();
 await readResponse();
 const afterRecovery={connected:await connectedState.count(),warning:await warning.count(),warningAfterFailure};
 await pane.getByRole('button',{name:/^Pause$|^暂停$/}).click();
 await readResponse();
 await readResponse();
 const operationFeedback={pauseCount,connected:await connectedState.count(),warning:await warning.count(),text:await warning.count()?await warning.innerText():''};
 const observed={readCount,afterRecovery,operationFeedback};
 console.log(JSON.stringify(observed));
 if(afterRecovery.connected!==1||afterRecovery.warning!==0||afterRecovery.warningAfterFailure!==0||operationFeedback.pauseCount!==1||operationFeedback.connected!==1||operationFeedback.warning!==1||!/暂停|pause/i.test(operationFeedback.text))throw Error(JSON.stringify(observed));
 return observed;
}
