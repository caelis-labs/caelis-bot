// Injected before the production desktop / Web entry. No native bridge or user files.
export function installFixture() {
 const snapshot = {revision:1,processEpoch:'scroll-fixture',connection:'ready',phase:'idle',currentTurn:'',botStatus:'',message:'',
  items:[],canSend:true,approvals:[],reviews:[],references:[],lastReceipt:{id:'',outcome:'',message:''}};
 const app = window.fixture = {snapshot, reads:0, sends:0, errors:[]};
 addEventListener('error',e=>app.errors.push(e.message));
 window.fixtureCall = async (method,args) => {
  switch(method) {
   case 'HistoryVisible':return true;
   case 'SetupOverview':return {hasRuntimeChoice:true};
   case 'LanguagePreferences':return {preference:'zh-CN',locale:'zh-CN',revision:1};
   case 'Appearance':return {revision:1,selection:{character:'builtin:caelis',avatar:'follow'},model:'',avatar:'',key:'builtin:caelis'};
   case 'DisplayPreferences':return {theme:'light',motion:'reduced',revision:1};
   case 'Draft':case 'SaveDraft':return {revision:1,text:'',referenceIds:[],referencePositions:[],notice:''};
   case 'DraftFiles':case 'WorkerList':case 'NativePlugins':return [];
   case 'Plugins':return {items:[]};
   case 'LocalChatSnapshot':case 'ChatSnapshot':return {changed:true,snapshot:structuredClone(snapshot)};
   case 'Snapshot':case 'ComposerSnapshot':return structuredClone(snapshot);
   case 'PreviewArtifact':app.reads++;await app.file;return {text:`root = Card(Column([Text("附件已加载"),Text("${'补充说明。'.repeat(90)}")]))`,truncated:false};
   case 'LoadEarlier':await app.page;return;
   case 'SubmitChatAnswers':
    app.sends++;await app.receipt;
    snapshot.items.push({id:`user-${app.sends}`,requestId:args[0],kind:'user',text:args[1],status:'completed',turnKey:'sample',artifacts:[]});
    snapshot.revision++;
    return {id:args[0],outcome:'accepted',message:''};
   default:return {};
  }
 };
 window.EventSource = class extends EventTarget {close(){}};
 const original = window.fetch;
 window.fetch = async (url,init) => {
  const path = new URL(url,location.href).pathname;
  if(!path.startsWith('/api/v1/')) return original(url,init);
  if(path==='/api/v1/bootstrap')return Response.json({csrf:'fixture',version:'fixture',capabilities:{}});
  if(path==='/api/v1/composer/claim')return Response.json({editing:true,epoch:'fixture'});
  const method=path.split('/').at(-1).replace(/(^|-)([a-z])/g,(_,dash,c)=>c.toUpperCase());
  return Response.json({value:await window.fixtureCall(method,[])});
 };
}

// Recreate pre-upgrade request IDs independently of the renderer. A literal
// candidate in an earlier chunk consumed a slot. A GFM table consumed none.
export async function exerciseReceipts() {
 const {snapshot} = window.fixture;
 const card = label => `<a2ui>\n$/value = ""\nroot = Form(child=TextField("Value",$/value),title="${label}")\n</a2ui>`;
 const fenced = ['```text\n' + card('example') + '\n```', 'x'.repeat(3600), card('A'), card('B')].join('\n\n');
 const table = '| Col1 | Col2 |\n| --- | --- |\n| 1 | 2 |\n' + card('A') + '\n\n' + card('B');
 const cases = [['fenced', fenced, 1], ['table', table, 0], ['long-table', 'Intro text. '.repeat(300)+'\n\n'+table, 0]];
 for (const [name,text,ordinal] of cases) for (const outcome of ['accepted','unknown','rejected']) {
  const id = `replay-${name}-${outcome}`;
  const hash = await crypto.subtle.digest('SHA-256',new TextEncoder().encode(JSON.stringify([id,ordinal])));
  const requestId = 'a2ui-' + Array.from(new Uint8Array(hash).slice(0,16),n=>n.toString(16).padStart(2,'0')).join('') + '-prior';
  snapshot.items = [
   {kind:'assistant',id,text,status:'completed',turnKey:id,artifacts:[]},
   {kind:'user',id:id+'-answer',requestId,text:'A',status:outcome,turnKey:id,artifacts:[]},
  ];
  snapshot.revision++;
  window.dispatchEvent(new Event('conversation-reset'));
  const deadline = performance.now()+5000;
  for (;;) {
   const [a,b] = document.querySelectorAll(`[data-message-id="${id}"] .chat-a2ui-form`);
   const submit = form => form?.querySelector('.chat-a2ui-submit');
   if (a?.querySelector('[role=status]') && submit(b)?.disabled === false) {
    if (a.querySelector('h3').textContent !== 'A' || b.querySelector('h3').textContent !== 'B' || b.querySelector('[role=status]') ||
        (outcome==='accepted' && (submit(a) || !a.textContent.includes('答案已发送'))) ||
        (outcome==='unknown' && (!submit(a)?.disabled || !a.querySelector('input').disabled)) ||
        (outcome==='rejected' && (submit(a)?.disabled !== false || !submit(a).textContent.includes('重新提交')))) {
     throw Error('Incorrect historical form ownership for '+id);
    }
    break;
   }
   if (performance.now()>deadline) throw Error('Historical receipt missing or applied to B for '+id);
   await new Promise(requestAnimationFrame);
  }
 }
 if (window.fixture.sends) throw Error('Replayed a historical submission');
 return 'fenced, table and long-table accepted, unknown and rejected belong only to A';
}

