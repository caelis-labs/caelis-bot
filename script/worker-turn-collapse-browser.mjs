// UI regression for issue #386: Worker turn collapse on completion,
// deduplicated tool action summaries without counts, reading position
// preservation, and failed/cancelled terminal status & reason display.
// Run against script/input-menu-preview.mjs via Playwright.
async page=>{
 const base=new URL(page.url()).origin,out='output/playwright/worker-turn-collapse-386',errors=[];
 const check=(value,message)=>{if(!value)throw Error(message)};
 page.on('pageerror',error=>errors.push(error.message));

 // Small valid 1x1 PNG data URL for synthetic preview image rendering.
 const pngBase64='iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAE0lEQVR4nGP4z8DAwMDAxEAFAACpAwH8u6V7AAAAAElFTkSuQmCC';

 const row=(id,turnKey,kind,text,extra={})=>({id,historyId:id,turnKey,kind,text,status:'completed',artifacts:[],...extra});
 const reply=(id,turn,text,workerPhase,extra={})=>row(id,turn,'assistant',text,{workerPhase,...extra});
 const tool=(id,turn,kind,title,text,status='completed',activity)=>row(id,turn,'tool',text,{
  status,
  activity:activity??null,
  workerTool:{kind,title,output:text},
 });

 const t1Attachment={id:'task-file:fixture-386:summary',name:'release-notes.md'};
 const t1Image={id:'task-file:fixture-386:preview',name:'result-preview.png'};

 const t2Attachment={id:'task-file:fixture-386:audit',name:'audit-report.md'};
 const t2Image={id:'task-file:fixture-386:diffshot',name:'after-change.png'};

 // Add enough content in Turn 1 & Turn 1b so the viewport is genuinely scrollable
 // when verifying reading position preservation on an earlier turn.
 const longPath='/synthetic/workspace/reports/'+('long-report-segment-'.repeat(9))+'final.txt';
 const fillerParagraphs=Array.from({length:8},(_,i)=>`核对记录段落 ${i+1}：保留完整的历史最终回复，不因后续轮次自动折叠而跳动阅读位置。`).join('\n\n');

 const turn1=[
  row('t1-input','turn-1','user',`整理第一阶段变更，核对路径：${longPath}\n\n${fillerParagraphs}`),
  reply('t1-progress-1','turn-1','先读取配置文件并调整版本说明。','commentary'),
  tool('t1-read-1','turn-1','read','go.mod','module github.com/caelis-labs/caelis-bot'),
  tool('t1-read-2','turn-1','read','package.json','{"name":"@caelis/bot"}'),
  tool('t1-edit-1','turn-1','edit','CHANGELOG.md','Updated changelog entries'),
  reply('t1-progress-2','turn-1','配置已更新，正在运行检查脚本。','commentary'),
  tool('t1-exec-1','turn-1','execute','npm run check:i18n','i18n: 7 bilingual catalogs verified'),
  reply('t1-final','turn-1',`第一阶段已完成，详见 [发布说明](https://example.com/release-notes)。\n\n${fillerParagraphs}`,'final_answer',{
   artifacts:[t1Attachment,t1Image],
  }),
 ];

 const turn2Live=[
  row('t2-input','turn-2','user','核对日报。'),
  reply('t2-progress-1','turn-2','先阅读 WorkerChat 与 WorkerTools，再运行基线测试。','commentary'),
  tool('t2-read-1','turn-2','read','frontend/src/WorkerChat.tsx','export function WorkerChat...'),
  tool('t2-read-2','turn-2','read','frontend/src/WorkerTools.tsx','export function WorkerTools...'),
  tool('t2-exec-1','turn-2','execute','node --test script/worker-output.test.mjs','pass 39'),
  reply('t2-progress-2','turn-2','已确认现有结构，开始修改展示组件与样式。','commentary'),
  tool('t2-edit-1','turn-2','edit','frontend/src/WorkerChat.tsx','Updated WorkerTimeline'),
  tool('t2-edit-2','turn-2','edit','frontend/src/styles/worker-workbench.css','Added .worker-turn-process styles'),
  reply('t2-progress-3','turn-2','正在调用额外校验工具确认结果。','commentary'),
  tool('t2-unknown-1','turn-2','other','mcp__custom_verifier','Checking output...','inProgress',{kind:'tool',target:'mcp__custom_verifier'}),
 ];

 const turn2LiveRefresh=[
  ...turn2Live.slice(0,-1),
  tool('t2-unknown-1','turn-2','other','mcp__custom_verifier','Verifier passed','completed',{kind:'tool',target:'mcp__custom_verifier'}),
  reply('t2-progress-4','turn-2','校验通过，正在整理最终回复与附件。','commentary'),
  reply('t2-final','turn-2','正在生成最终文档…','final_answer',{status:'inProgress'}),
 ];

 const turn2Final=reply('t2-final','turn-2','已完成 Turn 自动折叠与工具动作摘要改造，详情见 [核对报告](https://example.com/audit)。','final_answer',{
  artifacts:[t2Attachment,t2Image],
 });

 const taskMain={id:'fixture-386',title:'Worker Turn 折叠回归夹具',workspace:'',status:'running',createdAt:new Date().toISOString()};
 const taskFailed={
  id:'fixture-386-failed',
  title:'Worker 失败无最终回复夹具',
  workspace:'',
  status:'failed',
  failure:{source:'codex',execution:'exec-fail',code:'rateLimitExceeded',reason:'The native model request reached a rate limit.',retryable:true,willRetry:false,retryExhausted:true},
  createdAt:new Date().toISOString(),
 };
 const taskCancelled={
  id:'fixture-386-cancelled',
  title:'Worker 取消无最终回复夹具',
  workspace:'',
  status:'cancelled',
  createdAt:new Date().toISOString(),
 };

 const failedItems=[
  row('f-input','turn-f','user','执行全量构建并上传产物。'),
  reply('f-progress','turn-f','正在检查依赖并运行构建脚本。','commentary'),
  tool('f-read','turn-f','read','Makefile','build: ./script/build.sh'),
  tool('f-exec','turn-f','execute','./script/build.sh','exit status 1','failed'),
 ];

 const cancelledItems=[
  row('x-input','turn-x','user','扫描整个仓库并生成依赖图。'),
  tool('x-exec','turn-x','execute','find . -type f','interrupted by user','cancelled'),
  reply('x-progress','turn-x','已开始遍历合成文件。',undefined),
 ];

 const conversation=(status,items,elapsedMs,failure)=>({
  status,
  failure:failure??null,
  history:{items,elapsedMs},
  messages:items.filter(i=>i.kind==='user'||i.kind==='assistant').map(i=>({id:i.id,role:i.kind,text:i.text,artifacts:i.artifacts,links:i.links})),
 });

 const copyLayoutItems=[
  row('copy-short','copy-1','user','Check the report.'),
  row('copy-spare','copy-2','user',`${'Check the sample report and record the result. '.repeat(4)}\n\nDone.`),
  row('copy-full','copy-3','user','Check the complete sample report before sharing.'),
  row('copy-folded','copy-4','user',`${longPath}\n\n${fillerParagraphs}\n\nEnd of report.`),
 ];
 const reviewFinal='**Completed result**\n\n[artifact](https://example.invalid/result)';
 const reviewInput='追问原文\n/synthetic/review/input';
 const reviewItems=[
  row('review-first','mix','user','First prompt'),
  reply('review-commentary','mix','Progress with an explicit phase','commentary'),
  reply('review-final','mix',reviewFinal),
  row('review-old','stopped','user','Original interrupted prompt'),
  reply('review-tail','stopped','Partial text from interrupted Codex turn'),
  row('review-unknown','unknown','user','Older history without turn status'),
  reply('review-untyped','unknown','Untyped text with incomplete history metadata'),
  row('review-partial','partial','user','Check the sample'),
  reply('review-only','partial','Only available output','commentary'),
  row('review-run','run','user','Original request'),
  reply('review-progress','run','Working','commentary'),
  row('review-steer','run','user',reviewInput),
  reply('review-stream','run','Streaming only','final_answer',{status:'inProgress'}),
 ];
 const mainStages=[0,1,2,3,4].map(stage=>{
  const finished=stage===2||stage===3;
  const current={...taskMain,status:finished?'completed':'running'};
  const items=[
   [...turn1,...turn2Live], [...turn1,...turn2LiveRefresh], [...turn1,...turn2LiveRefresh.slice(0,-1),turn2Final],
   copyLayoutItems, reviewItems,
  ][stage];
  const elapsed=finished?{'turn-1':63212,'turn-2':14500}:{'turn-1':63212};
  const observation={
   task:current,
   items:stage>=3?items:stage===2?[turn2LiveRefresh.at(-2),turn2Final]:stage===1?turn2LiveRefresh:turn2Live,
   revision:'stage-'+stage,
   activeTurnKey:finished?undefined:stage===4?'run':'turn-2',
   canContinue:finished,
  };
  const history=conversation(current.status,items,elapsed);
  if(stage===4)history.history.turnStatuses={mix:'completed',stopped:'interrupted',partial:'completed'};
  return {
   WorkerTaskConversation:history,
   WorkerTaskObservation:observation,
   WorkerTaskUpdates:{observation,rows:observation.items.map(r=>({id:r.id,revision:stage+':'+r.id}))},
  };
 });

 const failedFixture={
  WorkerTaskConversation:conversation('failed',failedItems,{'turn-f':8400},taskFailed.failure),
  WorkerTaskObservation:{task:taskFailed,items:failedItems,revision:'failed-0',canContinue:true},
  WorkerTaskUpdates:{observation:{task:taskFailed,items:failedItems,revision:'failed-0',canContinue:true},rows:failedItems.map(r=>({id:r.id,revision:r.id}))},
 };

 const cancelledFixture={
  WorkerTaskConversation:conversation('cancelled',cancelledItems,{'turn-x':5100}),
  WorkerTaskObservation:{task:taskCancelled,items:cancelledItems,revision:'cancelled-0',canContinue:true},
  WorkerTaskUpdates:{observation:{task:taskCancelled,items:cancelledItems,revision:'cancelled-0',canContinue:true},rows:cancelledItems.map(r=>({id:r.id,revision:r.id}))},
 };

 let stage=0;
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,r])=>[r.path,name.split('.').at(-1)]));
 const fixturesPayload={main:mainStages,failed:failedFixture,cancelled:cancelledFixture,tasks:[taskMain,taskFailed,taskCancelled],pngBase64};

 // Reopening the workbench must not destroy in-flight web fixture calls.
 const runtime=await page.context().newPage();
 await runtime.addScriptTag({content:source.replace('export const Call=','window.fixtureCall=')});
 await page.bringToFront();
 await page.addInitScript(()=>Object.defineProperty(navigator,'clipboard',{
  value:{writeText:async text=>{window.fixtureCopied=text}},
 }));
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({
  contentType:'text/javascript',
  body:source.replace('switch(method){',`switch(method){
   case 'WorkerTasks':{
    const f=${JSON.stringify(fixturesPayload)};
    const st=Number(sessionStorage.getItem('fixture-386-stage')||0);
    return [f.main[st].WorkerTaskObservation.task,f.failed.WorkerTaskObservation.task,f.cancelled.WorkerTaskObservation.task];
   }
   case 'WorkerTaskHistory':case 'WorkerTaskConversation':case 'WorkerTaskObservation':case 'WorkerTaskUpdates':{
    const f=${JSON.stringify(fixturesPayload)};
    const id=args[0];
    const key=method==='WorkerTaskHistory'?'WorkerTaskConversation':method;
    if(id==='fixture-386-failed')return f.failed[key];
    if(id==='fixture-386-cancelled')return f.cancelled[key];
    return f.main[Number(sessionStorage.getItem('fixture-386-stage')||0)][key];
   }
   case 'MediaImage':return 'data:image/png;base64,${pngBase64}';
   case 'UpdateWorkerTaskWindowTitle':return;`),
 }));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-386',capabilities:{web:true},fixture:true}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  const method=names[path]==='WorkerTaskHistory'?'WorkerTaskConversation':names[path];
  const args=route.request().postDataJSON()?.args??[];
  if(method==='MediaImage')return route.fulfill({json:{value:`data:image/png;base64,${pngBase64}`}});
  if(method==='WorkerTasks'){
   return route.fulfill({json:{value:[mainStages[stage].WorkerTaskObservation.task,taskFailed,taskCancelled]}});
  }
  if(['WorkerTaskConversation','WorkerTaskObservation','WorkerTaskUpdates'].includes(method)){
   const id=args[0];
   const target=id==='fixture-386-failed'?failedFixture:id==='fixture-386-cancelled'?cancelledFixture:mainStages[stage];
   return route.fulfill({json:{value:target[method]}});
  }
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await runtime.evaluate(({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });

 const setStage=async next=>{
  stage=next;
  await page.evaluate(v=>sessionStorage.setItem('fixture-386-stage',v),String(next));
 };

 await page.setViewportSize({width:1240,height:860});
 await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
 await setStage(0);
 await page.goto(base+'/?surface=worker-task&task=fixture-386&lang=zh-CN');

 const turn1El=page.locator('.worker-turn').nth(0);
 const turn2El=page.locator('.worker-turn').nth(1);
 const scrollEl=page.locator('.worker-chat-scroll');
 const readHistory=async()=>{
  // Programmatic scrolling (including locator.hover) is corrected while following.
  await scrollEl.hover();
  await page.mouse.wheel(0,-5000);
  await page.waitForFunction(()=>{
   const el=document.querySelector('.worker-chat-scroll');
   return !el.hasAttribute('data-following')&&el.scrollTop<1;
  });
 };

 // The active process is visible alongside completed, folded history.
 await turn2El.locator('[data-worker-message="t2-input"]').waitFor();
 await page.mouse.move(0,0);
 await page.screenshot({path:`${out}/00-running-compare-dark.png`});
 check(await turn2El.locator('.worker-turn-process-body [data-worker-message="t2-progress-3"]').isVisible(),
  'running progress was hidden on first open');
 const turn2Process=turn2El.locator(':scope > .worker-turn-process > button');
 check(await turn2Process.getAttribute('aria-expanded')==='true','running process did not start expanded');
 check(await turn2El.locator(':scope > article > .worker-message-actions').count()===0,'running turn reserved a reply copy row');
 const longInput=turn1El.locator('[data-worker-message="t1-input"]');
 const userDisclosure=longInput.locator('.user-message-toggle');
 await userDisclosure.waitFor();
 check(await userDisclosure.getAttribute('aria-expanded')==='false','historic user text starts folded');
 check(await longInput.evaluate(node=>{
  const toggle=node.querySelector('.user-message-toggle').getBoundingClientRect();
  const copy=node.querySelector('.worker-user-copy .copy-text').getBoundingClientRect();
  const bubble=node.querySelector('.worker-user-bubble').getBoundingClientRect();
  return toggle.bottom<=copy.top&&copy.bottom<=bubble.bottom;
 }),'full-message copy must sit below the user disclosure');
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='false','completed turn 1 should default to collapsed');
 check((await turn1El.locator(':scope > .worker-turn-process > button').textContent()).trim()==='用时 1m 3s','turn 1 collapsed trigger label mismatch');
 check(await turn1El.locator('[data-worker-message="t1-progress-1"]').isVisible(),'collapsed turn 1 lost its opening reply');
 check(await turn1El.locator('[data-worker-message="t1-progress-2"]').count()===0,'collapsed turn 1 leaked intermediate progress outside');
 check(await turn1El.locator('[data-worker-message="t1-final"]').count()===1,'turn 1 final reply missing or duplicated');
 check(await turn1El.locator('button[role="link"][title="https://example.com/release-notes"]').count()===1,'turn 1 final reply lost link');
 await turn1El.locator('.worker-artifact-images img').waitFor();
 check(await turn1El.locator('.artifacts').getByText('release-notes.md').count()===1,'turn 1 final reply lost file attachment');

 // The running process keeps text/tool order and still has no copy rows.
 await turn2El.locator('[data-worker-message="t2-progress-3"]').waitFor();
 check(await turn2El.locator('.worker-turn-process-body .worker-message-actions').count()===0,'expanded process reserved copy rows');
 const turn2Order=await turn2El.locator('.worker-turn-process-body').evaluate(el=>[...el.children].map(child=>
  child.dataset.workerMessage ?? child.querySelector('.worker-group-label')?.textContent?.trim()
 ));
 check(JSON.stringify(turn2Order)===JSON.stringify([
  't2-progress-1',
  '已读取文件并运行命令',
  't2-progress-2',
  '已编辑文件',
  't2-progress-3',
  '已调用工具',
 ]),'running turn 2 order or tool summaries mismatch: '+JSON.stringify(turn2Order));
 check(await page.locator('.worker-group-count').count()===0,'tool group count should be omitted');
 const groupTexts=await turn2El.locator('.worker-group-label').allTextContents();
 for(const label of groupTexts){
  check(!/WorkerChat|WorkerTools|node --test|mcp__custom_verifier|\d/.test(label),'tool summary leaked name/command/path/count: '+label);
 }
 await page.screenshot({path:`${out}/01-running-turn-dark.png`});

 // Expand first tool summary in running Turn 2 to confirm details remain accessible.
 await turn2El.locator('.worker-tool-group > button').first().click();
 await turn2El.locator('[data-worker-message="t2-read-1"]').waitFor();
 await turn2El.locator('[data-worker-message="t2-exec-1"]').waitFor();
 await page.screenshot({path:`${out}/02-running-tool-details-dark.png`});
 await turn2El.locator('.worker-tool-group > button').first().click();
 // Opening nested details pins that segment. Reopen to test the untouched default.
 await page.reload();
 await turn2El.locator('[data-worker-message="t2-progress-3"]').waitFor();

 // 2. Scroll up to read Turn 1, expand Turn 1 manually, and verify both
 // manual expansion and reading position survive Stage 1 (live update) and Stage 2 (Turn 2 completion & auto-collapse).
 await readHistory();
 await turn1El.locator(':scope > .worker-turn-process > button').click();
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='true','turn 1 did not expand');
 const t1ProcessOrder=await turn1El.locator('.worker-turn-process-body').evaluate(el=>[...el.children].map(child=>
  child.dataset.workerMessage ?? child.querySelector('.worker-group-label')?.textContent?.trim()
 ));
 check(JSON.stringify(t1ProcessOrder)===JSON.stringify([
  't1-progress-1',
  '已读取文件并编辑文件',
  't1-progress-2',
  '已运行命令',
 ]),'expanded turn 1 process order mismatch: '+JSON.stringify(t1ProcessOrder));
 check(await turn1El.locator('[data-worker-message="t1-final"]').count()===1,'expanding turn 1 duplicated final reply');
 await page.mouse.move(0,0);
 await page.screenshot({path:`${out}/03-expanded-turn1-dark.png`});

 await page.setViewportSize({width:1240,height:680});
 const readingScrollTop=await scrollEl.evaluate(el=>{el.scrollTop=60;return el.scrollTop;});
 await page.waitForFunction(()=>{
  const el=document.querySelector('.worker-chat-scroll');
  return !el.hasAttribute('data-following')&&el.scrollHeight-el.clientHeight-el.scrollTop>2;
 });
 const t1TopBefore=await turn1El.locator('[data-worker-message="t1-input"]').evaluate(el=>el.getBoundingClientRect().top);

 // Stage 1: live refresh appends progress in Turn 2.
 await setStage(1);
 await turn2El.locator('.worker-turn-process-body [data-worker-message="t2-progress-4"]').waitFor();
 await turn2El.locator('.worker-turn-process-body [data-worker-message="t2-final"]').waitFor();
 check(await turn2El.locator(':scope > [data-worker-message="t2-final"]').count()===0,'streaming reply was exposed as final');
 check(await turn2El.locator('.worker-turn-process-body .worker-message-actions').count()===0,'live refresh inserted a process copy row');
 check(await turn2Process.getAttribute('aria-expanded')==='true','live refresh folded the running process');
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='true','refresh collapsed manually expanded turn 1');
 const t1TopAfterStage1=await turn1El.locator('[data-worker-message="t1-input"]').evaluate(el=>el.getBoundingClientRect().top);
 check(Math.abs(t1TopAfterStage1-t1TopBefore)<=2,'live refresh shifted reading position of turn 1: '+(t1TopAfterStage1-t1TopBefore));

 // Stage 2: Turn 2 completes -> Turn 2 auto-collapses, Turn 1 stays expanded & anchored!
 await setStage(2);
 await turn2El.locator('[data-worker-message="t2-final"]').waitFor();
 await turn2El.locator(':scope > .worker-turn-process > button').getByText('用时 14s',{exact:true}).waitFor();
 check(await turn2El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='false','completed turn 2 did not auto-collapse');
 check(await turn2El.locator('[data-worker-message="t2-final"]').count()===1,'completed turn 2 final reply missing or duplicated');
 check(await turn2El.locator('button[role="link"][title="https://example.com/audit"]').count()===1,'completed turn 2 final reply lost link');
 await turn2El.locator('.worker-artifact-images img').waitFor();
 check(await turn2El.locator('.artifacts').getByText('audit-report.md').count()===1,'completed turn 2 final reply lost file attachment');
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='true','turn 2 completion collapsed manually expanded turn 1');
 const t1TopAfterStage2=await turn1El.locator('[data-worker-message="t1-input"]').evaluate(el=>el.getBoundingClientRect().top);
 const scrollTopAfterStage2=await scrollEl.evaluate(el=>el.scrollTop);
 check(Math.abs(t1TopAfterStage2-t1TopBefore)<=2,'turn 2 auto-collapse shifted reading position of turn 1: '+(t1TopAfterStage2-t1TopBefore));
 check(Math.abs(scrollTopAfterStage2-readingScrollTop)<=2,'scrollTop moved when turn 2 collapsed: '+(scrollTopAfterStage2-readingScrollTop));

 // 3. Reopen history: both turns default to collapsed!
 await page.reload();
 await turn2El.locator('[data-worker-message="t2-final"]').waitFor();
 check(await turn1El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='false','reopened turn 1 did not default to collapsed');
 check(await turn2El.locator(':scope > .worker-turn-process > button').getAttribute('aria-expanded')==='false','reopened turn 2 did not default to collapsed');
 check(await page.locator('.worker-chat [data-worker-message]').evaluateAll(nodes=>nodes.map(n=>n.dataset.workerMessage)).then(ids=>JSON.stringify(ids)===JSON.stringify(['t1-input','t1-progress-1','t1-final','t2-input','t2-progress-1','t2-final'])),'reopened collapsed view should show inputs, opening and final replies outside');
 await page.screenshot({path:`${out}/04-completed-collapsed-dark.png`});

 // Light mode completed collapsed screenshot.
 await page.emulateMedia({colorScheme:'light'});
 await page.screenshot({path:`${out}/05-completed-collapsed-light.png`});

 // 4. Failed turn without final reply: preserves terminal status and available reason.
 await page.emulateMedia({colorScheme:'dark'});
 await page.goto(base+'/?surface=worker-task&task=fixture-386-failed&lang=zh-CN');
 const failTurn=page.locator('.worker-turn').first();
 await failTurn.locator('.worker-turn-terminal[data-state="failed"]').waitFor();
 check(await failTurn.locator('[data-worker-message="f-progress"]').isVisible(),'failed turn hid its only output');
 check((await failTurn.locator(':scope > .worker-turn-process > button').textContent()).trim()==='未完成，用时 8s','failed turn process trigger mismatch');
 check((await failTurn.locator('.worker-turn-terminal-status').textContent()).trim()==='本轮工作未能完成。','failed turn status text mismatch');
 check((await failTurn.locator('.worker-turn-terminal-reason').textContent()).trim()==='模型请求触发频率限制。','failed turn reason mismatch');
 check(await page.locator('.worker-run-failed').count()===0,'duplicate footer failure banner should be suppressed when turn already shows inline terminal status');
 await page.mouse.move(0,0);
 await page.screenshot({path:`${out}/06-failed-turn-no-reply-dark.png`});

 // 5. Cancelled turn without final reply: preserves terminal status.
 await page.goto(base+'/?surface=worker-task&task=fixture-386-cancelled&lang=zh-CN');
 const cancelTurn=page.locator('.worker-turn').first();
 await cancelTurn.locator('.worker-turn-terminal[data-state="cancelled"]').waitFor();
 check((await cancelTurn.locator(':scope > .worker-turn-process > button').textContent()).trim()==='已停止，用时 5s','cancelled turn process trigger mismatch');
 check((await cancelTurn.locator('.worker-turn-terminal-status').textContent()).trim()==='本轮工作已停止。','cancelled turn status text mismatch');
 check(await cancelTurn.locator(':scope > .worker-message.assistant').count()===0,'interrupted progress was promoted to a final reply');
 await cancelTurn.locator('.worker-turn-process-body [data-worker-message="x-progress"]').waitFor();
 check(await cancelTurn.locator('.worker-turn-process-body .worker-message-actions').count()===0,'interrupted process gained a reply copy row');
 await page.mouse.move(0,0);
 await page.screenshot({path:`${out}/07-cancelled-turn-no-reply-dark.png`});

 // 6. Web split view & narrow viewport.
 await setStage(2);
 await page.setViewportSize({width:1280,height:860});
 await page.goto(base+'/web.html#/task/fixture-386');
 await page.locator('.desktop-worker-pane [data-worker-message="t2-final"]').waitFor();
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'web split overflows horizontally');
 await page.screenshot({path:`${out}/08-web-split-collapsed-dark.png`});

 await page.setViewportSize({width:390,height:844});
 await page.locator('.desktop-worker-pane [data-worker-message="t2-final"]').waitFor();
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'web narrow overflows horizontally');
 await page.screenshot({path:`${out}/09-web-narrow-collapsed-dark.png`});
 const narrowScroll=page.locator('.desktop-worker-pane .worker-chat-scroll');
 await narrowScroll.hover();
 await page.mouse.wheel(0,-5000);
 await page.waitForFunction(()=>document.querySelector('.desktop-worker-pane .worker-chat-scroll').scrollTop<1);

 const checkCopy=async (id,text,user)=>{
  const row=page.locator(`[data-worker-message="${id}"]`);
  const body=row.locator(user?'.worker-user-text':':scope > .markdown-body');
  const copy=row.locator(user?'.worker-user-copy > .copy-text':':scope > .worker-message-actions > .copy-text');
  const geometry=()=>row.evaluate((node,user)=>{
   const body=node.querySelector(user?'.worker-user-text .markdown-body':':scope > .markdown-body');
   const content=user?node.querySelector('.worker-user-bubble'):node;
   const lastContent=user?node.querySelector('.worker-user-text'):node.querySelector(':scope > .artifacts')??body;
   const button=node.querySelector(user?'.worker-user-copy > .copy-text':':scope > .worker-message-actions > .copy-text');
   const b=body.getBoundingClientRect(),c=content.getBoundingClientRect(),a=button.getBoundingClientRect();
   const range=document.createRange();range.selectNodeContents(body);
   const toggle=node.querySelector('.user-message-toggle');
   const clip=lastContent.getBoundingClientRect();
   const walker=document.createTreeWalker(body,NodeFilter.SHOW_TEXT);
   let overlaps=false;
   while(walker.nextNode()){
    range.selectNodeContents(walker.currentNode);
    overlaps||=Array.from(range.getClientRects()).some(r=>r.width>0&&r.left<a.right&&r.right>a.left&&Math.max(r.top,clip.top,a.top)<Math.min(r.bottom,clip.bottom,a.bottom));
   }
   range.selectNodeContents(body);
   return {clear:user?!overlaps:a.top>=clip.bottom-1,
    aligned:user?a.right<c.right&&a.bottom<=c.bottom&&a.bottom>c.bottom-16:Math.abs(a.left-b.left)<1,
    fullWidth:Math.abs(b.right+Number.parseFloat(getComputedStyle(content).paddingRight)-c.right+(toggle?30:0))<1,
    lines:Array.from(range.getClientRects(),r=>[r.x-b.x,r.y-b.y,r.width,r.height])};
  },user);
  const waitForCopy=shown=>page.waitForFunction(({id,user,shown})=>{
   const row=document.querySelector(`[data-worker-message="${id}"]`);
   const node=row?.querySelector(user?'.worker-user-copy > .copy-text':':scope > .worker-message-actions > .copy-text');
   if(!node)return false;
   const style=getComputedStyle(node);
   return style.opacity===(shown?'1':'0')&&style.pointerEvents===(shown?'auto':'none');
  },{id,user,shown},{timeout:3000});
  const assertClipboard=async()=>{
   await page.waitForFunction(()=>typeof window.fixtureCopied==='string');
   check(await page.evaluate(()=>window.fixtureCopied)===text,`${id}: copy lost original text`);
  };

  await copy.scrollIntoViewIfNeeded();
  await page.mouse.move(1,1);
  await waitForCopy(false);
  const initial=await geometry();
  check(initial.clear&&initial.aligned&&initial.fullWidth,`${id}: copy placement or text width is wrong`);
  await body.hover();
  await waitForCopy(true);
  check(JSON.stringify(await geometry())===JSON.stringify(initial),`${id}: hover shifted wrapping`);
  await copy.hover();
  await waitForCopy(true);
  if(page.viewportSize()?.width===390&&id==='t1-input')await row.screenshot({path:`${out}/10-narrow-user-copy-hover.png`});
  if(page.viewportSize()?.width===390&&id==='t1-final')await row.screenshot({path:`${out}/11-narrow-final-copy-hover.png`});
  await page.evaluate(()=>{window.fixtureCopied=undefined});
  await copy.click();
  await assertClipboard();
  await page.mouse.move(1,1);

  const toggle=row.locator('.user-message-toggle');
  if(user&&await toggle.count()){
   check(await toggle.getAttribute('aria-expanded')==='false','copy unfolded user input');
   await toggle.click();
   check(await toggle.getAttribute('aria-expanded')==='true','user input did not expand');
   const expanded=await geometry();
   check(expanded.clear&&expanded.aligned,`${id}: copy overlaps expanded text or extends beyond the bubble`);
   await toggle.click();
   check(await toggle.getAttribute('aria-expanded')==='false','user input did not fold again');
   await page.mouse.move(1,1);
   await toggle.focus();
   await page.keyboard.press('Tab');
   const focused=()=>copy.evaluate(node=>node===document.activeElement);
   // macOS WebKit can reserve plain Tab for text fields and Option-Tab for all controls.
   if(!await focused()){
    await toggle.focus();
    await page.keyboard.press('Alt+Tab');
   }
   check(await focused(),'Keyboard navigation did not focus user copy');
   await waitForCopy(true);
   await page.evaluate(()=>{window.fixtureCopied=undefined});
   await page.keyboard.press('Enter');
   await assertClipboard();
  }else{
   await copy.evaluate(node=>node.blur());
   await page.keyboard.press('Tab');
   await copy.focus();
   if(!await copy.evaluate(node=>node.matches(':focus-visible'))){
    // Re-enter via actual keyboard navigation. WebKit can retain mouse
    // focus styling when focus() returns directly to the clicked button.
    await page.keyboard.press('Alt+Shift+Tab');
    await page.keyboard.press('Alt+Tab');
    check(await copy.evaluate(node=>node===document.activeElement),'Keyboard navigation missed '+id);
   }
   await waitForCopy(true);
   await page.evaluate(()=>{window.fixtureCopied=undefined});
   await page.keyboard.press('Enter');
   await assertClipboard();
  }
 };
 await checkCopy('t1-input',turn1[0].text,true);
 await checkCopy('t1-final',turn1.at(-1).text,false);
 await checkCopy('t2-input',turn2Live[0].text,true);
 await checkCopy('t2-final',turn2Final.text,false);
 await page.setViewportSize({width:520,height:844});
 await page.goto(base+'/?surface=worker-task&task=fixture-386&lang=zh-CN');
 await scrollEl.locator('[data-worker-message="t2-final"]').waitFor();
 await scrollEl.hover();
 await page.mouse.wheel(0,-5000);
 await page.waitForFunction(()=>document.querySelector('.worker-chat-scroll').scrollTop<1);
 await checkCopy('t1-input',turn1[0].text,true);
 await checkCopy('t1-final',turn1.at(-1).text,false);
 await checkCopy('t2-input',turn2Live[0].text,true);
 await checkCopy('t2-final',turn2Final.text,false);

 // Compare with the same laid-out bubble with its copy control removed.
 await setStage(3);
 await page.setViewportSize({width:520,height:844});
 await page.goto(base+'/?surface=worker-task&task=fixture-386&lang=en');
 const fixtureBubble=id=>page.locator(`[data-worker-message="${id}"] .worker-user-bubble`);
 const fullBubble=fixtureBubble('copy-full');
 await fullBubble.evaluate(node=>{
  const range=document.createRange();
  range.selectNodeContents(node.querySelector('p'));
  const style=getComputedStyle(node);
  // A single line with a few pixels to spare, independent of the engine's font metrics.
  node.style.width=`${Math.ceil(range.getBoundingClientRect().width+parseFloat(style.paddingLeft)+parseFloat(style.paddingRight))+4}px`;
 });
 const metrics={};
 const recordBubble=async(id,name=id)=>{
  const bubble=fixtureBubble(id);
  const copy=bubble.locator('.worker-user-copy > .copy-text');
  await copy.scrollIntoViewIfNeeded();
  await page.mouse.move(0,0);
  const measure=()=>bubble.evaluate(node=>{
   const clone=node.cloneNode(true);
   clone.querySelector('.worker-user-copy').remove();
   clone.style.cssText=`position:fixed;left:0;top:0;visibility:hidden;width:${node.getBoundingClientRect().width}px`;
   node.after(clone);
   const height=node.getBoundingClientRect().height,withoutCopy=clone.getBoundingClientRect().height;
   const button=node.querySelector('.worker-user-copy > .copy-text').getBoundingClientRect();
   const range=document.createRange();
   const text=node.querySelector('.worker-user-text');
   const clip=text.firstElementChild.getBoundingClientRect();
   const walker=document.createTreeWalker(text.firstElementChild,NodeFilter.SHOW_TEXT);
   const lines=[];
   while(walker.nextNode()){
    range.selectNodeContents(walker.currentNode);
    for(const rect of range.getClientRects())if(rect.width>0&&rect.top<clip.bottom&&rect.bottom>clip.top)lines.push(rect);
   }
   const covered=lines.some(r=>r.left<button.right&&r.right>button.left&&Math.max(r.top,clip.top,button.top)<Math.min(r.bottom,clip.bottom,button.bottom));
   const sameWidth=text.getBoundingClientRect().width===clone.querySelector('.worker-user-text').getBoundingClientRect().width;
   clone.remove();
   return {height,withoutCopy,covered,sameWidth,lines:new Set(lines.map(r=>r.top)).size,lineHeight:parseFloat(getComputedStyle(text).lineHeight)};
  });
  const before=await measure();
  await copy.hover({force:true});
  await page.waitForFunction(id=>getComputedStyle(document.querySelector(`[data-worker-message="${id}"] .worker-user-copy > .copy-text`)).opacity==='1',id);
  const after=await measure();
  await bubble.screenshot({path:`${out}/last-line-${name}.png`});
  metrics[name]={...after,heightBeforeHover:before.height};
 };
 await recordBubble('copy-short');
 await recordBubble('copy-spare');
 await recordBubble('copy-full');
 await recordBubble('copy-folded');
 await fixtureBubble('copy-folded').locator('.user-message-toggle').click();
 await recordBubble('copy-folded','copy-expanded');
 await page.setViewportSize({width:390,height:844});
 await fixtureBubble('copy-folded').locator('.user-message-toggle').click();
 await recordBubble('copy-folded','copy-narrow-folded');
 console.log('Worker user copy geometry: '+JSON.stringify(metrics));
 for(const [name,value] of Object.entries(metrics)){
  check(!value.covered&&value.sameWidth&&value.height===value.heightBeforeHover,`${name}: copy obscures text, narrows it, or shifts the bubble on hover`);
  const extra=value.height-value.withoutCopy;
  if(name==='copy-full'){
   check(value.lines===1&&Math.abs(extra-value.lineHeight)<=3,`${name}: expected one line of copy space only when the final text line is full (got ${extra}px)`);
  }else{
   check(extra===0,`${name}: final line has space but copy adds ${extra}px to the bubble`);
  }
 }
 check(metrics['copy-short'].lines===1&&metrics['copy-spare'].lines>1,'copy fixtures need single and multi-line text');

 // Use the native projection shapes from independent review on both renderer engines.
 await setStage(4);
 await page.setViewportSize({width:1080,height:820});
 await page.goto(base+'/?surface=worker-task&task=fixture-386&lang=en');
 const reviewRow=id=>page.locator(`.worker-turn > [data-worker-message="${id}"]`);
 await reviewRow('review-run').waitFor();
 check(await page.locator('[data-worker-message="review-steer"]').isVisible(),'accepted same-turn input was folded');
 const steeringTurn=reviewRow('review-run').locator('..');
 check(await steeringTurn.locator(':scope > .worker-turn-process > button').count()===1,'process chronology was lost around steering');
 await checkCopy('review-steer',reviewInput,true);
 check(await steeringTurn.locator(':scope > .worker-turn-process > button[aria-expanded="true"]').count()===1,
  'steering hid part of the running turn');
 check(await steeringTurn.locator('[data-worker-message="review-progress"]').isVisible(),'pre-steer progress was hidden');
 const stream=steeringTurn.locator('.worker-turn-process-body [data-worker-message="review-stream"]');
 await stream.waitFor();
 check(await stream.locator('.worker-message-actions').count()===0,'streaming output beside a follow-up got a copy action');
 await readHistory();
 await checkCopy('review-final',reviewFinal,false);
 const stopped=reviewRow('review-old').locator('..');
 check(await stopped.locator('.worker-turn-terminal[data-state="cancelled"]').count()===1,'native interrupted status did not reach the history display');
 const unknown=reviewRow('review-unknown').locator('..');
 check(await unknown.getAttribute('data-turn-state')===null,'unknown past status was presented as terminal');
 const unknownLabel=(await unknown.locator('.worker-turn-process-label').textContent()).trim();
 check(['Activity','执行记录'].includes(unknownLabel),`unknown past status did not have the activity label: ${unknownLabel}`);
 const partial=reviewRow('review-partial').locator('..');
 check(await partial.getAttribute('data-turn-state')==='completed','history lost its confirmed turn status');
 for(const [turn,id] of [[stopped,'review-tail'],[unknown,'review-untyped'],[partial,'review-only']]){
  check(await reviewRow(id).count()===0,'a process row was promoted to a final reply after the next input');
  check(await turn.locator(`[data-worker-message="${id}"]`).isVisible(),'a history process without a final reply was hidden');
  check(await turn.locator(`[data-worker-message="${id}"] .worker-message-actions`).count()===0,'a history process tail got a copy row');
 }
 await page.mouse.move(0,0);
 await page.screenshot({path:`${out}/review-turn-status-and-steering.png`});

 await page.unrouteAll({behavior:'wait'});
 await runtime.close();
 check(errors.length===0,'uncaught renderer errors: '+errors.join('\n'));
 return {
  passed:true,
  screenshots:19,
  outputDir:out,
  readingAnchorDeltaPx:Math.round(Math.abs(t1TopAfterStage2-t1TopBefore)*100)/100,
  errors:errors.length,
 };
}
