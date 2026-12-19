// Playwright CLI run-code fixture for production History on desktop and Web.
// Native/Wails and HTTP snapshots are synthetic. No Worker or model is started.
async page => {
 const url = new URL(page.url());
 const web = url.searchParams.has('web');
 const failures = [], samples = [], errors = [];
 const check = (ok, label) => { if (!ok) failures.push(label); };
 page.on('pageerror', error => errors.push(error.message));

 const message = (id, kind, text, fields = {}) => ({
  id, kind, text, turnKey:'one', status:'completed', artifacts:[], ...fields,
 });
 const history = Array.from({length:36}, (_, i) =>
  message('old-'+i, i%2 ? 'assistant' : 'user', 'Earlier message '+i, {turnKey:'old'}));
 const input = message('input', 'user', 'Check progress and delegate');
 const read = {kind:'read', target:'README.md'};
 const delegate = {kind:'delegate', target:''};
 const task = message('task-start:worker', 'assistant', 'Synthetic Worker', {
  task:{id:'worker', title:'Synthetic Worker', status:'working'},
 });
 let state = {
  revision:1, processEpoch:'waiting-fixture', connection:'ready', phase:'working', currentTurn:'one',
  canInterrupt:true, canSteer:true, canSend:false, activity:null,
  items:[...history,input], approvals:[], reviews:[], references:[], hasEarlier:false,
  lastReceipt:{id:'',outcome:'',message:''}, botStatus:'', message:'',
 };
 let reads = 0;
 const snapshot = () => {
  reads++;
  return {changed:true, snapshot:state};
 };
 if (web) {
  await page.addInitScript(() => {window.EventSource=class extends EventTarget {close(){}};});
  const fixtures = {
   '/api/v1/preferences/language-preferences':{preference:'en',locale:'en',revision:1},
   '/api/v1/preferences/appearance':{revision:1,selection:{character:'builtin:caelis',avatar:'follow'},model:'',avatar:'',key:'builtin:caelis'},
   '/api/v1/conversation/draft':{text:'',references:[],referenceIds:[],revision:1},
   '/api/v1/files/draft-files':[],
   '/api/v1/tasks/worker-list':[task.task],
  };
  await page.route('**/api/v1/**', async route => {
   const path = new URL(route.request().url()).pathname;
   const json = value => route.fulfill({json:{value}});
   if (path==='/api/v1/bootstrap') return route.fulfill({json:{csrf:'fixture',version:'waiting-fixture',capabilities:{}}});
   if (path==='/api/v1/composer/claim') return route.fulfill({json:{editing:true,epoch:'fixture'}});
   if (path==='/api/v1/conversation/chat-snapshot') return json(snapshot());
   return json(fixtures[path] ?? {});
  });
 } else {
  const runtimePath = url.origin+'/wails/runtime.js';
  const runtime = await (await page.request.get(runtimePath)).text();
  const baseCall = `const baseCall=Call.ByName;
   Call.ByName=(name,...args)=>name.endsWith('.LocalChatSnapshot')?window.readChatWaiting():baseCall(name,...args);`;
  await page.exposeFunction('readChatWaiting', snapshot);
  await page.route(runtimePath, route => route.fulfill({contentType:'text/javascript', body:runtime+'\n'+baseCall}));
 }
 await page.setViewportSize({width:850,height:690});
 await page.goto(web ? url.origin+'/web.html#/chat' : url.origin+'/?surface=history');
 const waiting = page.locator('.working-message');
 const item = id => page.locator('[data-message-id="'+id+'"]');
 await waiting.waitFor();
 await item('input').waitFor();
 const waitForBottom = () => page.waitForFunction(() => {
  const el = document.querySelector('.chat-scroll');
  return el.hasAttribute('data-following') && Math.abs(el.scrollHeight-el.clientHeight-el.scrollTop)<=1;
 });
 await waitForBottom();
 await page.evaluate(() => {
  window.waitingNode = document.querySelector('.working-message');
  window.waitingRemovals = 0;
  window.waitingAdds = 0;
  window.waitingHandoffVisible = false;
  new MutationObserver(records => {
   for (const record of records) {
    for (const node of record.removedNodes) {
     if (node===window.waitingNode || node.contains(window.waitingNode)) {
      window.waitingRemovals++;
      window.waitingHandoffVisible = !!document.querySelector('[data-message-id=progress-1] .markdown-body')?.textContent.trim();
     }
    }
    for (const node of record.addedNodes) {
     if (node instanceof Element && (node.matches('.working-message') || node.querySelector('.working-message'))) window.waitingAdds++;
    }
   }
  }).observe(document.querySelector('.chat-content'), {subtree:true,childList:true});
 });
 const measure = label => page.evaluate(label => {
  const el = document.querySelector('.chat-scroll');
  const row = document.querySelector('.working-message');
  const rect = row?.getBoundingClientRect();
  return {label, waiting:!!row, same:row===window.waitingNode, removals:window.waitingRemovals, additions:window.waitingAdds,
   summary:row?.querySelector('[role=status]').getAttribute('aria-label') ?? null,
   height:rect?.height ?? 0, bottom:rect ? el.getBoundingClientRect().bottom-rect.bottom : null,
   top:el.scrollTop, max:el.scrollHeight-el.clientHeight, viewport:el.clientHeight,
   anchor:document.querySelector('[data-message-id=old-32]').getBoundingClientRect().top,
   dots:!!row?.querySelector('.loading-dots')};
 },label);
 const poll = async (label, patch, revision = state.revision+1) => {
  state = {...state,...patch,revision};
  const before = reads;
  // Two reads let an unchanging or rejected frame render without waiting on
  // a selector that would only succeed on the fixed implementation.
  await expectReads(before+2);
  const result = await measure(label);
  samples.push(result);
  return result;
 };
 async function expectReads(minimum) {
  const deadline = Date.now()+7000;
  while (reads<minimum) {
   if (Date.now()>=deadline) throw Error('Chat snapshot poll did not arrive');
   await page.evaluate(() => new Promise(requestAnimationFrame));
  }
 }
 const initial = await measure('initial dots');
 const reading = await poll('read started', {activity:read});
 const noSummary = await poll('read returned', {activity:null});
 const starting = await poll('delegate started', {activity:delegate});
 const added = await poll('Worker start card', {items:[...state.items,task]});
 await item('task-start:worker').waitFor();
 const delegated = await poll('delegate returned; Worker still running', {activity:null});
 const empty = message('progress-1', 'assistant', '', {status:'inProgress'});
 const emptyReply = await poll('empty assistant start', {items:[...state.items,empty]});
 for (const sample of [reading,noSummary,starting,added,delegated,emptyReply]) {
  check(sample.same && !sample.removals && !sample.additions, sample.label+' replaced or removed the waiting node');
  check(Math.abs(sample.height-initial.height)<=1 && sample.viewport===initial.viewport, sample.label+' changed waiting height or viewport');
  check(sample.bottom!==null && Math.abs(sample.bottom-initial.bottom)<=1 && Math.abs(sample.top-sample.max)<=1, sample.label+' moved the waiting row away from the bottom');
 }
 check(initial.dots && reading.summary!==noSummary.summary && noSummary.dots && delegated.dots, 'summary and dots did not update in place');

 const first = message('progress-1', 'assistant', 'First visible progress', {status:'inProgress'});
 const firstText = await poll('assistant takes over', {items:[...state.items.slice(0,-1),first]});
 await item('progress-1').waitFor();
 check(await page.evaluate(() => window.waitingHandoffVisible), 'waiting was removed without visible assistant prose in the same update');
 check(!firstText.waiting && firstText.removals===1 && !firstText.additions, 'assistant takeover left or remounted a waiting row');
 await page.evaluate(() => {window.progressNode=document.querySelector('[data-message-id=progress-1]');});
 const text = 'First visible progress. '+('A streamed paragraph grows while the chat follows. '.repeat(28));
 await poll('same assistant receives a delta', {items:[...state.items.slice(0,-1),{...first,text}]});
 await item('progress-1').getByText(text.trim()).waitFor();
 await waitForBottom();
 const streamed = await measure('same assistant grows');
 check(!streamed.waiting && streamed.removals===1 && !streamed.additions, 'streaming prose left or remounted a waiting row');
 check(streamed.max>firstText.max && Math.abs(streamed.top-streamed.max)<=1, 'scroll did not follow visible prose growth');

 const toolAfterText = await poll('progress settles and a tool starts', {
  activity:read, items:[...state.items.slice(0,-1),{...first,text,status:'completed',workerPhase:'commentary'}],
 });
 check(toolAfterText.waiting && toolAfterText.summary?.includes('README.md'), 'progress completion did not restore active tool bubble');
 await waitForBottom();
 await page.evaluate(() => {
  window.resumedWaitingNode = document.querySelector('.working-message');
 });
 const toolGap = await poll('tool finishes while turn still working', {activity:null});
 check(toolGap.waiting && toolGap.dots && toolGap.summary !== toolAfterText.summary &&
  await page.evaluate(() => window.resumedWaitingNode===document.querySelector('.working-message')),
  'tool gap did not switch back to thinking on the same waiting node');
 const execute = {kind:'execute', target:'git status'};
 const secondTool = await poll('second tool starts in the same resumed bubble', {activity:execute});
 check(secondTool.waiting && secondTool.summary?.includes('git status') &&
  Math.abs(secondTool.height-toolAfterText.height)<=1 &&
  await page.evaluate(() => window.resumedWaitingNode===document.querySelector('.working-message')),
  'second tool did not reuse the resumed waiting node at constant height');
 await waitForBottom();

 const scroller = page.locator('.chat-scroll');
 await scroller.hover({position:{x:50,y:60}});
 await page.mouse.wheel(0,-500);
 await page.waitForFunction(() => !document.querySelector('.chat-scroll').hasAttribute('data-following'));
 const readingHistory = await measure('manual scroll');
 const second = message('progress-2', 'assistant', 'Second visible progress', {status:'inProgress'});
 const secondText = await poll('another assistant item streams', {activity:null, items:[...state.items,second]});
 check(!secondText.waiting, 'streaming assistant item did not hide waiting bubble');
 const lateTool = await poll('tool after multiple assistant messages', {activity:delegate,
  items:[...state.items.slice(0,-1),{...second,status:'completed',workerPhase:'commentary'}]});
 check(lateTool.waiting && lateTool.dots, 'tool after progress did not restore waiting bubble');
 check(Math.abs(readingHistory.top-lateTool.top)<=1 && Math.abs(readingHistory.anchor-lateTool.anchor)<=1 &&
  readingHistory.viewport===lateTool.viewport, 'manual reading position moved');
 check(await page.evaluate(() => window.progressNode===document.querySelector('[data-message-id=progress-1]')), 'assistant replaced its DOM node');
 check(await item('progress-2').textContent()==='Second visible progress', 'second assistant body disappeared');
 await page.locator('.new-messages').click();
 await waitForBottom();

 const answer = message('answer', 'assistant', 'Final answer', {workerPhase:'final_answer'});
 const lastText = await poll('final answer completes before turn completion', {activity:null, items:[...state.items,answer]});
 check(!lastText.waiting, 'completed final_answer flashed waiting before turn completion');
 const stale = {...state, items:[...history,input,task], activity:read};
 const done = await poll('resident completes; Worker still running', {phase:'completed',currentTurn:'',canInterrupt:false,canSteer:false,canSend:true});
 const completedRevision = state.revision;
 const settledAdditions = done.additions;
 const settledRemovals = done.removals;
 await page.locator('[data-message-id=answer]').waitFor();
 const older = await poll('outdated working snapshot', stale, stale.revision-1);
 check(await item('answer').count()===1, 'outdated snapshot rolled back the answer');
 const late = await poll('late status and tool for the answered turn', {
  phase:'working', currentTurn:'one', activity:read,
  items:[...history,input,task,{...first,text,status:'completed',workerPhase:'commentary'},{...second,status:'completed',workerPhase:'commentary'},answer],
 }, completedRevision+1);
 const childOnly = await poll('aggregate working status without a resident turn', {currentTurn:'',activity:null});
 for (const sample of [done,older,late,childOnly]) {
  check(!sample.waiting && sample.removals===settledRemovals && sample.additions===settledAdditions, sample.label+' left or remounted an extra waiting row');
 }

 let revision = state.revision;
 for (const [turn,phase] of [['two','interrupted'],['three','failed']]) {
  const before = {...state, currentTurn:turn, phase:'working', items:[...history,input,task,answer,
   message('input-'+turn,'user','Next turn '+turn,{turnKey:turn})], canInterrupt:true, canSend:false, activity:read};
  const next = await poll(turn+' starts', before, ++revision);
  check(next.waiting, turn+' did not start a new waiting bubble');
  const stopped = await poll(turn+' '+phase+' without a reply', {phase, currentTurn:'',canInterrupt:false,canSend:true}, ++revision);
  const staleTool = await poll(turn+' late working status', before, ++revision);
  check(!stopped.waiting && !staleTool.waiting && staleTool.additions===next.additions, turn+' revived or retained waiting after '+phase);
 }
 check(!errors.length, errors.join('\n'));
 const evidence = {surface:web?'web':'desktop bridge', userAgent:await page.evaluate(()=>navigator.userAgent), samples, failures};
 await page.evaluate(value=>{window.chatWaitingEvidence=value;},evidence);
 if (failures.length && !url.searchParams.has('baseline')) throw Error(JSON.stringify(evidence));
 return evidence;
}