export async function exercise(count,surface) {
 const app=window.fixture, {snapshot}=app;
 const root=document.querySelector('.chat-scroll');
 const query=selector=>root.querySelector(selector);
 const reportID=`report-${count}`;
 const row=`[data-message-id="${reportID}"]`;
 const slots=()=>[...root.querySelectorAll(`${row} .markdown-body > .chat-a2ui-slot`)];
 const frame=()=>new Promise(requestAnimationFrame);
 const wait=async (condition,label)=>{
  const deadline=performance.now()+6500;
  while(!condition()) {
   if(performance.now()>deadline)throw Error(`${surface}/${count} timeout ${label}, slots=${slots().length}, mounts=${root.querySelectorAll('.chat-a2ui-surface').length}, following=${root.hasAttribute('data-following')}, formY=${slots()[12] && y(slots()[12])}, mounted=${slots().map((s,i)=>s.firstElementChild?i:'').join('/')}, focus=${document.activeElement?.className}, selection=${getSelection()?.anchorNode?.nodeName}/${getSelection()?.isCollapsed}, viewport=${root.clientHeight}, scroll=${root.scrollTop}, document focus=${document.hasFocus()}, errors=${app.errors.join(',')}`);
   await frame();
  }
 };
 const emit=()=>{snapshot.revision++;window.dispatchEvent(new Event('conversation-reset'));};
 const message=(id,text,extra={})=>({kind:'assistant',id,text,seenAt:1700000000000000,turnKey:'sample',status:'completed',artifacts:[],...extra});
 const wrap=body=>`<a2ui>\n${body}\n</a2ui>`;
 const form='$/answer = ""\n$/check = false\nroot = Form(child=Column([TextField("建议",$/answer),CheckBox("已核对",$/check)]),title="第 13 项 · 确认行程")';
 const tabs='$/options = []\nroot = Card(Column([t,t,picker]))\nt = Tabs([{title:"介绍",child:intro},{title:"偏好",child:picker}])\nintro = Text("第 14 项 · 选择路线")\npicker = ChoicePicker(label="路线",variant="mutuallyExclusive",filterable=true,options=[{label:"北门",value:"north"},{label:"东门",value:"east"}],value=$/options)';
 const report=Array.from({length:count},(_,i)=>{
  const title=`第 ${i+1} 项`;
  const body=i===12 ? form : i===13 ? tabs : i%4===0 ? `root = Card(Column([Text("${title} · 记录","title"),Text("${'沿湖骑行，查看当天的天气与路线。'.repeat(i < 12 ? 80 : 26)}")]))` :
   i%4===1 ? `root = LineChart(title="${title} · 里程",categories=[1,2,3,4,5],values=[3,6,5,7,8])` : `root = Card(Text("${title} · 简短说明"))`;
  return `**行程 ${i+1}**\n\n${wrap(body)}`;
 }).join('\n\n');
 const earlier=message('attachment','行程文件',{artifacts:[{id:'owned-'+count,name:'行程.a2ui',a2ui:true}]});
 const summary={surface,count,failures:[],peakMounted:0,peakVisible:0,drift:{}};
 const check=(pass,label)=>{if(!pass)summary.failures.push(label);};
 const gap=()=>root.scrollHeight-root.clientHeight-root.scrollTop;
 const y=node=>node.getBoundingClientRect().top-root.getBoundingClientRect().top;
 const following=()=>root.hasAttribute('data-following');
 const samples=[];
 const sample=async (phase,measure,action=()=>{},n=10)=>{
  const values=[];
  for(let i=0;i<n;i++) {
   await frame();
   values.push(measure());
   action(i);
  }
  const peak=Math.max(...values.map(Math.abs));
  samples.push({phase,values});summary.drift[phase]=peak;
  check(peak<=1.5,`${phase} drift ${peak}px`);
 };
 const scroll=target=>{
  root.dispatchEvent(new WheelEvent('wheel',{deltaY:target-root.scrollTop,bubbles:true}));
  root.scrollTop=target;
 };
 const jumps=[];
 let recordJump;
 const jump=async (i,offset=0)=>{
  const el=cards[i], before=cards[i-1];
  const start=performance.now();
  const events=[];
  const record=event=>events.push({event,scroll:root.scrollTop,top:y(el)});
  let scrolled;
  const onScroll=()=>{scrolled=root.scrollTop;record('scroll');};
  root.addEventListener('scroll',onScroll);
  record('input');
  scroll(root.scrollTop+y(el)-offset);
  // Keep the first landing, including the browser's clamp at the tail.
  // Never re-aim the jump or discard a frame while neighbors are mounting.
  const landing=y(el), tail=Math.abs(gap())<=1;
  const values=[];
  recordJump=()=>values.push(tail ? gap() : y(el)-landing);
  record('landing');
  await frame();
  await wait(()=>el.querySelector('.chat-a2ui-surface'),`mount ${i+1}`);
  await frame();
  const visible=()=>y(el)<root.clientHeight && y(el)+el.offsetHeight>0;
  check(visible(),`jump missed card ${i+1}`);
  // Visible cards commit before the transition that mounts their neighbors.
  // The preceding slot witnesses that batch. Its measured height and the
  // scroll event at the compensated position must precede the next input.
  const measured=node=>node.firstElementChild &&
   node.style.getPropertyValue('--card-height')===`${node.getBoundingClientRect().height}px`;
  await wait(()=>scrolled===root.scrollTop && measured(el) && (!before || measured(before)),
   `layout after jump to ${i+1}`);
  record('layout');
  root.removeEventListener('scroll',onScroll);
  recordJump=undefined;
  const peak=Math.max(...values.map(Math.abs));
  jumps.push({card:i+1,tail,events,values});
  check(peak<=1.5,`jump to card ${i+1} drift ${peak}px`);
  check(visible(),`lost card ${i+1} after layout`);
  return performance.now()-start;
 };
 const reads=app.reads, sends=app.sends;
 let releaseFile,releasePage,releaseReceipt;
 app.file=new Promise(resolve=>releaseFile=resolve);
 app.page=new Promise(resolve=>releasePage=resolve);
 app.receipt=new Promise(resolve=>releaseReceipt=resolve);
 snapshot.hasEarlier=true;
 snapshot.items=[message('short',wrap('root = Text("第一段")')+'\n\n'+wrap('root = Text("第二段")'))];
 emit();
 await wait(()=>query('[data-message-id="short"]')?.querySelectorAll('.chat-a2ui-surface').length===2,'short reply');
 scroll(root.scrollHeight);await frame();
 const start=performance.now();
 snapshot.items=[earlier,message(reportID,report,{status:'inProgress'})];emit();
 await wait(()=>slots().length===count && slots().at(-1).querySelector('.chat-a2ui-surface'),'stream tail');
 summary.tailMs=Math.round(performance.now()-start);
 const cards=slots(),last=cards.at(-1).firstElementChild;
 await wait(()=>following() && Math.abs(gap())<=1,'initial tail');
 await sample('following',gap,i=>{
  if(i===1)last.style.paddingTop='237px';
  if(i===4)last.style.paddingTop='';
  if(i===6){snapshot.items[1]=message(reportID,report+'\n\n报告完毕');emit();}
 },16);
 await wait(()=>root.textContent.includes('报告完毕'),'completed');
 check(cards.at(-1).firstElementChild===last,'closed stream surface replaced');
 check(!query('.chat-a2ui-failure') && last.textContent.includes(`第 ${count} 项`),'tail not readable');
 summary.initialMounted=query(row).querySelectorAll('.chat-a2ui-surface').length;
 check(summary.initialMounted<count && !cards[0].firstElementChild && app.reads===reads,'far cards or file loaded eagerly');
 let run=true;
 const intervals=[];
 let prior=performance.now();
 function measure(time){
  recordJump?.();
  intervals.push(time-prior);prior=time;
  const visible=cards.filter(el=>y(el)<root.clientHeight && y(el)+el.offsetHeight>0);
  summary.peakVisible=Math.max(summary.peakVisible,visible.length);
  summary.peakMounted=Math.max(summary.peakMounted,root.querySelectorAll('.chat-a2ui-surface').length);
  if(run)requestAnimationFrame(measure);
 }
 requestAnimationFrame(measure);
 const travel=[];
 for (const i of [1,count-3,Math.floor(count/2),2,12]) travel.push(await jump(i));
 await wait(()=>!following() && cards[12].querySelector('input[type=text]'),'reading form');
 const tabsInCard=()=>[...cards[13].querySelectorAll('[role=tab][aria-selected=true]')].map(el=>el.textContent);
 const filters=()=>[...cards[13].querySelectorAll('input[type=search]')];
 await wait(()=>tabsInCard().join('/')==='介绍/介绍','repeated tabs');
 cards[13].querySelectorAll('[role=tab]')[1].click();
 await wait(()=>filters().length===2,'repeated filters');
 for (const [index,filter] of filters().entries()) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(filter,index ? '东' : '北');
  filter.dispatchEvent(new Event('input',{bubbles:true}));
 }
 const independentControls=()=>tabsInCard().join('/')==='偏好/介绍' && filters().map(el=>el.value).join('/')==='北/东';
 await wait(independentControls,'independent tab and filter edits');
 cards[13].querySelector('input[type=radio]').click();
 const field=cards[12].querySelector('input[type=text]');
 const checkBox=cards[12].querySelector('input[type=checkbox]');
 checkBox.click();field.focus({preventScroll:true});
 Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(field,'保留选择和草稿');
 field.dispatchEvent(new Event('input',{bubbles:true}));
 await frame();
 await wait(()=>field.value==='保留选择和草稿' && checkBox.checked,'input accepted');
 field.setSelectionRange(1,4);
 check(document.activeElement===field && field.selectionStart===1 && field.selectionEnd===4,'selection setup');
 await jump(0);
 check(field===document.activeElement && field.selectionStart===1 && field.selectionEnd===4,
  `lost focused selection (connected ${field.isConnected}, active ${document.activeElement?.className}, selection ${field.selectionStart}-${field.selectionEnd})`);
 root.focus({preventScroll:true});
 check(document.activeElement===root,'failed to move focus to history');
 check(document.hasFocus(),'browser did not send native focus events');
 await wait(()=>!cards[12].firstElementChild && !cards[13].firstElementChild,'unmount unfocused form and repeated controls');
 await jump(12);
 const formSlot=cards[12];
 const restored=()=>formSlot.querySelector('input[type=text]')?.value==='保留选择和草稿' && formSlot.querySelector('input[type=checkbox]')?.checked;
 check(restored() && !field.isConnected,'form draft not restored after eviction');
 await wait(()=>cards[13].querySelector('.chat-a2ui-surface'),'remount repeated controls');
 await frame();
 check(independentControls(),`repeated control drafts changed: ${tabsInCard()} / ${filters().map(el=>el.value)}`);
 check(cards[13].querySelector('input[type=radio]')?.checked,'shared choice not restored');
 const anchor=cards[12];
 scroll(root.scrollTop+y(anchor)+3);await frame();await frame();
 const base=y(anchor);
 check(Math.abs(base+3)<=1 && anchor.matches(':not(:empty)'),'form anchor not visible');
 await wait(()=>cards[10].querySelector('.chat-a2ui-surface'),'above ready');
 const above=cards[10].querySelector('.chat-a2ui-surface');
 await sample('above',()=>y(anchor)-base,i=>{if(i===1)above.style.height='416px';if(i===6)above.style.height='';},13);
 let moved=0;
 await sample('moving',()=>y(anchor)-base+moved,i=>{
  const step=i<8 ? 9 : i<16 ? -9 : 0;
  if(step){moved+=step;scroll(root.scrollTop+step);}
  if(i===2)above.style.paddingTop='133px';
  if(i===11)above.style.paddingTop='';
 },20);
 await sample('width',()=>y(anchor)-base,i=>{
  if(i===1)root.style.width='362px';
  if(i===9){check(root.clientWidth<=362 && root.scrollWidth<=root.clientWidth+1,'narrow layout overflow');root.style.width='';}
 },18);
 await sample('append',()=>y(anchor)-base,i=>{if(i===1){snapshot.items.push(message('new','收到新的消息。'));emit();}},13);
 check(!following() && !!document.querySelector('.new-messages'),'append took over scroll');
 // Hold the same paragraph across real unloading and re-entry above it.
 const back=cards[10].firstElementChild;
 await jump(0);await wait(()=>app.reads>reads,'near file read');
 if(count===100){await jump(85);await wait(()=>!cards[10].firstElementChild,'far card release');}
 // Start recording with the measured placeholder still empty, before IO
 // delivers the first notification. A one-frame flash fails this test.
 check(!anchor.firstElementChild,'form did not leave the viewport');
 scroll(root.scrollTop+y(anchor)+3);
 const returned=y(anchor);
 check(Math.abs(returned+3)<=1,'placeholder not at the viewport edge');
 await sample('return',()=>y(anchor)-returned,undefined,18);
 await wait(()=>cards[10].firstElementChild && restored(),'above remount');
 check(count!==100 || cards[10].firstElementChild!==back,'card never remounted');
 // Near the end, a transient collapse during eviction can pull the
 // viewport back by several screens without changing the final height.
 // Leave room below the landing so following cannot mask the rollback.
 if(count===100) {
  await jump(0);
  await jump(96,40);
  check(!following() && Math.abs(y(cards[96])-40)<=1.5,'lost near-tail reading position');
 }
 await jump(0);scroll(0);await frame();await frame();
 query('.history-pagination button').click();
 await jump(2);scroll(root.scrollTop+y(cards[2])+2);await frame();await frame();
 const reading=y(cards[2]);
 check(Math.abs(reading+2)<=1,'reading anchor not at viewport edge');
 await sample('attachment',()=>y(cards[2])-reading,i=>{if(i===1)releaseFile();},14);
 await wait(()=>query('.chat-a2ui-file .chat-a2ui-surface'),'file ready');
 await sample('prepend',()=>y(cards[2])-reading,i=>{if(i===1){
  snapshot.items.unshift(message('older',wrap('root = Card(Text("更早的内容"))')));snapshot.hasEarlier=false;releasePage();emit();
 }},18);
 check(!!query('[data-message-id=older]') && app.reads===reads+1 && !following(),'history or file read identity');
 await jump(12);await wait(restored,'restored form after paging');
 if(surface==='desktop') {
  const editor=formSlot.querySelector('input[type=text]');
  window.dispatchEvent(new Event('history-close'));
  await wait(()=>!query('.chat-a2ui-surface:not([hidden])') && !cards[13].firstElementChild,'release temporary views on hide');
  window.dispatchEvent(new CustomEvent('history-open',{detail:{preservePosition:true}}));
  await wait(()=>restored() && cards[13].querySelector('[role=tab]')?.getAttribute('aria-selected')==='true','saved form survives hide, temporary tab resets');
  check(editor===formSlot.querySelector('input[type=text]'),'hide replaced saved form editor');
 }
 const submit=()=>formSlot.querySelector('.chat-a2ui-submit');
 if(surface==='desktop') {
  await wait(()=>submit() && !submit().disabled,'form ready');submit().click();
  await wait(()=>app.sends===sends+1 && following(),'sending');
  await jump(0);await wait(()=>!formSlot.firstElementChild,'unmount sending form');
  // Catch even a single commit of editable fields while the original request
  // is pending, or a submit button flashing back after acceptance.
  const restoredState=new MutationObserver(()=>{
   const editor=formSlot.querySelector('input[type=text]');
   if(editor)check(pending ? editor.disabled && submit()?.disabled : !submit(),'stale submission state on remount');
  });
  let pending=true;
  restoredState.observe(formSlot,{childList:true});
  await jump(12);check(submit()?.disabled && restored(),'pending form unfrozen');
  releaseReceipt();await wait(()=>!submit() && formSlot.querySelector('[role=status]'),'accepted');
  pending=false;
  await jump(0);await jump(12);check(!submit() && app.sends===sends+1,'submission replay');
  restoredState.disconnect();
  await wait(()=>root.querySelectorAll('.message-row.user').length===1,'one confirmed message');
 }else check(submit()?.disabled && app.sends===sends,'Web submission enabled');
 scroll(root.scrollHeight);await wait(()=>following() && Math.abs(gap())<=1,'resume following');
 await sample('resumed',gap,undefined,12);
 run=false;intervals.sort((a,b)=>a-b);
 summary.frames=intervals.length;summary.p95Ms=+intervals[Math.floor(intervals.length*.95)].toFixed(1);
 summary.maxJumpMs=Math.round(Math.max(...travel));
 check(summary.peakMounted<=summary.peakVisible+26,'unbounded mounts');
 check(summary.maxJumpMs<500,'slow jump to visible surface');
 check(!app.errors.length,app.errors.join(', '));
 return {summary,samples,travel,jumps};
}

