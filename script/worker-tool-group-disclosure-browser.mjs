// Playwright UI regression for Worker tool-group auto-disclosure:
// per-group running auto-expand, settled (completed/failed/cancelled) auto-collapse,
// concurrent tool stability, manual toggle preservation across same-status streaming,
// nested details, successive command runs, incremental updates, no flicker, and scroll anchor stability.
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

 const groupCRunning=[
  reply('t2-pC','turn-2','阶段 C：测试手动折叠后同状态流式更新不抢操作。'),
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
  reply('t2-pD','turn-2','阶段 D：验证整组失败自动折叠。'),
  tool('d-r1','turn-2','read','package.json','{}','inProgress'),
  tool('d-e1','turn-2','execute','npm run build','building','inProgress'),
 ];
 const groupDFailed=[
  groupDRunning[0],
  tool('d-r1','turn-2','read','package.json','{}','completed'),
  tool('d-e1','turn-2','execute','npm run build','build error','failed'),
 ];

 const groupERunning=[
  reply('t2-pE','turn-2','阶段 E：验证整组取消自动折叠。'),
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
  reply('t2-pG','turn-2','阶段 G：验证上方长工具组自动折叠时不产生滚动跳动。'),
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
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBRunning]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBPartial]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCRunning]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCStreaming]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDRunning]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed,...groupERunning]},
  {status:'running',active:'turn-2',items:[...turn1,...baseTurn2,...groupBDone,...groupCFailed,...groupDFailed,...groupECancelled]},
  {status:'running',active:'turn-2',items:[...throughE,...commands(1,false)]},
  ...[2,3,4,5,6].flatMap(count=>[true,false].map(running=>({
   status:'running',active:'turn-2',items:[...throughE,...commands(count,running)],
  }))),
  {status:'running',active:'turn-2',items:[...throughF,...tallGroupRunning,belowAnchor]},
  {status:'running',active:'turn-2',items:[...throughF,...tallGroupDone,belowAnchor]},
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

 // Stage 0: completed group A is folded; concurrent running group B auto-expands on first render.
 await turn2El.locator('[data-worker-message="b-o1"]').waitFor({state:'visible'});
 check(await triggerAt(0).getAttribute('aria-expanded')==='false','completed group A should default collapsed');
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','running mixed group B did not auto-expand');

 // Track aria-expanded mutations on group B to prove zero flicker during streaming & single collapse on completion.
 await triggerAt(1).evaluate(btn=>{
  window.__groupBMutations=[];
  const obs=new MutationObserver(records=>{
   for(const r of records)if(r.attributeName==='aria-expanded')window.__groupBMutations.push(btn.getAttribute('aria-expanded'));
  });
  obs.observe(btn,{attributes:true,attributeFilter:['aria-expanded']});
 });

 // Manually expand completed group A and verify same-status updates preserve it.
 await triggerAt(0).click();
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','manual expand of completed group A failed');
 await turn2El.locator('[data-worker-message="a-r1"]').waitFor({state:'visible'});

 // Stage 1: b-e1 completes while b-o1 is still inProgress -> group B must NOT collapse early.
 await setStage(1);
 await page.waitForFunction(()=>document.querySelectorAll('.worker-turn')[1]?.querySelectorAll('.worker-tool-group')[1]?.querySelector('.worker-group-label')?.textContent?.includes('已读取文件并运行了命令'));
 check(await triggerAt(1).getAttribute('aria-expanded')==='true','concurrent group B collapsed prematurely while b-o1 was running');
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','streaming update hijacked manually expanded group A');
 check((await page.evaluate(()=>window.__groupBMutations)).length===0,'group B flickered during same-status streaming');

 // Stage 2: b-o1 completes -> whole group B settles and auto-collapses once, label becomes "已读取文件、运行命令并调用工具".
 await setStage(2);
 await groupAt(1).locator('.worker-group-label').getByText('已读取文件、运行命令并调用工具',{exact:true}).waitFor();
 await expectExpanded(triggerAt(1),'false','completed group B did not auto-collapse');
 check(!await turn2El.locator('[data-worker-message="b-o1"]').isVisible(),'collapsed group B rows remained visible');
 check(await triggerAt(0).getAttribute('aria-expanded')==='true','group B completion hijacked manually expanded group A');
 check(JSON.stringify(await page.evaluate(()=>window.__groupBMutations))===JSON.stringify(['false']),
  'unexpected group B transitions: '+JSON.stringify(await page.evaluate(()=>window.__groupBMutations)));

 // Stage 3 -> 4 -> 5: manual collapse during running survives same-status streaming updates and failure.
 await setStage(3);
 await groupAt(2).waitFor();
 await expectExpanded(triggerAt(2),'true','running group C did not auto-expand');
 await triggerAt(2).click();
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','manual collapse of running group C failed');
 await setStage(4);
 await page.waitForFunction(()=>document.querySelectorAll('.worker-turn')[1]?.querySelectorAll('.worker-tool-group')[2]?.querySelector('.worker-group-label')?.textContent?.includes('已读取文件'));
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','same-status streaming update hijacked manually collapsed group C');
 await setStage(5);
 await groupAt(2).locator('.worker-group-label').getByText('已读取文件、运行命令并调用工具',{exact:true}).waitFor();
 check(await triggerAt(2).getAttribute('aria-expanded')==='false','failed group C unexpectedly reopened');

 // Stage 6 -> 7: untouched running group D auto-expands, then auto-collapses when whole group fails.
 await setStage(6);
 await groupAt(3).waitFor();
 await expectExpanded(triggerAt(3),'true','running group D did not auto-expand');
 await setStage(7);
 await groupAt(3).locator('.worker-group-label').getByText('已读取文件并运行了命令',{exact:true}).waitFor();
 await expectExpanded(triggerAt(3),'false','failed group D did not auto-collapse');

 // Stage 8 -> 9: untouched running group E auto-expands, then auto-collapses when cancelled.
 await setStage(8);
 await groupAt(4).waitFor();
 await expectExpanded(triggerAt(4),'true','running group E did not auto-expand');
 await setStage(9);
 await groupAt(4).locator('.worker-group-label').getByText('已运行命令 · 工具',{exact:true}).waitFor();
 await expectExpanded(triggerAt(4),'false','cancelled group E did not auto-collapse');

 // The first command's detail survives promotion to a group, but never controls it.
 const detail=id=>turn2El.locator('[data-worker-message="f-e'+id+'"] > button');
 const advanceCommands=async(count,running,open)=>{
  const stage=11+(count-2)*2+Number(!running);
  await setStage(stage);
  await groupAt(5).locator('.worker-group-label').getByText(running?'正在运行命令':'已运行命令',{exact:true}).waitFor();
  const changed=await page.evaluate(n=>window.changedRows?.[n],stage);
  check(changed?.length===1&&changed[0]==='f-e'+count,'expected one changed command at '+stage+': '+JSON.stringify(changed));
  check(await triggerAt(5).getAttribute('aria-expanded')===String(open),'unexpected group state at stage '+stage);
 };
 await setStage(10);
 await detail(1).click();
 await advanceCommands(2,true,true);
 check(await detail(1).getAttribute('aria-expanded')==='true','first detail lost on append');
 await detail(2).click();
 await turn2El.locator('[data-worker-message="f-e2"] .worker-command-original').waitFor({state:'visible'});
 await advanceCommands(2,false,false);
 check(!await detail(2).isVisible(),'open detail kept completed group visible');

 // Inspect and close a child before completion, including a non-first row.
 await advanceCommands(3,true,true);
 for(const id of [1,2,3]){
  if(await detail(id).getAttribute('aria-expanded')==='false')await detail(id).click();
  await detail(id).click();
  check(await detail(id).getAttribute('aria-expanded')==='false','detail did not close');
 }
 await advanceCommands(3,false,false);

 // Closed while running -> settled -> running. Open while settled -> running -> settled.
 await advanceCommands(4,true,true);
 await triggerAt(5).click();
 check(await triggerAt(5).getAttribute('aria-expanded')==='false','manual collapse failed');
 await advanceCommands(4,false,false);
 await advanceCommands(5,true,true);
 await triggerAt(5).click();
 await triggerAt(5).click();
 check(await triggerAt(5).getAttribute('aria-expanded')==='true','manual reopen during execution failed');
 await advanceCommands(5,false,false);
 await triggerAt(5).click();
 check(await triggerAt(5).getAttribute('aria-expanded')==='true','manual expand failed');
 await advanceCommands(6,true,true);
 await advanceCommands(6,false,false);

 // Use fresh readers for the same transition so completed IDs never go live again.
 const scrollEl=page.locator('.worker-chat-scroll');
 const belowEl=turn2El.locator('[data-worker-message="t2-below-anchor"]');
 const painted=()=>page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
 const measure=()=>belowEl.evaluate(el=>{
  const scroller=document.querySelector('.worker-chat-scroll');
  const group=el.previousElementSibling;
  const top=scroller.getBoundingClientRect().top;
  return {text:el.getBoundingClientRect().top-top,bottom:group.getBoundingClientRect().bottom-top,
   following:scroller.hasAttribute('data-following'),gap:scroller.scrollHeight-scroller.clientHeight-scroller.scrollTop};
 });
 const scrollDeltas={},groupBottoms={};
 for(const [mode,offset] of [['partial',32],['above',-2],['following',null]]){
  await setStage(21);
  await page.reload();
  await belowEl.waitFor({state:'visible'});
  await expectExpanded(triggerAt(6),'true','running tall group did not expand');
  await painted();
  if(offset!==null){
   await scrollEl.hover();
   await page.mouse.wheel(0,-120);
   await page.waitForFunction(()=>!document.querySelector('.worker-chat-scroll')?.hasAttribute('data-following'));
   await belowEl.evaluate((el,y)=>{
    const scroller=document.querySelector('.worker-chat-scroll');
    scroller.scrollTop+=el.getBoundingClientRect().top-scroller.getBoundingClientRect().top-y;
   },offset);
   await painted();
  }
  const before=await measure();
  groupBottoms[mode]=before.bottom;
  if(offset!==null){
   check(!before.following&&Math.abs(before.text-offset)<=2,'reading position not established '+JSON.stringify(before));
   check(mode==='partial'?before.bottom>0&&before.bottom<32:before.bottom<=0,'wrong group visibility '+JSON.stringify(before));
  }else check(before.following&&Math.abs(before.gap)<=2,'not following before collapse');
  await setStage(22);
  await expectExpanded(triggerAt(6),'false','tall group did not collapse');
  await painted();
  const after=await measure();
  check(before.following===after.following,'collapse changed follow mode');
  scrollDeltas[mode]=offset===null?Math.abs(after.gap):Math.abs(after.text-before.text);
  check(scrollDeltas[mode]<=2,mode+' scroll jumped '+JSON.stringify({before,after}));
 }

 // A cancelled turn settles stale active rows. History remains manually controllable.
 await setStage(23);
 await turn2El.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 await expectExpanded(triggerAt(7),'false','cancelled turn did not collapse stale active tool group');

 await page.reload();
 await turn2El.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 // Leave tail follow through real input before clicking off-screen history.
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
 return {passed:true,groupBottoms,scrollDeltas,errors:errors.length};
}
