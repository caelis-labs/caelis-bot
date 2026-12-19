// Playwright / CDP UI regression for Worker tool-group visible-boundary disclosure:
// current-turn tool groups stay open across tool completion, thinking pauses,
// status refreshes, empty placeholders, hidden events, and appended tools;
// they collapse only on a later standalone visible message or turn end.
// Manual expand/collapse always wins over status updates, and the spinner
// tracks genuine active execution.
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
  reply('t2-pD','turn-2','阶段 D：验证工具失败但轮次未结束时保持展开，直到下一段正文出现才收起。'),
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
  reply('t2-pG','turn-2','阶段 G：验证上方长工具组因正文出现自动折叠时不产生滚动跳动。'),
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
  // 4: C arrives -> B collapses once, C opens
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCRunning]},
  // 5: C streaming (manual collapse stays closed)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCStreaming]},
  // 6: C failed (manual collapse stays closed)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed]},
  // 7: D running
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDRunning]},
  // 8: D failed (still open, spinner off)
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed]},
  // 9: E running -> D collapses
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
  // 23: tall group completed + visible belowAnchor -> collapses tall group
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

 // Stage 0: group A (followed by t2-pB) defaults collapsed; running group B auto-expands with spinner.
 await turn2El.locator('[data-worker-message="b-o1"]').waitFor({state:'visible'});
 check(await triggerAt(0).getAttribute('aria-expanded')==='false','group A followed by visible prose should default collapsed');
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','running mixed group B did not auto-expand');
 check(await spinnerCount(1)===1,'running group B missing spinner');

 await triggerAt(1).evaluate(btn=>{
  window.__groupBMutations=[];
  const obs=new MutationObserver(records=>{
   for(const r of records)if(r.attributeName==='aria-expanded')window.__groupBMutations.push(btn.getAttribute('aria-expanded'));
  });
  obs.observe(btn,{attributes:true,attributeFilter:['aria-expanded']});
 });

 // Manually expand settled group A and verify updates never clobber it.
 await triggerAt(0).click();
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','manual expand of settled group A failed');
 await turn2El.locator('[data-worker-message="a-r1"]').waitFor({state:'visible'});

 // Stage 1: partial completion -> group B stays expanded with spinner, zero mutations.
 await setStage(1);
 await page.waitForFunction(()=>document.querySelectorAll('.worker-turn')[1]?.querySelectorAll('.worker-tool-group')[1]?.querySelector('.worker-group-label')?.textContent?.includes('已读取文件并运行了命令'));
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','group B collapsed while b-o1 was running');
 check(await spinnerCount(1)===1,'group B lost spinner while b-o1 was running');
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','streaming update hijacked manually expanded group A');
 check((await page.evaluate(()=>window.__groupBMutations)).length===0,'group B flickered during partial completion');

 // Stage 2: all tools completed while model thinks -> group B STAYS OPEN, spinner turns OFF, zero mutations.
 await setStage(2);
 await groupAt(1).locator('.worker-group-label').getByText('已读取文件、运行命令并调用工具',{exact:true}).waitFor();
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','completed group B collapsed prematurely without visible message boundary');
 check(await spinnerCount(1)===0,'completed group B still showed running spinner');
 check(await turn2El.locator('[data-worker-message="b-o1"]').isVisible(),'completed group B rows disappeared before visible message');
 check((await page.evaluate(()=>window.__groupBMutations)).length===0,'group B toggled when tools finished');

 // Stage 3: blank assistant placeholder & hidden approvalNotice do NOT collapse group B.
 await setStage(3);
 await page.waitForFunction(()=>Boolean(window.changedRows?.[3]?.includes('t2-b-blank')));
 await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','empty placeholder or hidden approval collapsed group B');
 check((await page.evaluate(()=>window.__groupBMutations)).length===0,'group B toggled on empty placeholder or hidden approval');

 // Stage 4: visible assistant message t2-pC arrives -> group B auto-collapses once, group C opens.
 await setStage(4);
 await groupAt(2).waitFor();
 await expectExpanded(triggerAt(1),'false','visible message t2-pC did not collapse group B');
 await expectExpanded(triggerAt(2),'true','running group C did not auto-expand');
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','t2-pC hijacked manually expanded group A');
 check(JSON.stringify(await page.evaluate(()=>window.__groupBMutations))===JSON.stringify(['false']),
  'unexpected group B transitions: '+JSON.stringify(await page.evaluate(()=>window.__groupBMutations)));

 // Stage 4 -> 5 -> 6: manual collapse on C survives streaming updates and failure.
 await triggerAt(2).click();
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','manual collapse of running group C failed');
 await setStage(5);
 await page.waitForFunction(()=>document.querySelectorAll('.worker-turn')[1]?.querySelectorAll('.worker-tool-group')[2]?.querySelector('.worker-group-label')?.textContent?.includes('已读取文件'));
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','streaming update hijacked manually collapsed group C');
 await setStage(6);
 await groupAt(2).locator('.worker-group-label').getByText('已读取文件、运行命令并调用工具',{exact:true}).waitFor();
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','failed group C unexpectedly reopened');

 // Stage 7 -> 8 -> 9: untouched group D stays open after failure (spinner off), then collapses on t2-pE.
 await setStage(7);
 await groupAt(3).waitFor();
 await expectExpanded(triggerAt(3),'true','running group D did not auto-expand');
 check(await spinnerCount(3)===1,'running group D missing spinner');
 await setStage(8);
 await groupAt(3).locator('.worker-group-label').getByText('已读取文件并运行了命令',{exact:true}).waitFor();
 check(await triggerAt(3).getAttribute('aria-expanded')==='true','failed group D collapsed prematurely before visible message');
 check(await spinnerCount(3)===0,'failed group D still showed spinner');
 await setStage(9);
 await groupAt(4).waitFor();
 await expectExpanded(triggerAt(3),'false','visible message t2-pE did not collapse group D');
 await expectExpanded(triggerAt(4),'true','running group E did not auto-expand');

 // Stage 10 -> 11: untouched group E stays open after cancel (spinner off), then collapses on t2-pF.
 await setStage(10);
 await groupAt(4).locator('.worker-group-label').getByText('已运行命令 · 工具',{exact:true}).waitFor();
 check(await triggerAt(4).getAttribute('aria-expanded')==='true','cancelled group E collapsed prematurely before visible message');
 check(await spinnerCount(4)===0,'cancelled group E still showed spinner');

 // Stage 11 -> 17: continuous command append (running -> idle -> running -> idle) stays open with 0 mutations.
 const detail=id=>turn2El.locator('[data-worker-message="f-e'+id+'"] > button');
 const advanceCommands=async(count,running,open)=>{
  const stage=12+(count-2)*2+Number(!running);
  await setStage(stage);
  await groupAt(5).locator('.worker-group-label').getByText(running?'正在运行命令':'已运行命令',{exact:true}).waitFor();
  const changed=await page.evaluate(n=>window.changedRows?.[n],stage);
  check(changed?.length===1&&changed[0]==='f-e'+count,'expected one changed command at '+stage+': '+JSON.stringify(changed));
  check(await triggerAt(5).getAttribute('aria-expanded')===String(open),'unexpected group F state at stage '+stage);
  check(await spinnerCount(5)===(running?1:0),'unexpected group F spinner at stage '+stage);
 };
 await setStage(11);
 await expectExpanded(triggerAt(4),'false','visible message t2-pF did not collapse group E');
 await detail(1).click();
 await advanceCommands(2,true,true);
 check(await detail(1).getAttribute('aria-expanded')==='true','first detail lost on append');
 await triggerAt(5).evaluate(btn=>{
  window.__groupFMutations=[];
  const obs=new MutationObserver(records=>{
   for(const r of records)if(r.attributeName==='aria-expanded')window.__groupFMutations.push(btn.getAttribute('aria-expanded'));
  });
  obs.observe(btn,{attributes:true,attributeFilter:['aria-expanded']});
 });
 await detail(2).click();
 await turn2El.locator('[data-worker-message="f-e2"] .worker-command-original').waitFor({state:'visible'});
 await advanceCommands(2,false,true);
 await advanceCommands(3,true,true);
 await advanceCommands(3,false,true);
 check((await page.evaluate(()=>window.__groupFMutations)).length===0,'group F flickered across idle/append transitions');

 // Manual collapse on group F survives idle -> append(5) -> running -> idle -> append(6).
 await advanceCommands(4,true,true);
 await triggerAt(5).click();
 check(await triggerAt(5).getAttribute('aria-expanded')==='false','manual collapse on group F failed');
 await advanceCommands(4,false,false);
 await advanceCommands(5,true,false);
 await advanceCommands(5,false,false);
 await advanceCommands(6,true,false);
 await advanceCommands(6,false,false);

 // Tall group G stays open while running, then auto-collapses when visible belowAnchor arrives without jumping scroll.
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
  await groupAt(6).waitFor();
  await expectExpanded(triggerAt(6),'true','running tall group G did not expand');
  check(await triggerAt(5).getAttribute('aria-expanded')==='false','reloaded group F did not collapse behind t2-pG');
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
  await expectExpanded(triggerAt(6),'false','visible belowAnchor did not collapse tall group G');
  await painted();
  const after=await measureWithBelow();
  if(mode==='following'){
   check(after.following,'collapse changed follow mode');
   scrollDeltas[mode]=Math.abs(after.gap);
   check(scrollDeltas[mode]<=2,'following scroll jumped '+JSON.stringify(after));
  }else{
   check(!after.following,'collapse changed non-follow mode');
   scrollDeltas[mode]=Math.abs(await scrollEl.evaluate(el=>el.scrollTop)-beforeTop);
  }
 }

 // Turn cancellation collapses stale active group H and clears spinner.
 await setStage(24);
 await turn2El.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 await expectExpanded(triggerAt(7),'false','cancelled turn did not collapse stale active tool group');
 check(await spinnerCount(7)===0,'cancelled turn kept spinner active on stale group H');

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
 check(await triggerAt(7).getAttribute('aria-expanded')==='false','reopened cancelled group H did not default collapsed');

 check(!errors.length,'page errors: '+errors.join('; '));
 return {passed:true,scrollDeltas,errors:errors.length};
}
