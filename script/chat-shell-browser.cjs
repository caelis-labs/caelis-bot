// Run with playwright-cli against script/input-menu-preview.mjs.
async page=>{
 const base=new URL(page.url()).origin;
 const out='output/playwright';
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const check=(ok,message)=>{if(!ok)throw Error(message);};
 const tasks=Array.from({length:20},(_,index)=>({
  id:'fixture-'+index,title:'Task '+index,status:index===9?'running':'completed',
  prompt:'  原始任务 '+index+'\n\n'+(index===9?'verylongidentifier'.repeat(200)+'\n第二段\n'.repeat(80):'任务要求\n保留第二行。')+'\n最后一行',
 }));
 const layouts=[
  {width:248,height:360,reverse:false,left:0,top:0,prompt:{left:254,top:40,width:380,height:280}},
  {width:248,height:360,reverse:true,left:386,top:0,prompt:{left:0,top:80,width:380,height:280}},
 ];
 let layout=layouts[0];
 const errors=[],actions=[];
 page.on('pageerror',error=>errors.push(error.message));
 const context=page.context(),dock=await context.newPage();
 dock.on('pageerror',error=>errors.push(error.message));
 const present=(section)=>page.evaluate(section=>window.prepareSurface('chat',++window.fixtureToken,section),section);
 await page.addInitScript(()=>{
  window.fixtureToken=0;
  localStorage.removeItem('caelis.chat.split');
 });
 await page.route('**/wails/runtime.js*',route=>route.fulfill({
  contentType:'application/javascript',
  body:source.replace('switch(method){',`switch(method){
   case 'WorkerTasks':return ${JSON.stringify(tasks)};
   case 'WorkerTaskObservation':return {task:${JSON.stringify(tasks)}.find(task=>task.id===args[0]),items:[],revision:'fixture'};
   case 'WorkerTaskConversation':return {messages:[]};
   case 'WorkerTerminalAvailable':return true;`),
 }));
 await dock.exposeFunction('fixtureDockAction',async(method,id)=>{
  if(method==='state')return {tasks,expanded:true,layout};
  if(method==='toggle'){actions.push(id);await present('toggle-worker:'+id);}
 });
 await dock.route('**/wails/runtime.js*',route=>route.fulfill({
  contentType:'application/javascript',
  body:source.replace('switch(method){',`switch(method){
   case 'WindowsTaskDockState':return window.fixtureDockAction('state');
   case 'ToggleWorkerTask':return window.fixtureDockAction('toggle',args[0]);
   case 'SetWindowsTaskPromptVisible':return;`),
 }));
 await page.setViewportSize({width:1360,height:850});
 await page.goto(base+'/index.html?surface=context');
 const toggle=page.locator('.desktop-split-toggle'),toolbar=page.locator('.desktop-window-tools');
 const divider=page.getByRole('separator'),pane=page.locator('.desktop-worker-pane');
 const settings=toolbar.locator('button').last();
 await toggle.waitFor();
 check(await toolbar.locator('.chat-settings').count()===2&&await toolbar.locator('.interaction-trigger').count()===0,'toolbar retained a title or extra controls');
 check(await page.evaluate(()=>{
  const bar=document.querySelector('.desktop-chat-toolbar');
  const top=bar.getBoundingClientRect();
  const scroller=document.querySelector('.chat-scroll');
  const style=getComputedStyle(bar);
  const hit=document.elementFromPoint(40,top.top+18);
  return Math.abs(scroller.getBoundingClientRect().top-top.top)<1
   && style.pointerEvents==='none'
   && style.boxShadow==='none'
   && (style.backgroundColor==='rgba(0, 0, 0, 0)' || style.backgroundColor==='transparent')
   && scroller.contains(hit);
 }),'the transcript must extend beneath the transparent top bar and receive pointer input');
 await settings.click();
 await page.waitForFunction(()=>window.fixtureCalls.includes('OpenSettings'));
 await toggle.click();
 await divider.waitFor();
 const box=await divider.boundingBox(),x=box.x+box.width/2,y=box.y+box.height/2;
 const opacity=()=>divider.evaluate(node=>getComputedStyle(node,'::after').opacity);
 const width=()=>page.locator('.desktop-chat-pane').evaluate(node=>node.getBoundingClientRect().width);
 const before=await width();
 check(await opacity()==='0','idle divider is visible');
 await page.mouse.move(x,y);
 check(await opacity()==='1','hover hint missing');
 await page.mouse.down();
 await page.mouse.move(x-140,y+80,{steps:8});
 check(await divider.getAttribute('data-dragging')==='true'&&await opacity()==='1','captured drag lost hint');
 check(await width()<before-100,'dragging left did not shrink chat');
 await page.mouse.move(x+120,y+80,{steps:8});
 check(await width()>before+90,'dragging right did not grow chat');
 await page.mouse.up();
 await page.mouse.move(70,65);
 check(await opacity()==='0','drag left a visible divider');
 await toggle.focus();
 for(let i=0;i<100&&!await divider.evaluate(node=>document.activeElement===node);i++)await page.keyboard.press('Tab');
 check(await divider.evaluate(node=>document.activeElement===node)&&await opacity()==='1','keyboard focus did not show hint');
 await divider.press('Home');const smallest=await width();
 await divider.press('End');check(await width()>smallest+100,'Home/End did not adjust both ways');
 await divider.press('ArrowLeft');check(await width()>smallest,'ArrowLeft did not preserve usable widths');
 await toggle.click();
 await pane.waitFor({state:'hidden'});

 await dock.setViewportSize({width:634,height:360});
 await dock.goto(base+'/index.html?surface=windows-tasks');
 const reader=dock.locator('.windows-task-prompt'),pills=dock.locator('.task-pill');
 await pills.nth(19).waitFor();
 const center=async index=>{
  const box=await pills.nth(index).boundingBox();
  return [box.x+box.width/2,box.y+box.height/2];
 };
 const read=async index=>{
  await dock.mouse.move(...await center(index));
  await dock.waitForFunction(text=>document.querySelector('.windows-task-prompt')?.textContent===text,tasks[index].prompt);
 };
 const click=async index=>{await dock.mouse.move(...await center(index));await dock.mouse.down();await dock.mouse.up();};
 const heading=index=>pane.getByRole('heading',{name:tasks[index].title,exact:true});
 await read(9);
 await reader.hover();
 await dock.mouse.wheel(0,12000);
 await dock.waitForFunction(()=>document.querySelector('.windows-task-prompt')?.scrollTop>0);
 check(await reader.evaluate(el=>el.scrollTop>0&&el.scrollWidth<=el.clientWidth),'long prompt does not fit or scroll');
 await click(9);await heading(9).waitFor();
 await click(9);await pane.waitFor({state:'hidden'});
 await click(9);await heading(9).waitFor();
 await click(10);await heading(10).waitFor();
 await click(10);await pane.waitFor({state:'hidden'});
 check(actions.join(',')==='fixture-9,fixture-9,fixture-9,fixture-10,fixture-10','stack click selected wrong original ID');
 layout=layouts[1];
 await dock.evaluate(()=>window.dispatchEvent(new Event('tasks-changed')));
 await dock.waitForFunction(()=>document.querySelector('.windows-task-dock ol')?.offsetLeft===386);
 await read(9);await read(10);
 check(await reader.evaluate(el=>{
  const box=el.getBoundingClientRect();
  return box.left>=0&&box.top>=0&&box.right<=innerWidth&&box.bottom<=innerHeight&&box.right<386;
 }),'edge reader overflowed or overlapped pills');
 await dock.screenshot({path:out+'/windows-capsule-reader.png'});

 await page.setViewportSize({width:420,height:700});
 await present('worker:fixture-9');await heading(9).waitFor();
 await page.locator('.desktop-chat-pane').waitFor({state:'hidden'});
 check(!await divider.count(),'compact view retained splitter');
 await present('toggle-worker:fixture-9');await pane.waitFor({state:'hidden'});
 await page.locator('.desktop-chat-pane').waitFor();
 await page.screenshot({path:out+'/desktop-chat-shell.png'});
 check(!errors.length,errors.join('\n'));
 await dock.close();
 return {toolbarHitThrough:true,bidirectionalDrag:true,focusHint:true,exactPrompt:true,longPromptScroll:true,bothStackDirections:true,actions,compactReturn:true};
}
