async page => {
 const assert=(value,message)=>{if(!value)throw Error(message);};
 const base=new URL(page.url()).origin;
 const release=Promise.withResolvers(), stale=Promise.withResolvers();
 const requests=[],cancelled=[],errors=[];
 let gate=true,failCodex=1,leaveCaelis=false,agy='missing';
 page.on('pageerror',error=>errors.push(String(error)));
 page.on('requestfailed',request=>{
  if(request.url().endsWith('/inspect-saved-setup'))cancelled.push(request.postDataJSON().args[0]);
 });
 const value=(route,data)=>route.fulfill({json:{value:data}});
 const selected={model:'saved-profile/model',effort:'medium',serviceTier:''};
 const parameters={...selected,name:'Saved Model',efforts:['medium'],serviceTiers:[],defaultEffort:'medium',imageInput:true};
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  const key=path.split('/').at(-1);
  if(key==='bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-runtime-refresh',capabilities:{}}});
  if(key==='claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(key==='events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(key==='list')return value(route,[]);
  if(key==='setup-overview')return value(route,{onboarding:false,active:'codex',hasRuntimeChoice:true});
  if(key==='bot-initialization')return value(route,{required:false,status:'accepted'});
  if(key==='execution-settings')return value(route,selected);
  if(key==='local-worker-selection')return value(route,{runtime:'codex',work:selected});
  if(key==='language-preferences')return value(route,{preference:'zh-CN',locale:'zh-CN',revision:1});
  if(key==='draft')return value(route,{text:'',referenceIds:[],revision:1});
  if(key==='draft-files')return value(route,[]);
  if(key==='inspect-saved-setup'){
   const [runtime]=route.request().postDataJSON().args;
   requests.push(runtime);
   if(gate&&runtime!=='antigravity')await release.promise;
   if(leaveCaelis&&runtime==='caelis'){
    await stale.promise;
    return route.fulfill({status:503,json:{error:'private-old-read'}}).catch(()=>{});
   }
   if(runtime==='codex'&&failCodex>0){failCodex--;return route.fulfill({status:503,json:{error:'private-failure'}});}
   const state=runtime==='antigravity'?agy:'ready';
   return value(route,{settings:{runtime,cliPath:'',caelisStore:''},state,
    installation:{installed:state!=='missing',version:'fixture',path:''},models:state==='ready'?[{value:parameters.model,parameters}]:[],
    selectedModel:selected.model,loginPending:false,accountType:'chatgpt'}).catch(()=>{});
  }
  return value(route,{});
 });
 await page.setViewportSize({width:1440,height:960});
 await page.goto(base+'/web.html#/settings/connections');
 const runtime=name=>page.locator('.connection-navigation-row').filter({hasText:name});
 const pill=name=>runtime(name).locator('.connection-status-pill');
 await pill('Antigravity').getByText('未安装').waitFor();
 assert(await pill('Antigravity').getAttribute('data-status')==='pending','missing agy must be neutral');
 await page.getByText(selected.model,{exact:true}).first().waitFor();
 // Exercise the real Web timer beyond the old 8-second deadline while
 // both installed providers are still pending and agy has already settled.
 await page.waitForTimeout(8250);
 assert(await pill('默认').getAttribute('data-status')==='pending','slow Caelis painted a failure');
 assert(await pill('Codex').getAttribute('data-status')==='pending','slow Codex painted a failure');
 gate=false;release.resolve();
 await pill('默认').getByText('配置就绪').waitFor();
 await pill('Codex').getByText('配置就绪').waitFor();
 assert(requests.filter(id=>id==='codex').length===2,'transient Codex read should recover once');
 await page.screenshot({path:'.cache/evidence/web-settings-ready.png'});

 await runtime('Antigravity').click();
 await page.getByText('未安装',{exact:true}).waitFor();
 await page.getByRole('button',{name:/安装指南/}).waitFor();
 agy='unavailable';
 await page.getByRole('button',{name:'重新检测',exact:true}).click();
 await page.getByText('连接检测失败',{exact:true}).waitFor();
 agy='login';
 await page.getByRole('button',{name:'重新检测',exact:true}).click();
 await page.getByRole('button',{name:/登录指南/}).waitFor();
 await page.getByRole('button',{name:'连接与模型',exact:true}).last().click();

 // Leave Settings while a current read is held, then return to a distinct
 // request. The stale response must not replace the confirmed configuration.
 await page.clock.install();
 await page.clock.fastForward(31000);
 leaveCaelis=true;
 await page.getByRole('button',{name:'关闭设置',exact:true}).click();
 await page.waitForURL(/#\/chat$/);
 await page.evaluate(()=>{location.hash='#/settings/connections'});
 await page.waitForURL(/settings\/connections/);
 await page.waitForFunction(()=>document.querySelector('.connections-page')?.getClientRects().length);
 for(let i=0;!requests.slice(4).includes('caelis')&&i<40;i++)await page.waitForTimeout(50);
 assert(requests.slice(4).includes('caelis'),'targeted refresh did not start');
 await page.getByRole('button',{name:'关闭设置',exact:true}).click();
 await page.waitForURL(/#\/chat$/);
 leaveCaelis=false;stale.resolve();
 await page.evaluate(()=>{location.hash='#/settings/connections'});
 await pill('默认').getByText('配置就绪').waitFor();
 assert(!await page.getByText(/signal is aborted|private-old-read|private-failure/).count(),'raw failure reached settings');
 assert(await pill('Codex').getAttribute('data-status')==='ready','unrelated Codex status changed');
 assert(cancelled.includes('caelis'),'leaving did not cancel the obsolete HTTP read');

 // Exhaust the read recovery budget while a confirmed model is displayed.
 // A genuine failure remains retryable and keeps the two saved choices.
 await page.waitForFunction(()=>document.querySelectorAll('.runtime-model-summary').length===2);
 failCodex=2;
 await page.clock.fastForward(31000);
 await page.getByRole('button',{name:'关闭设置',exact:true}).click();
 await page.waitForURL(/#\/chat$/);
 await page.evaluate(()=>{location.hash='#/settings/connections'});
 const failure=page.locator('.connections-page [role="status"]').filter({hasText:'状态刷新失败，已保留保存的配置。'});
 await failure.waitFor();
 assert(await pill('Codex').getAttribute('data-status')==='ready','transport failure erased the last confirmed status');
 assert(await page.getByText('Saved Model',{exact:true}).count()===2,'saved choices changed after a probe failed');
 const beforeRetry=requests.length;
 await failure.getByRole('button',{name:'重试'}).click();
 await failure.waitFor({state:'detached'});
 assert(JSON.stringify(requests.slice(beforeRetry))===JSON.stringify(['codex']),'manual retry touched an unrelated Runtime');
 assert(!errors.length,errors.join(', '));
 return {requests,cancelled,errors};
}
