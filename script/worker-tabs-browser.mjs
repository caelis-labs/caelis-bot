// Playwright run-code against script/input-menu-preview.mjs.
// Add ?attachments&renderer=desktop or ?attachments&renderer=web for paste and receipt coverage.
// The real desktop and Web renderers use disposable task data and controlled receipts.
async page=>{
 const base=new URL(page.url()).origin;
 const web=new URL(page.url()).searchParams.get('renderer')!=='desktop';
 const attachments=new URL(page.url()).searchParams.has('attachments');
 const stagedFiles=[{id:'screen',name:'screen.png',image:true,type:'image/png'},{id:'notes',name:'notes.txt',image:false,type:'text/plain'}];
 const zh=web||new URL(page.url()).searchParams.get('locale')==='zh-CN';
 const locale=zh?'zh-CN':'en';
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const routeNames=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 const names=zh?['核对跨时区报告与 UTC 格式','整理发布说明与变更记录','检查测试输出并核对跨时区场景的完整回归记录、原始验收结果和历史兼容性','归档验收记录','比对公开资料','汇总回归结果']:
  ['Verify timestamps across time zones','Review release notes and changes','Compare test output with the original regression and acceptance evidence','Archive acceptance records','Compare public references','Summarize regression results'];
 const tasks=names.map((title,i)=>({id:'sample-'+i,title,status:i===1?'running':'completed',workspace:'',
  createdAt:new Date().toISOString(),statusCurrent:true,runtime:'codex',
  modelName:i===2?undefined:i===1?'gpt-fixture-b':'gpt-fixture-a',modelProvider:i===1?'fixture-provider-b':undefined}));
 const [a,b,c,d]=tasks;
 Object.assign(a,{modelProvider:'openai',modelName:'codex/gpt-6.3-astra',execution:{model:'codex/gpt-6.3-astra',effort:'xhigh',profile:'private-profile'},machine:'peer-id',machineName:'Studio'});
 Object.assign(c,{modelSelector:'acp:private:abcd',execution:{model:'provider@secret/model',profile:'private-profile'}});
 Object.assign(tasks.at(-1),{createdAt:undefined,status:'working'});
 const approval={id:'original-approval-b',turnKey:'run-b',owner:b.id,taskTitle:b.title,title:zh?'确认 B 的原始请求':'Confirm the original request for B',
  status:'pending',sections:[],questions:[],choices:[{id:'allow',label:zh?'本次允许':'Allow once'}]};
 const history=id=>({status:'completed',messages:Array.from({length:36},(_,i)=>({id:id+'-message-'+i,role:i%2?'assistant':'user',
  text:id+' · '+(i+1)+'\n\n'+(zh?'保留原来的阅读位置，并核对任务切换后的独立草稿。':'Keep the original reading position while switching between task drafts.')}))});
 const calls=[],errors=[];
 let heldRead,heldSend,readDelivered=false,readAborted=false;
 let decide=false,stop=false,receipt,continuation;
 const deliveryChecks=[];
 const previous={id:'reply',historyId:'reply',turnKey:'first',kind:'assistant',text:'First result',status:'completed'};
 const transcript=()=>({items:[previous,continuation],paged:true,
  turnStatuses:{first:'completed',...(d.status==='interrupted'?{second:'interrupted'}:{})}});
 let holdRead,holdCloseGuard,releaseCloseGuard;
 const handle=async(method,args)=>{
  const [id,token]=args,task=tasks.find(task=>task.id===id);
  calls.push({method,args});
  if(continuation&&id===d.id){
   if(method==='WorkerTaskReceipt')return deliveryChecks.shift();
   if(method==='WorkerTaskHistory')return {status:c.status,messages:[],history:transcript()};
   if(method==='WorkerTaskUpdates'){
    const {items}=transcript(),revision=continuation.status;
    return {observation:{task,items,revision},rows:items.map(({id})=>({id,revision}))};
   }
  }
  switch(method){
   case 'DraftImage':return 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=';
   case 'PasteWorkerAttachments':return {handled:true,files:[stagedFiles.shift()]};
   case 'RemoveWorkerFiles':return null;
   case 'SendWorkerAttachments':return methodCalls(method).length===1?
    {id:token,outcome:'rejected',rejection:'worker_attachments_unavailable'}:{id:token,outcome:'unknown'};
   case 'OpenWorkerTask':return; // Wails presentation is delivered in the renderer below.
   case 'WorkerTasks':return tasks;
   case 'WorkerTaskUpdates':{
    const observation={task,items:[],revision:'fixture',canContinue:true,
     stopToken:attachments&&id===a.id?'active-a':id===b.id&&!stop?'original-stop-b':undefined,steerToken:attachments&&id===a.id?'turn-a':undefined,followupReceipt:id===a.id?receipt:undefined,
     approvals:id===b.id&&!decide?[approval]:[]};
    if(id===a.id&&holdRead){
     const held=holdRead;
     holdRead=undefined;
     await new Promise(resolve=>{heldRead=resolve;});
     if(held==='retired'){
      readDelivered=true;
      observation.items=[{id:'late-a',kind:'assistant',text:'Late response from task A',status:'completed',turnKey:'a'}];
     }
    }
    return {observation,rows:observation.items.map(item=>({id:item.id,revision:'late'}))};
   }
   case 'WorkerTaskHistory':return history(id);
   case 'ContinueWorkerTask':{
    await new Promise(resolve=>{heldSend=resolve;});
    receipt={id:token,outcome:'accepted'};
    return receipt;
   }
   case 'WorkerTaskReceipt':return attachments?{id:token,outcome:'accepted'}:receipt??{id:token,outcome:'unknown'};
   case 'StopWorkerTask':stop=true;return 'accepted';
   case 'Decide':decide=true;return null;
  }
  throw Error('Unexpected Worker operation '+method);
 };
 const check=(value,error)=>{if(!value)throw Error(error);};
 const until=async(assertion,error)=>{
  const deadline=Date.now()+5000;
  while(!await assertion()&&Date.now()<deadline)await new Promise(resolve=>setTimeout(resolve,25));
  check(await assertion(),error);
 };
 const workerMethods=['DraftImage','PasteWorkerAttachments','RemoveWorkerFiles','SendWorkerAttachments','WorkerTasks','WorkerTaskUpdates','WorkerTaskHistory','ContinueWorkerTask','WorkerTaskReceipt','StopWorkerTask','Decide'];
 const runtime=source.replace('switch(method){',[
  'switch(method){',
  ...workerMethods.map(method=>'case '+JSON.stringify(method)+':return window.workerTabsCall(method,args);'),
  "case 'OpenWorkerTask':await window.workerTabsCall(method,args);window.dispatchEvent(new CustomEvent('history-open',{detail:{section:'worker:'+args[0]}}));return;",
  "case 'LanguagePreferences':return "+JSON.stringify({preference:locale,locale,revision:1})+';',
 ].join('\n'))+'\nwindow.fixtureTaskData('+JSON.stringify(tasks)+');\n'+
 'window.fixtureApprovals=values=>{snapshot.approvals=values;snapshot.revision++;};\n'+
 'window.fixtureWorkerStatuses=statuses=>{snapshot.workerStatuses=statuses;snapshot.revision++;};\n'+
 'window.fixtureWorkerStatuses('+JSON.stringify({[a.id]:'running',[b.id]:'running',[c.id]:'running'})+');';
 page.on('pageerror',error=>errors.push(error.message));
 page.on('requestfailed',request=>{
  if(request.url().endsWith('/tasks/worker-updates')&&request.postDataJSON()?.args?.[0]===a.id)readAborted=true;
 });
 await page.exposeFunction('workerTabsCall',handle);
 if(web){
  await page.addInitScript({content:runtime.replace('export const Call=','window.fixtureCall=')});
  await page.route('**/api/v1/**',async route=>{
   const path=new URL(route.request().url()).pathname;
   if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'synthetic',version:'FIXTURE-worker-tabs',capabilities:{web:true}}});
   if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
   if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
   if(path==='/api/v1/attachments'){
    const form=route.request().postDataBuffer().toString();
    check(form.includes('name="worker"\r\n\r\n'+a.id)&&form.includes(stagedFiles[0].name),'wrong upload owner or file');
    return route.fulfill({json:{value:[stagedFiles.shift()]}});
   }
   const method=routeNames[path],args=route.request().postDataJSON()?.args??[];
   if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
   if(method==='SetupOverview'&&holdCloseGuard){
    holdCloseGuard=false;
    await new Promise(resolve=>{releaseCloseGuard=resolve;});
    return route.fulfill({status:503,json:{error:'fixture_navigation_failure'}});
   }
   const value=workerMethods.includes(method)?await handle(method,args):
    await page.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
   return route.fulfill({json:{value}});
  });
 }else{
  await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:runtime}));
 }
 const prefix='output/playwright/worker-tabs/'+(web?'web-zh':zh?'desktop-zh':'desktop-en');
 await page.setViewportSize({width:1440,height:860});
 await page.goto(base+(web?'/web.html#/chat':'/index.html?surface=context'));
 const pane=page.locator('.desktop-worker-pane'),tabs=pane.getByRole('tab'),plus=pane.locator('.worker-tab-add');
 const toggle=page.locator('.desktop-split-toggle'),editor=pane.locator('textarea.composer-editor'),scroll=pane.locator('.worker-chat-scroll');
 const tab=task=>pane.getByRole('tab',{name:task.title,exact:true});
 const active=pane.getByRole('tab',{selected:true});
 const alignment=[];
 const measureAlignment=async scenario=>{
  const geometry=await pane.locator('.worker-tab-bar').evaluate(bar=>{
   const top=bar.getBoundingClientRect().top;
   const center=node=>{const rect=node.getBoundingClientRect();return rect.top+rect.height/2-top;};
   const track=bar.querySelector('.worker-tab-strip');
   const tab=track.querySelector('.worker-tab[data-active]');
   const select=tab.querySelector('[role="tab"]');
   const close=tab.querySelector('.worker-tab-close'),add=bar.querySelector('.worker-tab-add');
   const list=select.querySelector(':scope > svg');
   const showClose=tab.getBoundingClientRect().width>=96;
   if(showClose!==!!close.offsetWidth)throw Error('Unexpected close button visibility');
   return {barHeight:bar.getBoundingClientRect().height,centers:{
    tab:center(tab),select:center(select),...(select.querySelector('.worker-tab-title').offsetWidth?{title:center(select.querySelector('.worker-tab-title'))}:{}),
    ...(showClose?{close:center(close),closeIcon:center(close.querySelector('svg'))}:{}),add:center(add),addIcon:center(add.querySelector('svg')),
    ...(list?{listIcon:center(list)}:{}),
   },hitAreas:(showClose?[close,add]:[add]).map(button=>{const {width,height}=button.getBoundingClientRect();return [width,height];}),
    overflow:track.scrollWidth-track.clientWidth};
  });
  alignment.push({scenario,...geometry});
  return geometry;
 };
 const row=task=>pane.locator('.desktop-worker-row').filter({hasText:task.title});
 const capsule=task=>page.locator('.task-message-action').filter({hasText:task.title});
 const methodCalls=method=>calls.filter(call=>call.method===method);
 const reads=()=>calls.filter(call=>['WorkerTaskUpdates','WorkerTaskHistory'].includes(call.method));
 const expectActive=async task=>{
  await until(async()=>await active.getAttribute('aria-label')===task.title,'wrong selected task');
  await editor.waitFor();
 };
 const verifyCapsules=async expected=>{
  await until(async()=>JSON.stringify(await Promise.all([a,b,c].map(task=>capsule(task).getAttribute('data-state'))))===JSON.stringify(expected),
   'main chat capsules did not reflect the shared snapshot');
 };
 const runningCapsules=['native.taskRunning','native.taskRunning','native.taskRunning'];
 const add=async()=>{
  await plus.click();
  await pane.locator('.desktop-worker-list').waitFor();
 };
 await verifyCapsules(runningCapsules);
 check(!methodCalls('WorkerTasks').length&&!reads().length,'closed split issued Worker reads for capsules');
 await page.screenshot({path:prefix+'-capsules-running-closed.png'});
 await toggle.click();
 await row(a).waitFor();
 await verifyCapsules(runningCapsules);
 const initial=await active.getAttribute('id');
 await measureAlignment('empty tab');
 await page.screenshot({path:prefix+'-new-tab.png'});
 await row(a).hover();
 const outer=pane.getByRole('tooltip');
 await outer.getByRole('img',{name:/openai/i}).waitFor();
 const fullDetails=await outer.textContent();
 check(!/GMT[+-]\d{3,4}:/.test(fullDetails),'time zone ran into the hour');
 const execution=await outer.locator('.worker-execution').textContent();
 check(execution.includes(zh?'极高':'xhigh')&&execution.includes('gpt-6.3-astra')&&!/codex\/|openai|private-profile/i.test(execution),'outer model label');
 await pane.screenshot({path:prefix+'-list-tip.png'});
 await row(a).click();
 await expectActive(a);
 await measureAlignment('ordinary task');
 check(await active.getAttribute('id')===initial,'first task did not fill the new tab');
 await editor.fill('Draft A before switching');
 if(attachments){
  const chips=pane.locator('.worker-compose .attachments li'),send=pane.locator('.worker-compose .send');
  const paste=async(name,type)=>editor.evaluate((el,{name,type})=>{
   const data=new DataTransfer();
   data.items.add(new File(['fixture'],name,{type}));
   data.setData('text/plain','do not replace caption');
   return !el.dispatchEvent(new ClipboardEvent('paste',{clipboardData:data,bubbles:true,cancelable:true}));
  },{name,type});
  for(const [name,type] of [['screen.png','image/png'],['notes.txt','text/plain']]){
   check(await paste(name,type),'unhandled file paste');
   await chips.filter({hasText:name}).waitFor();
  }
  await chips.locator('img').waitFor();
  check(await editor.inputValue()==='Draft A before switching','paste replaced text');
  await add();await row(b).click();await expectActive(b);
  check(!await chips.count()&&!await editor.inputValue(),'draft leaked to B');
  await tab(a).click();await expectActive(a);
  check(await chips.count()===2,'A attachments lost');
  await send.click();
  await pane.locator('.worker-action-feedback').filter({hasText:/附件|attachments/}).waitFor();
  check(await chips.count()===2&&await editor.inputValue()==='Draft A before switching','rejection lost draft');
  await chips.first().locator('button:last-child').last().click();
  await editor.fill('');
  await send.click();
  const reconcile=pane.locator('.worker-receipt-check');
  await reconcile.waitFor();
  check(await chips.count()===1&&await send.isDisabled(),'unknown receipt dropped or unlocked the selection');
  const original=methodCalls('SendWorkerAttachments')[1].args[1];
  await reconcile.click();
  await until(async()=>await chips.count()===0,'accepted files not cleared');
  await until(()=>methodCalls('RemoveWorkerFiles').length===2,'draft cleanup missing');
  check(methodCalls('WorkerTaskReceipt').some(({args})=>args[0]===a.id&&args[1]===original),'wrong receipt lookup');
  const writes=methodCalls('SendWorkerAttachments').map(c=>c.args);
  check(writes.length===2&&writes.every(args=>args[0]===a.id&&args[3]==='turn-a')&&writes[0][2]==='Draft A before switching'&&writes[0][4].join()==='screen,notes'&&writes[1][2]===''&&writes[1][4].join()==='notes','wrong attachment dispatch');
  check(!methodCalls('ContinueWorkerTask').length&&!methodCalls('StopWorkerTask').length&&!errors.length,'unexpected fallback or page error');
  return {web,attachments:true};
 }
 await scroll.getByText(a.id+' · 36',{exact:false}).waitFor();
 await scroll.hover({position:{x:50,y:130}});
 await page.mouse.wheel(0,-820);
 await page.waitForFunction(()=>!document.querySelector('.worker-chat-scroll').hasAttribute('data-following'));
 const readingTop=await scroll.evaluate(node=>node.scrollTop);

 holdRead='retired';
 await page.evaluate(()=>window.dispatchEvent(new Event('online')));
 await until(()=>heldRead,'did not start a delayed observation of task A');
 await add();
 const listReads=methodCalls('WorkerTasks').length;
 const noDetailReads=reads().length;
 await page.evaluate(()=>window.dispatchEvent(new Event('online')));
 await until(()=>methodCalls('WorkerTasks').length>listReads,'new tab did not read the existing task list');
 check(reads().length===noDetailReads,'a background task read ran while viewing the list');
 const blank=await active.getAttribute('id');
 await row(b).click();
 await expectActive(b);
 await verifyCapsules(runningCapsules);
 check(await pane.locator('.worker-chat-heading').count()===0,'Worker detail kept its duplicate heading');
 await tab(a).hover();
 const tooltip=pane.getByRole('tooltip');
 await tooltip.getByText(a.title,{exact:true}).waitFor();
 await tooltip.getByRole('img',{name:/openai/i}).waitFor();
 check(await tooltip.textContent()===fullDetails,'list and tab execution details differ');
 await pane.screenshot({path:prefix+'-tab-tip.png'});
 await tab(b).hover();
 await tooltip.getByText(b.title,{exact:true}).waitFor();
 check((await tooltip.innerText()).includes('fixture-provider-b')&&(await tooltip.innerText()).includes('gpt-fixture-b'),'B tooltip lost its own model identity');
 const stillHidden=async label=>{
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  check(await tooltip.count()===0,label+' restored the previous tooltip');
 };
 const flipSplit=()=>toggle.evaluate(button=>button.click());
 await flipSplit();
 await pane.waitFor({state:'hidden'});
 await flipSplit();
 await expectActive(b);
 await stillHidden('Reopening the split');
 if(web){
  check(await tab(b).evaluate(button=>button===document.activeElement),'Web reopen lost the selected tab focus');
  const settings=method=>page.evaluate(async method=>{await (await import('/src/desktop.ts')).desktop(method);},method);
  const overlay=page.locator('.web-settings-panel');
  await page.keyboard.press('Tab');
  await tab(b).focus();
  await tooltip.getByText(b.title,{exact:true}).waitFor();
  await settings('OpenSettings');
  await overlay.waitFor();
  await stillHidden('Covering the split with settings');
  await settings('CloseSettings');
  await overlay.waitFor({state:'hidden'});
  await expectActive(b);
  await stillHidden('Returning from settings');
  check(await tab(b).evaluate(button=>button===document.activeElement),'settings did not restore keyboard focus to the prior Worker tab');
  await page.screenshot({path:'output/playwright/pr432/worker-return-from-settings.png'});
  await page.keyboard.press('Tab');
  await page.keyboard.press('Shift+Tab');
  await tooltip.getByText(b.title,{exact:true}).waitFor();
 }
 await tab(b).hover();
 await tooltip.getByText(b.title,{exact:true}).waitFor();
 check(await page.locator('.worker-terminal-slot,.worker-terminal-action,.worker-terminal-menu').count()===0,'retired external terminal controls returned');
 await page.screenshot({path:prefix+'-wide-tooltip.png'});
 await page.mouse.move(6,95);
 check(await tab(b).getAttribute('id')===blank,'second task did not fill its list tab');
 check(await pane.locator('.worker-tab-strip').evaluate(strip=>strip.scrollWidth<=strip.clientWidth+1),'two tabs did not fit the wide strip');
 await editor.fill('Draft B stays separate');
 heldRead();
 await until(()=>readDelivered,'late observation was not released by the fixture');
 check(!await pane.getByText('Late response from task A').count(),'late observation painted in B');
 if(web)await until(()=>readAborted,'Web left a retired task read in flight');
 const onlyB=reads().length;
 const countB=methodCalls('WorkerTaskUpdates').filter(v=>v.args[0]===b.id).length;
 await page.evaluate(()=>window.dispatchEvent(new Event('online')));
 await until(()=>methodCalls('WorkerTaskUpdates').filter(v=>v.args[0]===b.id).length>countB,'foreground observation did not refresh');
 check(reads().slice(onlyB).every(call=>call.args[0]===b.id),'background tab kept observing');
 await add();
 await row(a).click();
 await expectActive(a);
 check(await tab(a).count()===1&&await tabs.count()===3,'selecting an open task made a duplicate or removed the new tab');
 await capsule(b).click();
 await expectActive(b);
 check(await tabs.count()===3&&await editor.inputValue()==='Draft B stays separate','capsule duplicated a task or discarded B draft');
 await capsule(c).click();
 await expectActive(c);
 check(await tab(c).count()===1&&await tabs.count()===4,'capsule did not open the third task');
 const backgroundSpinner=tab(b).locator('.worker-tab-progress');
 for(const statuses of [{},undefined]){
  await page.evaluate(statuses=>window.fixtureWorkerStatuses(statuses),{[a.id]:'running',[b.id]:'running',[c.id]:'running'});
  await verifyCapsules(runningCapsules);
  await backgroundSpinner.waitFor();
  await page.evaluate(statuses=>window.fixtureWorkerStatuses(statuses),statuses);
  await verifyCapsules([null,null,null]);
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  check(!await backgroundSpinner.count(),'non-current detail tab fell back to the last running list row');
  check(await active.getAttribute('aria-label')===c.title,'status withdrawal switched the current detail');
 }
 await page.screenshot({path:prefix+'-no-background-spinner.png'});
 await page.evaluate(statuses=>window.fixtureWorkerStatuses(statuses),{[a.id]:'running',[b.id]:'running',[c.id]:'running'});
 const expectFocused=async task=>{
  await expectActive(task);
  check(await tab(task).evaluate(node=>node===document.activeElement),'keyboard focus did not follow the selected Worker tab');
 };
 await expectFocused(c);
 await page.keyboard.press('Home');
 await expectFocused(a);
 await page.keyboard.press('End');
 await expectFocused(c);
 await tooltip.getByText(c.title,{exact:true}).waitFor();
 check(await tab(c).getAttribute('aria-describedby')===await tooltip.getAttribute('id'),'focused Worker tab was not associated with its tooltip');
 check(await tooltip.locator('.worker-execution b, .worker-execution small').count()===0,'missing model fields added placeholder text');
 check(await tab(c).locator('.worker-tab-title').evaluate(node=>node.scrollWidth>node.clientWidth),'long title was not ellipsized');
 await page.keyboard.press('Escape');
 await tooltip.waitFor({state:'hidden'});
 await expectFocused(c);
 // Open enough tabs to exceed the former five-task history cache.
 for(const task of tasks.slice(3)){
  await capsule(task).click();
  await expectActive(task);
  await scroll.getByText(task.id+' · 36',{exact:false}).waitFor();
 }
 const tooltipPosition=async(task,width,label)=>{
  await page.setViewportSize({width,height:860});
  const anchor=tab(task);
  await page.mouse.move(5,95);
  await anchor.hover();
  await tooltip.getByText(task.title,{exact:true}).waitFor();
  const position=await anchor.evaluate(button=>{
   const bar=button.closest('.worker-tab-bar'),tip=bar.querySelector('.worker-tab-tooltip');
   const box=bar.getBoundingClientRect(),target=button.getBoundingClientRect(),popup=tip.getBoundingClientRect();
   const expected=Math.max(8,Math.min(target.left-box.left,box.width-popup.width-8));
   return {left:popup.left-box.left,expected,width:popup.width,gutter:box.right-popup.right,anchor:target.left-box.left,barWidth:box.width};
  });
  check(Math.abs(position.left-position.expected)<=1&&position.gutter>=7,'tooltip used a fixed width or overflowed: '+JSON.stringify(position));
  await page.screenshot({path:'output/playwright/pr432/worker-'+(web?'web':'desktop')+'-'+label+'.png'});
  return position;
 };
 await page.setViewportSize({width:900,height:860});
 await page.locator('.desktop-chat-divider').waitFor();
 const splitAlignment=await measureAlignment('multiple tabs in a narrow split');
 check(splitAlignment.overflow<=1,'narrow strip overflowed');
 const fit=async()=>{
  const result=await pane.locator('.worker-tab-strip').evaluate(strip=>{
   const bounds=strip.getBoundingClientRect();
   const buttons=[...strip.querySelectorAll('[role=tab]')];
   return {count:buttons.length,overflow:strip.scrollWidth-strip.clientWidth,visible:buttons.every(button=>{
    const tab=button.parentElement.getBoundingClientRect(),rect=button.getBoundingClientRect();
    return tab.left>=bounds.left-1&&tab.right<=bounds.right+1&&rect.width>0&&
     button.contains(document.elementFromPoint(rect.x+rect.width/2,rect.y+rect.height/2));
   })};
  });
  check(result.visible&&result.overflow<=1,'hidden or scrolling tabs: '+JSON.stringify(result));
  return result;
 };
 const order=()=>tabs.evaluateAll(nodes=>nodes.map(node=>node.id));
 const drag=async(from,to,cancel=false,overClose=false)=>{
  const before=await order(),selected=await active.getAttribute('id'),url=page.url();
  const start=await tabs.nth(from).boundingBox();
  const end=await (overClose?pane.locator('.worker-tab-close').nth(to):tabs.nth(to)).boundingBox();
  check(await tabs.nth(from).evaluate(node=>{
   const style=getComputedStyle(node);
   return style.getPropertyValue('--wails-draggable').trim()==='no-drag'&&
    (style.userSelect==='none'||style.webkitUserSelect==='none');
  }),'tab is draggable as a native window or selectable text');
  await page.mouse.move(start.x+start.width/2,start.y+start.height/2);
  await page.mouse.down();
  await page.mouse.move(end.x+end.width/2,end.y+end.height/2,{steps:8});
  await pane.locator('.worker-tab[data-dragging]').waitFor();
  if(cancel)await page.keyboard.press('Escape');
  await page.mouse.up();
  if(!cancel)before.splice(to,0,...before.splice(from,1));
  await until(async()=>JSON.stringify(await order())===JSON.stringify(before),'drag changed the wrong tabs');
  check(await active.getAttribute('id')===selected&&page.url()===url,'drag changed selection or route');
  check(await page.evaluate(()=>getSelection().isCollapsed),'drag selected text');
 };
 const menu=page.getByRole('menu'),items=menu.getByRole('menuitem');
 const context=async button=>{
  const selected=await active.getAttribute('id');
  await button.click({button:'right'});
  await menu.waitFor();
  check(await active.getAttribute('id')===selected&&!await tooltip.count(),'context menu selected its target or kept a tooltip');
  check(JSON.stringify(await items.allTextContents())===JSON.stringify(zh?
   ['关闭','关闭其他标签页','关闭右侧标签页']:['Close','Close other tabs','Close tabs to the right']),'incorrect tab actions');
 };
 const originalOrder=await order();
 const splitFit=await fit();
 await drag(0,4);
 await drag(4,0);
 await drag(2,5,true);
 await page.setViewportSize({width:1600,height:860});
 const lastTask=tasks.at(-1);
 for(let i=0;i<7;i++)await add();
 const dense=await fit();
 check(dense.count===14,'missing blank tabs');
 await page.mouse.move(5,95);
 await pane.screenshot({path:prefix+'-dense.png'});
 await context(tab(b));
 await pane.screenshot({path:prefix+'-context.png',animations:'disabled'});
 await page.keyboard.press('Escape');
 await menu.waitFor({state:'hidden'});
 await page.setViewportSize({width:390,height:810});
 await page.locator('.desktop-chat-pane').waitFor({state:'hidden'});
 const compactFit=await fit();
 await pane.screenshot({path:prefix+'-compact.png',animations:'disabled'});
 await tab(b).hover();
 await tooltip.getByText(b.title,{exact:true}).waitFor();
 await context(tabs.last());
 check(await items.last().isDisabled(),'rightmost tab allowed a right close');
 await pane.screenshot({path:prefix+'-disabled.png',animations:'disabled'});
 await page.keyboard.press('End');
 check(await items.nth(1).evaluate(item=>item===document.activeElement),'keyboard landed on disabled action');
 await page.keyboard.press('Escape');
 await context(tab(lastTask));
 await items.last().click();
 await expectActive(lastTask);
 check(JSON.stringify(await order())===JSON.stringify(originalOrder),'close right missed blank tabs');
 await active.press('Shift+F10');
 await menu.waitFor();
 await page.keyboard.press('Escape');
 await expectFocused(lastTask);

 const shortTooltip=await tooltipPosition(tasks.at(-1),1440,'short-right-wide');
 const shortTooltipCompact=await tooltipPosition(tasks.at(-1),600,'short-right-compact');
 await measureAlignment('multiple tabs in a narrow panel');
 check(shortTooltipCompact.left>shortTooltipCompact.barWidth-328+8&&Math.abs(shortTooltipCompact.left-shortTooltipCompact.anchor)<=1,'short fixture does not exercise the former fixed-width clamp');
 await page.setViewportSize({width:1440,height:860});
 await tab(c).click();
 await expectActive(c);
 const longTooltipWide=await tooltipPosition(c,1440,'long-wide');
 await drag(3,6);
 const longTooltipCompact=await tooltipPosition(c,600,'long-right-compact');
 check(Math.abs(longTooltipCompact.gutter-8)<=1,'long fixture does not reach the right gutter');
 await drag(6,3);
 const longTooltip=await tooltipPosition(c,390,'long-narrow');
 await page.setViewportSize({width:1440,height:860});
 await page.mouse.move(6,95);
 heldRead=undefined;
 holdRead='fresh';
 await tab(a).click();
 await expectActive(a);
 await until(()=>heldRead,'returning to A did not obtain a new observation');
 check(await pane.locator('.worker-chat-status').count()===0,'cached status appeared as current after switching tabs');
 await verifyCapsules(runningCapsules);
 check(await pane.locator('.worker-compose button').last().isDisabled(),'cached observation enabled follow-up');
 check(await editor.inputValue()==='Draft A before switching','switching back lost A draft');
 check(!await pane.getByText('Late response from task A').count(),'retired observation reached the reopened task');
 check(Math.abs(await scroll.evaluate(node=>node.scrollTop)-readingTop)<=1,'switching back lost A reading position');
 heldRead();
 await until(async()=>!await pane.locator('.worker-compose button').last().isDisabled(),'fresh read did not restore follow-up');
 check(await pane.locator('.worker-chat-notice').count()===0,'tab recovery added a connection banner');
 await page.screenshot({path:prefix+'-wide.png'});

 await tab(a).press('ArrowRight');
 await expectActive(b);
 check(await active.evaluate(node=>node===document.activeElement),'keyboard navigation left focus behind');
 await tab(b).press('Home');
 await expectActive(a);
 check(await active.evaluate(node=>node===document.activeElement),'Home failed to focus the first tab');
 await until(async()=>!await pane.locator('.worker-compose button').last().isDisabled(),'keyboard return did not refresh the follow-up guard');
 await editor.press('Enter');
 await until(()=>heldSend,'follow-up did not issue an original request');
 await tab(b).click();
 await expectActive(b);
 check(await editor.inputValue()==='Draft B stays separate','A sending reached the editor in B');
 await tab(a).click();
 await expectActive(a);
 check(await editor.getAttribute('readonly')!==null,'returning to A lost its in-flight send guard');
 await editor.press('Enter');
 check(methodCalls('ContinueWorkerTask').length===1,'returning to A replayed its input');
 await tab(a).press('Delete');
 await expectActive(b);
 check(await tab(a).count()===0,'switching after Delete left the closed tab in the strip');
 heldSend();
 await until(()=>receipt,'late follow-up was not released by the fixture');
 check(await editor.inputValue()==='Draft B stays separate','late A receipt cleared B draft');
 check(methodCalls('ContinueWorkerTask').length===1&&methodCalls('ContinueWorkerTask')[0].args[0]===a.id,'follow-up was routed to the wrong task');

 if(web){
  // A browser traversal is still able to select the original deep link.
  await page.goBack();
  await expectActive(a);
  check(await editor.inputValue()==='','reopened A did not apply its own accepted receipt');
  await page.goForward();
  await expectActive(b);
 }else{
  await capsule(a).click();
  await expectActive(a);
  check(await editor.inputValue()==='','reopened A did not apply its own accepted receipt');
  await tab(b).click();
  await expectActive(b);
 }

 await page.setViewportSize({width:390,height:810});
 await page.locator('.desktop-chat-pane').waitFor({state:'hidden'});
 await page.screenshot({path:prefix+'-narrow.png'});
 await tab(b).hover();
 await tooltip.getByText(b.title,{exact:true}).waitFor();
 await page.screenshot({path:prefix+'-narrow-tooltip.png'});
 await page.mouse.move(6,95);
 check(await page.evaluate(()=>{
  const plus=document.querySelector('.worker-tab-add').getBoundingClientRect();
  const tools=document.querySelector('.desktop-window-tools button').getBoundingClientRect();
  const composer=document.querySelector('.worker-compose').getBoundingClientRect();
  return document.documentElement.scrollWidth<=innerWidth&&plus.right<tools.left&&composer.bottom<=innerHeight;
 }),'narrow panel overflowed or covered the new-tab button');
 await editor.fill('');
 await pane.locator('.worker-compose button').last().click();
 await until(()=>methodCalls('StopWorkerTask').length===1,'stop was not sent');
 check(JSON.stringify(methodCalls('StopWorkerTask')[0].args)===JSON.stringify([b.id,'original-stop-b']),'stop used a different execution');
 // Only Bot owns native approval decisions.
 check(await pane.getByRole('button',{name:zh?'本次允许':'Allow once',exact:true}).count()===0,'native approval leaked into the Worker pane');
 check(methodCalls('Decide').length===0,'stopping B decided a pending approval');
 await page.setViewportSize({width:1440,height:860});
 await page.evaluate(value=>{window.fixtureApprovals([value]);window.dispatchEvent(new Event('online'));},approval);
 const chat=page.locator('.desktop-chat-pane');
 const allow=chat.getByRole('button',{name:zh?'本次允许':'Allow once',exact:true});
 await chat.locator('.interaction-trigger:visible').or(allow).first().waitFor();
 if(!await allow.isVisible())await chat.locator('.interaction-trigger').click();
 await allow.click();
 await until(()=>methodCalls('Decide').length===1,'approval was not sent');
 check(methodCalls('Decide')[0].args[0].id===approval.id,'approval used a different request');
 await page.evaluate(()=>{window.fixtureApprovals([]);window.dispatchEvent(new Event('online'));});
 await page.setViewportSize({width:390,height:810});
 await chat.waitFor({state:'hidden'});
 const writes=methodCalls('ContinueWorkerTask').length+methodCalls('StopWorkerTask').length+methodCalls('Decide').length;
 const last=await tabs.last().getAttribute('id');
 await active.press('End');
 await until(async()=>await active.getAttribute('id')===last,'End did not focus the last tab');
 const left=await tabs.nth(await tabs.count()-2).getAttribute('aria-label');
 await active.press('Delete');
 await until(async()=>await active.getAttribute('aria-label')===left,'closing the last-in-order tab did not select its left neighbor');
 // Compact tabs keep Delete. At two tabs, the narrow pane also has
 // room for the full close controls, including the background one.
 while(await tabs.count()>2){
  const previous=await active.getAttribute('id');
  await active.press('Delete');
  await until(async()=>await active.getAttribute('id')!==previous,'close did not change selection');
 }
 check(await tabs.count()===2,'expected two remaining tabs');
 const background=pane.locator('.worker-tab:not([data-active]) .worker-tab-close').last();
 const selected=await active.getAttribute('id');
 await background.click();
 check(await active.getAttribute('id')===selected,'background close changed the foreground task');
 check(await tabs.count()===1,'background close failed');
 holdCloseGuard=web;
 await active.press('Delete');
 await pane.waitFor({state:'hidden'});
 check(await toggle.getAttribute('aria-expanded')==='false','last task tab did not collapse the split');
 await verifyCapsules(runningCapsules);
 check(await toggle.evaluate(node=>document.activeElement===node),'closing the last tab lost keyboard focus');
 if(web){
  await until(()=>releaseCloseGuard,'Web close did not request the chat route');
  check(await page.evaluate(()=>location.hash!=='#/chat'),'Web fixture did not hold the navigation guard');
  releaseCloseGuard();
  const recovery=page.locator('.web-content > .operation-error');
  await recovery.waitFor();
  check(await page.evaluate(()=>location.hash!=='#/chat'),'failed close unexpectedly changed the URL');
  await pane.waitFor({state:'hidden'});
  await page.screenshot({path:prefix+'-last-tab-close-retry.png'});
  await recovery.getByRole('button').click();
  await recovery.waitFor({state:'hidden'});
  check(await page.evaluate(()=>location.hash==='#/chat'),'retry restored the previous task URL instead of returning to chat');
  await pane.waitFor({state:'hidden'});
 }
 await page.screenshot({path:prefix+'-last-tab-closed.png'});
 await toggle.click();
 await pane.locator('.desktop-worker-list').waitFor();
 await row(a).waitFor();
 check(await tabs.count()===1&&await active.getAttribute('aria-label')===(zh?'新标签页':'New tab'),'reopen failed to show one default list');
 await pane.locator('.worker-tab-close').click();
 await pane.waitFor({state:'hidden'});
 check(await toggle.getAttribute('aria-expanded')==='false','closing the only new-tab page left an open split');
 await page.evaluate(statuses=>window.fixtureWorkerStatuses(statuses),{[a.id]:'completed',[b.id]:'failed',[c.id]:'unknown'});
 await verifyCapsules(['native.taskFinished','native.taskFailed',null]);
 await page.screenshot({path:prefix+'-capsules-terminal-closed.png'});
 await toggle.click();
 await row(a).waitFor();
 check(await tabs.count()===1,'reopening after a blank tab close restored retired tabs');
 await page.screenshot({path:prefix+'-default-list-reopened.png'});
 // This continuation originated outside the workbench. There is no
 // composer draft to reconcile on tab return, reopen or renderer restart.
 const original='original-followup';
 continuation={id:original,requestId:original,historyId:original,turnKey:'second',kind:'user',text:'Follow-up',status:'pending'};
 d.status='running';
 await row(d).click();
 await scroll.locator('.worker-user-text').filter({hasText:'Follow-up'}).waitFor();
 check(await scroll.locator('.worker-input-status').count()===0,'live follow-up added a delivery line');
 await add();
 d.status='interrupted';
 d.awaitingInput=true;
 d.outcome='unknown';
 d.statusCurrent=false;
 continuation.status='unknown';
 const terminal=scroll.locator('.worker-turn[data-turn-state=cancelled]');
 const checkDelivery=terminal.locator('.worker-receipt-check');
 const checks=methodCalls('WorkerTaskReceipt').length;
 await tab(d).click();
 await checkDelivery.waitFor();
 await pane.locator('.worker-tab[data-active] .worker-tab-close').click();
 await row(d).click();
 await checkDelivery.waitFor();
 // Desktop restores only after WorkerTasks validates the saved selection.
 // Waiting for the toggle alone races that read and can click a vanished row.
 if(!web)await page.waitForFunction(id=>JSON.parse(localStorage.getItem('caelis.chat.split'))?.task===id,d.id);
 await page.reload();
 await tab(d).waitFor();
 await checkDelivery.waitFor();
 await scroll.getByText(previous.text,{exact:true}).waitFor();
 check(methodCalls('WorkerTaskReceipt').length===checks,'tab lifecycle issued a new receipt request');
 const held=Promise.withResolvers();
 deliveryChecks.push(held.promise,{id:'different-input',outcome:'accepted'},
  {id:original,outcome:'unknown',checkIssue:'failed'},{id:original,outcome:'unknown',checkIssue:'unavailable'},
  {id:original,outcome:'accepted'});
 const feedback=terminal.locator('.worker-input-status');
 await checkDelivery.click();
 await until(()=>checkDelivery.isDisabled(),'receipt check did not disable the button');
 check(/正在核对|Checking delivery/.test(await feedback.innerText()),'no visible progress during the receipt read');
 await checkDelivery.evaluate(button=>button.click());
 held.resolve({id:original,outcome:'unknown'});
 await feedback.getByText(/仍无法确认|still unconfirmed/).waitFor();
 await pane.screenshot({path:prefix+'-delivery-unknown.png'});
 await checkDelivery.click();
 await feedback.getByText(/暂时无法核对|unavailable/).waitFor();
 await checkDelivery.click();
 await feedback.getByText(/核对失败|check failed/).waitFor();
 await checkDelivery.click();
 await feedback.getByText(/暂时无法核对|unavailable/).waitFor();
 await checkDelivery.click();
 await feedback.waitFor({state:'detached'});
 await checkDelivery.waitFor({state:'hidden'});
 await terminal.locator('.worker-turn-terminal-status').waitFor();
 const checked=methodCalls('WorkerTaskReceipt').slice(checks);
 check(checked.length===5&&checked.every(({args})=>args[0]===d.id&&args[1]===original),'changed original receipt identity');
 check(writes===3&&methodCalls('ContinueWorkerTask').length+methodCalls('StopWorkerTask').length+methodCalls('Decide').length===3,'closing tabs issued a Worker operation');

 // Batch edits must keep surviving IDs and never mutate the Worker.
 const beforeBatch=calls.length;
 await page.setViewportSize({width:1440,height:860});
 await add();
 await row(b).click();
 await expectActive(b);
 await editor.fill('Batch draft B');
 await add();
 await add();
 await drag(3,1,false,true);
 await drag(2,0);
 const labels=()=>tabs.evaluateAll(nodes=>nodes.map(node=>node.getAttribute('aria-label')));
 const afterMove=await labels();
 if(!web){
  await page.waitForFunction(()=>JSON.parse(localStorage.getItem('caelis.chat.split')).tabs?.index===2);
  await page.reload();
  await until(async()=>JSON.stringify(await labels())===JSON.stringify(afterMove),'desktop order did not survive reload');
  check(await active.getAttribute('id')===await tabs.nth(2).getAttribute('id'),'restored the wrong blank tab');
  await tab(b).click();
  await expectActive(b);
  await editor.fill('Batch draft B');
 }else{
  await tab(b).click();
  await expectActive(b);
  await page.goBack();
  await pane.locator('.desktop-worker-list').waitFor();
  await page.goForward();
  await expectActive(b);
  check(JSON.stringify(await labels())===JSON.stringify(afterMove),'Web traversal changed reordered tabs');
 }
 await context(tabs.nth(2));
 await items.last().click();
 check(await tabs.count()===3&&await editor.inputValue()==='Batch draft B','close right changed a surviving selection');
 await context(tabs.nth(1));
 await items.first().click();
 check(await tabs.count()===2&&await active.getAttribute('aria-label')===b.title,'background close changed the active tab');
 await context(tabs.last());
 await items.nth(1).click();
 await pane.locator('.desktop-worker-list').waitFor();
 check(await tabs.count()===1,'close others did not keep only its blank target');
 await context(active);
 check(await items.nth(1).isDisabled()&&await items.last().isDisabled(),'single tab enabled a batch command');
 await page.keyboard.press('Escape');
 await row(b).click();
 await expectActive(b);
 check(await editor.inputValue()==='Batch draft B','closing other tabs discarded the draft');
 check(!calls.slice(beforeBatch).some(({method})=>['ContinueWorkerTask','StopWorkerTask','Decide','WorkerTaskReceipt'].includes(method)),
  'batch edits issued a Worker mutation or receipt check');
 check(!errors.length,errors.join('\n'));
 check(alignment.every(({centers,hitAreas})=>hitAreas.every(area=>area.every(size=>size>=28))&&
  Object.values(centers).every(center=>Math.abs(center-centers.tab)<=0.5)),
 'Worker tab controls did not share a center line or lost hit area: '+JSON.stringify(alignment));
 return {surface:web?'Web':'desktop renderer',locale,alignment,splitFit,dense,compactFit,tasks:tasks.length,originalReadingTop:readingTop,backgroundTaskReads:0,
  releasedLateObservation:readDelivered,webAbortedOldRead:web?readAborted:undefined,continueTarget:a.id,stopTarget:b.id,
  approvalTarget:approval.id,draftIsolation:true,freshStatusAndActionGuard:true,singleSubmission:true,keyboardNavigation:true,narrowWidth:390,lastCloseCollapsed:true,finalList:true,
  interruptedFollowup:true,lastCloseRetry:web,backgroundStatusWithdrawn:true,tooltipLifecycle:true,settingsFocusRestored:web,shortTooltip,shortTooltipCompact,longTooltipWide,longTooltipCompact,longTooltip,errors};
}
