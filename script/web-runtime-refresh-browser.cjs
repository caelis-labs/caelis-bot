async page => {
 const assert=(ok,message)=>{if(!ok)throw Error(message)};
 const base=new URL(page.url()).origin;
 const requests=[],errors=[];
 let failCodex=false;
 page.on('pageerror',error=>errors.push(error.message));
 const value=(route,data)=>route.fulfill({json:{value:data}});
 const choice={model:'saved-profile/model',effort:'medium',serviceTier:''};
 const parameter={...choice,name:'Saved Model',efforts:['medium','high'],serviceTiers:[],defaultEffort:'medium',imageInput:true};
 await page.route('**/api/v1/**',async route=>{
  const key=new URL(route.request().url()).pathname.split('/').at(-1);
  if(key==='bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-runtime-refresh',capabilities:{}}});
  if(key==='claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(key==='events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(key==='list')return value(route,[]);
  if(key==='setup-overview')return value(route,{onboarding:false,active:'codex',hasRuntimeChoice:true});
  if(key==='saved-execution-settings')return value(route,choice);
  if(key==='local-worker-selection')return value(route,{runtime:'codex',work:choice});
  if(key==='language-preferences')return value(route,{preference:'zh-CN',locale:'zh-CN',revision:1});
  if(key==='draft')return value(route,{text:'',referenceIds:[],revision:1});
  if(key==='draft-files')return value(route,[]);
  if(key==='inspect-saved-setup'||key==='refresh-saved-setup'){
   const [runtime]=route.request().postDataJSON().args;
   requests.push([key,runtime]);
   if(runtime==='codex'&&failCodex)return route.fulfill({status:503,json:{error:'fixture-private-failure'}});
   const state=runtime==='antigravity'?'missing':'ready';
   return value(route,{settings:{runtime,cliPath:'',caelisStore:''},state,
    installation:{installed:state==='ready',version:'fixture',path:''},models:state==='ready'?[{value:parameter.model,parameters:parameter}]:[],
    selectedModel:choice.model,loginPending:false,accountType:'chatgpt'});
  }
  return value(route,{});
 });
 await page.setViewportSize({width:322,height:640});
 await page.goto(base+'/web.html#/settings/connections');
 const summaries=page.locator('.runtime-model-summary');
 const picker=page.locator('.runtime-model-picker');
 await summaries.first().getByText(choice.model).waitFor();
 assert(requests.length===0,'loading saved selections probed one or more sources');
 await summaries.first().click();
 await picker.getByRole('button',{name:'Saved Model'}).waitFor();
 assert(JSON.stringify(requests)===JSON.stringify([['inspect-saved-setup','codex']]),'cold picker read several sources');
 await picker.getByRole('tab',{name:'Antigravity'}).click();
 await picker.getByText('没有找到可用模型').waitFor();
 await picker.locator('.model-picker-empty button').waitFor();
 failCodex=true;
 await picker.getByRole('tab',{name:'Codex'}).click();
 await picker.getByRole('button',{name:'Saved Model'}).waitFor();
 assert(requests.every(([method])=>method==='inspect-saved-setup'),'tab browsing scheduled refresh');

 const retry=picker.locator('.model-picker-recovery button');
 await retry.click();
 await retry.waitFor();
 assert(!await page.getByText(/fixture-private-failure/).count(),'raw transport error reached Settings');
 assert(await picker.getByRole('button',{name:'Saved Model'}).getAttribute('aria-pressed')==='true','web refresh erased the chosen model');
 assert(requests.filter(([method])=>method==='refresh-saved-setup').length===1&&requests.filter(([method])=>method==='refresh-saved-setup')[0][1]==='codex','web refresh escaped the visible source or retried');
 failCodex=false;
 parameter.name='Recovered Model';
 await retry.click();
 const recovered=picker.getByRole('button',{name:parameter.name});
 await recovered.waitFor();
 assert(await recovered.getAttribute('aria-pressed')==='true'&&!await retry.count(),'successful retry did not restore a healthy selection');
 assert(!errors.length,errors.join(', '));
 await page.screenshot({path:'.cache/evidence/web-model-picker-'+page.context().browser().browserType().name()+'.png'});
 return {requests,viewport:322,errors};
}
