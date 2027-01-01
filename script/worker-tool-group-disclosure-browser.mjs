// Playwright regression for successful runs, live boundaries and manual disclosure.
// Run against script/input-menu-preview.mjs via Playwright.
async page=>{
 const base=new URL(page.url()).origin,errors=[];
 const check=(ok,message)=>{if(!ok)throw Error(message)};
 page.on('pageerror',error=>errors.push(error.message));

 const row=(id,turnKey,kind,text,extra={})=>({id:'row-'+id,historyId:id,turnKey,kind,text,status:'completed',artifacts:[],...extra});
 const reply=(id,turn,text,workerPhase='commentary',extra={})=>row(id,turn,'assistant',text,{workerPhase,...extra});
 const tool=(id,turn,kind,title,output,status='completed',extra={})=>row(id,turn,'tool',output,{
  status,
  workerTool:{kind,title,output},
  ...extra,
 });
 const cmd=(id,turn,command,output,status='completed')=>row(id,turn,'activity',output,{
  status,activity:{kind:'execute'},
  workerTool:{kind:'execute',title:command,command,exitCode:status==='completed'?0:status==='failed'?1:undefined},
 });
 const filler=Array.from({length:40},(_,i)=>`第 ${i+1} 段核对记录：用于验证上方工具组自动折叠时，当前阅读锚点保持稳定不发生滚动跳动。`).join('\n\n');

 const turn1=[
  row('h-in','turn-1','user','检查历史构建记录。'),
  reply('h-p1','turn-1','先读取配置并运行校验。'),
  tool('h-r1','turn-1','read','go.mod','module caelis-bot'),
  tool('h-e1','turn-1','execute','go test ./internal/bot','PASS'),
  reply('h-final','turn-1','历史任务已完成。','final_answer'),
 ];

 const groupA=[
  reply('t2-pA','turn-2','阶段 A：先读取入口并跑基础检查。'),
  tool('a-r1','turn-2','read','frontend/src/WorkerChat.tsx','WorkerChat'),
  tool('a-e1','turn-2','execute','npm run check','ok'),
 ];
 const groupBRunning=[
  reply('t2-pB','turn-2','阶段 B：并行读取文件、运行命令并调用工具。'),
  tool('b-r1','turn-2','read','frontend/src/WorkerTools.tsx','WorkerTools','completed'),
  tool('b-e1','turn-2','execute','node --test script/worker-output.test.mjs','running...','inProgress'),
  tool('b-o1','turn-2','other','mcp__verify_panel','checking...','inProgress',{activity:{kind:'tool',target:'mcp__verify_panel'}}),
 ];
 const groupBPartial=[
  ...groupBRunning.slice(0,2),
  tool('b-e1','turn-2','execute','node --test script/worker-output.test.mjs','pass 60','completed'),
  tool('b-o1','turn-2','other','mcp__verify_panel','still checking...','inProgress',{activity:{kind:'tool',target:'mcp__verify_panel'}}),
 ];
 const groupBDone=[
  ...groupBPartial.slice(0,3),
  tool('b-o1','turn-2','other','mcp__verify_panel','verified','completed',{activity:{kind:'tool',target:'mcp__verify_panel'}}),
 ];
 const groupBHiddenEvents=[
  ...groupBDone,
  reply('t2-b-blank','turn-2','   ','commentary',{status:'inProgress'}),
  row('t2-b-approval','turn-2','approvalNotice','approval',{status:'pending',interactionAfter:'b-o1'}),
 ];

 const groupCRunning=[
  reply('t2-pC','turn-2','阶段 C：测试手动折叠后同状态流式更新、完成及追加不被抢操作。'),
  tool('c-r1','turn-2','read','Makefile','check:','inProgress'),
  tool('c-e1','turn-2','execute','go test ./...','running 1','inProgress'),
 ];
 const groupCStreaming=[
  groupCRunning[0],
  tool('c-r1','turn-2','read','Makefile','check:','completed'),
  tool('c-e1','turn-2','execute','go test ./...','running 2... more output','inProgress'),
  tool('c-o1','turn-2','other','mcp__lint','linting','inProgress',{activity:{kind:'tool',target:'mcp__lint'}}),
 ];
 const groupCFailed=[
  groupCRunning[0],
  tool('c-r1','turn-2','read','Makefile','check:','completed'),
  tool('c-e1','turn-2','execute','go test ./...','FAIL','failed'),
  tool('c-o1','turn-2','other','mcp__lint','done','completed',{activity:{kind:'tool',target:'mcp__lint'}}),
 ];

 const groupDRunning=[
  reply('t2-pD','turn-2','阶段 D：验证失败命令保持独立显示。'),
  tool('d-r1','turn-2','read','package.json','{}','inProgress'),
  tool('d-e1','turn-2','execute','npm run build','building','inProgress'),
 ];
 const groupDFailed=[
  groupDRunning[0],
  tool('d-r1','turn-2','read','package.json','{}','completed'),
  tool('d-e1','turn-2','execute','npm run build','build error','failed'),
 ];

 const groupERunning=[
  reply('t2-pE','turn-2','阶段 E：验证工具取消但轮次未结束时保持展开，直到下一段正文出现才收起。'),
  tool('e-e1','turn-2','execute','sleep 30','waiting','inProgress'),
  tool('e-o1','turn-2','other','mcp__slow','waiting','inProgress',{activity:{kind:'tool',target:'mcp__slow'}}),
 ];
 const groupECancelled=[
  groupERunning[0],
  tool('e-e1','turn-2','execute','sleep 30','cancelled','cancelled'),
  tool('e-o1','turn-2','other','mcp__slow','cancelled','cancelled',{activity:{kind:'tool',target:'mcp__slow'}}),
 ];

 // The native turn stays active while adjacent commands settle and more arrive.
 const commands=(count,running)=>[
  reply('t2-pF','turn-2','阶段 F：连续追加命令。'),
  ...Array.from({length:count},(_,i)=>{
   const active=running&&i===count-1;
   return cmd('f-e'+(i+1),'turn-2','echo '+(i+1),active?'running':'done',active?'inProgress':'completed');
  }),
 ];

 const tallGroupRunning=[
  reply('t2-pG','turn-2','阶段 G：验证最后一项并入长工具组时不产生滚动跳动。'),
  ...Array.from({length:12},(_,i)=>tool(`g-r${i}`,'turn-2','read',`src/file-${i}.ts`,`content ${i}`,i===11?'inProgress':'completed')),
 ];
 const tallGroupDone=[
  tallGroupRunning[0],
  ...tallGroupRunning.slice(1).map(item=>({...item,status:'completed'})),
 ];
 const belowAnchor=reply('t2-below-anchor','turn-2',`下方正文锚点。\n\n${filler}`);

 const groupStaleRunning=[
  reply('t2-pH','turn-2','阶段 H：验证轮次取消时残留活跃项自动折叠。'),
  tool('h2-r1','turn-2','read','README.md','doc','completed'),
  tool('h2-o1','turn-2','other','mcp__stale','interrupted mid-flight','inProgress',{activity:{kind:'tool',target:'mcp__stale'}}),
 ];

 const baseTurn2=[row('t2-in','turn-2','user','执行完整工具组验证。'),...groupA];
 const throughE=[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed,...groupECancelled];
 const throughF=[...throughE,...commands(6,false)];
 const stageDefs=[
  // 0: B running
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBRunning]},
  // 1: B partial
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBPartial]},
  // 2: B all completed (thinking pause)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone]},
  // 3: B + blank assistant placeholder + hidden approval notice
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBHiddenEvents]},
  // 4: C starts after the completed B run
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCRunning]},
  // 5: C streaming (manual collapse stays closed)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCStreaming]},
  // 6: C failed (manual collapse stays closed)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed]},
  // 7: D running
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDRunning]},
  // 8: D failed (standalone, spinner off)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed]},
  // 9: E running after failure
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed,...groupERunning]},
  // 10: E cancelled (still open, spinner off)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed,...groupECancelled]},
  // 11: F single completed command -> E collapses
  {status:'running',active:'turn-2',items:[...throughE,...commands(1,false)]},
  // 12..21: F commands 2..6 (running, completed)
  ...[2,3,4,5,6].flatMap(count=>[true,false].map(running=>({
   status:'running',active:'turn-2',items:[...throughE,...commands(count,running)],
  }))),
  // 22: tall group running (no message after it yet)
  {status:'running',active:'turn-2',items:[...throughF,...tallGroupRunning]},
  // 23: final read joins the folded run before belowAnchor
  {status:'running',active:'turn-2',items:[...throughF,...tallGroupDone,belowAnchor]},
  // 24: cancelled turn settles stale active group H
  {status:'cancelled',active:undefined,items:[...throughF,...tallGroupDone,belowAnchor,...groupStaleRunning]},
 ];

 const stages=stageDefs.map((def,index)=>{
  const task={id:'fixture-tool-groups',title:'工具组状态展开验证',workspace:'',status:def.status,statusCurrent:true,createdAt:new Date().toISOString()};
  const turnStatuses={'turn-1':'completed',...(def.status==='cancelled'?{'turn-2':'cancelled'}:{})};
  const observation={task,items:def.items.filter(item=>item.turnKey==='turn-2'),revision:'stg-'+index,activeTurnKey:def.active,canContinue:def.status!=='running'};
  return {
   WorkerTasks:[task],
   WorkerTaskConversation:{status:def.status,history:{paged:true,items:def.items,turnStatuses,elapsedMs:{'turn-1':4200}},messages:def.items.filter(i=>i.kind==='user'||i.kind==='assistant').map(i=>({id:i.historyId,role:i.kind,text:i.text,artifacts:[]}))},
   WorkerTaskObservation:observation,
   WorkerTaskUpdates:{observation,rows:observation.items.map(r=>({id:r.id,revision:JSON.stringify(r)}))},
  };
 });

 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({
  contentType:'text/javascript',
  body:source.replace('switch(method){',`switch(method){
   case 'LanguagePreferences':return {preference:'zh-CN',locale:'zh-CN',revision:1};
   case 'WorkerTasks':return stages[Number(sessionStorage.getItem('tg-stage')||0)].WorkerTasks;
   case 'WorkerTaskHistory':case 'WorkerTaskConversation':case 'WorkerTaskObservation':{
    const key=method==='WorkerTaskHistory'?'WorkerTaskConversation':method;
    return stages[Number(sessionStorage.getItem('tg-stage')||0)][key];
   }
   case 'WorkerTaskUpdates':{
    const stage=Number(sessionStorage.getItem('tg-stage')||0);
    const {rows,observation}=stages[stage].WorkerTaskUpdates;
    const items=observation.items.filter((item,i)=>args[1]?.[item.id]!==rows[i].revision);
    if(items.length)(window.changedRows??={})[stage]=items.map(item=>item.historyId);
    return {rows,observation:{...observation,items}};
   }
   case 'UpdateWorkerTaskWindowTitle':return;`)+`\nconst stages=${JSON.stringify(stages)};`,
 }));

 const setStage=n=>page.evaluate(v=>sessionStorage.setItem('tg-stage',String(v)),n);
 await page.setViewportSize({width:1180,height:700});
 await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
 await setStage(0);
 await page.goto(base+'/?surface=worker-task&task=fixture-tool-groups&lang=zh-CN');

 const turn1El=page.locator('.worker-turn').nth(0);
 const turn2El=page.locator('.worker-turn').nth(1);
 const groupAt=index=>turn2El.locator('.worker-tool-group').nth(index);
 const triggerAt=index=>groupAt(index).locator(':scope > button');
 const expectExpanded=async(locator,expected,label)=>{
  await page.waitForFunction(([el,want])=>el.getAttribute('aria-expanded')===want,[await locator.elementHandle(),expected]);
  check(await locator.getAttribute('aria-expanded')===expected,label);
 };
 const spinnerCount=index=>triggerAt(index).locator('.worker-spinner').count();

 // A run contains only consecutive successful calls. Active and unsuccessful
 // calls keep their own status, and must not be hidden in a summary.
 const item=id=>turn2El.locator('[data-worker-message="'+id+'"]');
 const label=async(index,text,open,spinning=false)=>{
  await triggerAt(index).locator('.worker-group-label').getByText(text,{exact:true}).waitFor();
  await expectExpanded(triggerAt(index),String(open),text+' disclosure');
  check(await spinnerCount(index)===Number(spinning),text+' spinner');
 };
 const stage=async n=>{
  await setStage(n);
  await page.waitForFunction(n=>window.changedRows?.[n],n);
 };
 const standalone=async(id,spinning)=>{
  const row=item(id);
  await row.waitFor({state:'visible'});
  check(await row.evaluate(el=>el.parentElement.classList.contains('worker-turn-process-body')),id+' incorrectly grouped');
  await row.locator('.worker-spinner').waitFor({state:spinning?'visible':'detached'});
 };
 const watch=async button=>button.evaluate(btn=>{
  window.groupChanges=[];
  new MutationObserver(records=>window.groupChanges.push(...records.map(r=>r.oldValue)))
   .observe(btn,{attributes:true,attributeOldValue:true,attributeFilter:['aria-expanded']});
 });
 const stable=async button=>{
  check(await button.evaluate(btn=>btn.isConnected&&window.groupChanges.length===0),'disclosure flickered');
 };
 const pair='已运行 1 条命令 · 工具调用（1）';
 await label(0,pair,false);
 await standalone('b-r1',false);
 await standalone('b-e1',true);
 await label(1,'正在使用工具',true,true);
 await item('b-o1').waitFor();
 const activeB=await triggerAt(1).elementHandle();
 await watch(activeB);
 await triggerAt(0).click();
 await item('a-r1').waitFor();
 await stage(1);
 await label(1,pair,false);
 await label(2,'正在使用工具',true,true);
 await stable(activeB);
 await stage(2);
 const doneB='已运行 1 条命令 · 工具调用（2）';
 await label(1,doneB,false);
 await triggerAt(1).click();
 for(const id of ['b-r1','b-e1','b-o1'])await item(id).waitFor();
 const settledB=await triggerAt(1).elementHandle();
 await watch(settledB);
 await stage(3);
 const hidden=await page.evaluate(()=>window.changedRows[3]);
 check(hidden.includes('t2-b-blank')&&hidden.includes('t2-b-approval'),'missing hidden boundary updates');
 await label(1,doneB,true);
 await stage(4);
 await standalone('c-r1',true);
 await standalone('c-e1',true);
 const liveCommand=item('c-e1').locator(':scope > button');
 await liveCommand.click();
 await expectExpanded(liveCommand,'true','live command detail did not open');
 await liveCommand.click();
 await expectExpanded(liveCommand,'false','live command detail did not close');
 await stable(settledB);
 await label(0,pair,true);
 await label(1,doneB,true);

 // A manually collapsed live tool stays closed across completion and prose.
 await stage(5);
 await standalone('c-r1',false);
 await standalone('c-e1',true);
 await expectExpanded(liveCommand,'false','streaming reopened a closed command');
 await label(2,'正在使用工具',true,true);
 await triggerAt(2).click();
 await stage(6);
 await standalone('c-e1',false);
 await expectExpanded(liveCommand,'false','failure reopened a closed command');
 await label(2,'已调用工具',false);
 await stage(7);
 await standalone('d-r1',true);
 await standalone('d-e1',true);
 await label(2,'已调用工具',false);
 await stage(8);
 await standalone('d-r1',false);
 await standalone('d-e1',false);
 await stage(9);
 await standalone('e-e1',true);
 await label(3,'正在使用工具',true,true);
 await stage(10);
 await standalone('e-e1',false);
 await label(3,'工具',true);
 await stage(11);
 await label(3,'工具',false);

 // The first inspected command becomes the first member of a growing run.
 const detail=n=>item('f-e'+n).locator(':scope > button');
 await detail(1).click();
 await item('f-e1').locator('.worker-command-original').waitFor();
 let run;
 for(let count=2;count<=6;count++)for(const running of [true,false]){
  const n=12+(count-2)*2+Number(!running);
  await stage(n);
  const changed=await page.evaluate(n=>window.changedRows[n],n);
  check(changed.length===1&&changed[0]==='f-e'+count,'expected one changed command at '+n+': '+JSON.stringify(changed));
  if(running)await standalone('f-e'+count,true);
  const completed=count-Number(running);
  if(completed>1)await label(4,'已运行 '+completed+' 条命令',completed<4);
  if(count<=3)await expectExpanded(detail(1),'true','first detail lost on append');
  if(count===2&&!running){
   run=await triggerAt(4).elementHandle();
   await watch(run);
   await detail(2).click();
   await item('f-e2').locator('.worker-command-original').waitFor();
  }
  if(count===3)await expectExpanded(detail(2),'true','second detail lost on append');
  if(count===4&&running){
   await stable(run);
   await triggerAt(4).click();
   await expectExpanded(triggerAt(4),'false','manual collapse failed');
   await watch(run);
  }
 }
 await stable(run);
 // The last live row joins the tall run as prose arrives. Preserve the reading anchor.
 const scrollEl=page.locator('.worker-chat-scroll');
 const belowEl=turn2El.locator('[data-worker-message="t2-below-anchor"]');
 const painted=()=>page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
 const measureWithBelow=()=>belowEl.evaluate(el=>{
  const scroller=document.querySelector('.worker-chat-scroll');
  const group=el.previousElementSibling;
  const top=scroller.getBoundingClientRect().top;
  return {text:el.getBoundingClientRect().top-top,bottom:group.getBoundingClientRect().bottom-top,
   following:scroller.hasAttribute('data-following'),gap:scroller.scrollHeight-scroller.clientHeight-scroller.scrollTop};
 });
 const scrollDeltas={};
 for(const mode of ['following','non-following']){
  await setStage(22);
  await page.reload();
  await groupAt(5).waitFor();
  await label(5,'工具调用（11）',false);
  await standalone('g-r11',true);
  check(await triggerAt(4).getAttribute('aria-expanded')==='false','reloaded group F did not collapse behind t2-pG');
  await painted();
  if(mode==='non-following'){
   await scrollEl.hover();
   await page.mouse.wheel(0,-120);
   await page.waitForFunction(()=>!document.querySelector('.worker-chat-scroll')?.hasAttribute('data-following'));
   await painted();
  }
  const beforeTop=await scrollEl.evaluate(el=>el.scrollTop);
  await setStage(23);
  await belowEl.waitFor({state:'visible'});
  await label(5,'工具调用（12）',false);
  await painted();
  const after=await measureWithBelow();
  if(mode==='following'){
   check(after.following,'collapse changed follow mode');
   scrollDeltas[mode]=Math.abs(after.gap);
   check(scrollDeltas[mode]<=2,'following scroll jumped '+JSON.stringify(after));
  }else{
   check(!after.following,'collapse changed non-follow mode');
   scrollDeltas[mode]=Math.abs(await scrollEl.evaluate(el=>el.scrollTop)-beforeTop);
   check(scrollDeltas[mode]<=2,'reading position jumped '+JSON.stringify(after));
  }
 }

 // Turn cancellation collapses stale active group H and clears spinner.
 await setStage(24);
 await turn2El.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 await label(6,'工具',false);
 check(await spinnerCount(6)===0,'cancelled turn kept spinner active on stale group H');

 // Reload from history: all completed/cancelled/historic groups default collapsed, manual expand/collapse works.
 await page.reload();
 await turn2El.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 await scrollEl.hover();
 await page.mouse.wheel(0,-5000);
 await page.waitForFunction(()=>{
  const el=document.querySelector('.worker-chat-scroll');
  return !el.hasAttribute('data-following')&&el.scrollTop<1;
 });
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='false','historic turn 1 did not default collapsed');
 await turn1El.locator(':scope > .worker-turn-process > button').click();
 const historicGroup=turn1El.locator('.worker-tool-group > button').first();
 check(await historicGroup.getAttribute('aria-expanded')==='false','historic tool group did not default collapsed');
 await historicGroup.click();
 check(await historicGroup.getAttribute('aria-expanded')==='true','historic tool group did not manually expand');
 await turn1El.locator('[data-worker-message="h-r1"]').waitFor({state:'visible'});
 await historicGroup.click();
 check(await historicGroup.getAttribute('aria-expanded')==='false','historic tool group did not manually close');
 check(await triggerAt(0).getAttribute('aria-expanded')==='false','reopened group A did not default collapsed');
 check(await triggerAt(1).getAttribute('aria-expanded')==='false','reopened group B did not default collapsed');
 check(await triggerAt(6).getAttribute('aria-expanded')==='false','reopened cancelled group H did not default collapsed');

 check(!errors.length,'page errors: '+errors.join('; '));
 return {passed:true,scrollDeltas,errors:errors.length};
}