// Leave the tail before the preceding cards have ever been measured. Follow
// the same visible slot through each wheel step and the resulting mount batch.
export async function exerciseUpward() {
 const {snapshot} = window.fixture;
 const root = document.querySelector('.chat-scroll');
 const frame = () => new Promise(requestAnimationFrame);
 const y = el => el.getBoundingClientRect().top - root.getBoundingClientRect().top;
 const following = () => root.hasAttribute('data-following');
 const atTail = () => following() && Math.abs(root.scrollHeight-root.clientHeight-root.scrollTop) <= 1;
 const text = Array.from({length:100}, (_,i) => {
  const body = i%2 ? `root = Card(Text("第 ${i+1} 项 · 矮卡片"))` :
   `root = Card(Column([Text("第 ${i+1} 项 · 超高卡片","title"),Text("${'高度远超 160px 占位符的未测量内容。'.repeat(35)}")]))`;
  return `**段落 ${i+1}**\n\n<a2ui>\n${body}\n</a2ui>`;
 }).join('\n\n');
 const emit = () => { snapshot.revision++; window.dispatchEvent(new Event('conversation-reset')); };
 const scroll = deltaY => {
  root.dispatchEvent(new WheelEvent('wheel',{deltaY,bubbles:true}));
  root.scrollTop += deltaY;
 };
 const wait = async (condition, label) => {
  const end = performance.now()+8000;
  while (!condition()) {
   if (performance.now()>end) throw Error('Upward scroll timeout: '+label);
   await frame();
  }
 };
 snapshot.items = [{kind:'assistant',id:'upward',text,status:'completed',turnKey:'u1',seenAt:1700000000000000,artifacts:[]}];
 emit();
 const slots = () => [...root.querySelectorAll('.message > .markdown-body > .chat-a2ui-slot')];
 await wait(()=>slots().length===100 && slots().at(-1).querySelector('.chat-a2ui-surface') && atTail(),'initial tail');
 for (let i=0;i<20;i++) await frame();
 const cards = slots();
 const unmeasured = cards.filter(el=>!el.style.getPropertyValue('--card-height')).length;
 if (!unmeasured || !atTail()) throw Error('Expected a partially measured reply at the tail');
 const steps = [];
 for (let i=0;i<320 && root.scrollTop>2;i++) {
  const anchor = cards.find(el=>y(el)+el.offsetHeight>4 && y(el)<root.clientHeight);
  if (!i && !anchor) throw Error('Initial visible slot missing');
  const delta = Math.max(-320,-root.scrollTop);
  const expected = anchor && y(anchor)-delta;
  scroll(delta);
  await frame();
  if (following()) throw Error('Upward input did not pause following');
  if (anchor) {
   const error = Math.abs(y(anchor)-expected);
   steps.push({index:cards.indexOf(anchor),error});
   if (error>1.5) throw Error(`Upward step ${i}, slot ${cards.indexOf(anchor)} drifted ${error}px`);
  }
 }
 if (!steps.length || root.scrollTop>2) throw Error('Did not reach the first card');
 scroll(root.scrollHeight);
 await wait(atTail,'resume following');
 snapshot.items[0].text += '\n\n后续内容';
 emit();
 await wait(()=>root.textContent.includes('后续内容') && atTail(),'follow new content');
 return {unmeasured,first:steps[0],steps:steps.length,peak:Math.max(...steps.map(s=>s.error)),following:following()};
}
