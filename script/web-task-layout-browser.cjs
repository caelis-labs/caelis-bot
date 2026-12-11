// Run against script/input-menu-preview.mjs. Built UI behavior with synthetic HTTP responses.
async page=>{
 const base=new URL(page.url()).origin,errors=[],out='output/playwright/web-workbench-fixture';
 const check=(value,message)=>{if(!value)throw Error(message)};
 page.on('pageerror',e=>errors.push(e.message));
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,r])=>[r.path,name.split('.').at(-1)]));
 await page.addInitScript({content:source.replace('export const Call=','window.fixtureCall=')});
 const fixed=Date.parse('2026-11-30T12:00:00Z'),hour=60*60*1000;
 const time=offset=>new Date(fixed+offset).toISOString();
 await page.clock.setFixedTime(new Date(fixed));
 const task={createdAt:time(-72*hour),lastActivityAt:time(-120000),id:'task-report',title:'统一测试报告时间格式：核对公开资料跨时区时间戳和历史归档兼容性',status:'completed',machine:'peer',machineName:'fedora',runtime:'caelis',execution:{model:'codex/gpt-6.2-sol'},modelProvider:'openai'};
 const legacy={id:'task-legacy',title:'旧版任务记录',status:'completed'};
 const running={id:'task-running',title:'检查回归测试',status:'running',createdAt:time(-80*hour)};
 const approval={id:'approval',title:'核对访问权限',status:'awaiting_approval',createdAt:time(-60*hour)};
 const input={id:'input',title:'确认报告口径',status:'completed',awaitingInput:true,createdAt:time(-70*hour)};
 const failed={id:'failed',title:'生成草稿报告',status:'failed',lastActivityAt:time(-180000)};
 const cancelled={id:'cancelled',title:'检查旧文档',status:'canceled',lastActivityAt:time(-240000)};
 const boundary={id:'boundary',title:'核对 24 小时临界记录',status:'completed',lastActivityAt:time(-24*hour)};
 const older={id:'older',title:'归档上周的测试',status:'completed',lastActivityAt:time(-24*hour-1)};
 const resumed={id:'resumed',title:'续跑旧任务',status:'completed',createdAt:time(-90*hour)};
 const blocked={id:'blocked',title:'等待原生审批',status:'running',awaitingInput:true,lastActivityAt:time(-10000)};
 const unknown={id:'unknown',title:'核对远端执行状态',status:'unknown',lastActivityAt:time(-20000)};
 const unconfirmed={id:'unconfirmed',title:'等待原始回执',status:'unknown',outcome:'unknown',lastActivityAt:time(-30000)};
 const unconfirmedDone={id:'unconfirmed-done',title:'等待完成回执',status:'completed',outcome:'unconfirmed',lastActivityAt:time(-35000)};
 const pending={id:'pending',title:'等待 Worker 启动',status:'pending',lastActivityAt:time(-40000)};
 const mixed=[running,approval,input,failed,cancelled,blocked,unknown,unconfirmed,unconfirmedDone,pending];
 const tasks=[task,legacy,boundary,older,resumed,...mixed];
 const manyCompleted=Array.from({length:16},(_,i)=>({id:'completed-'+i,title:'近期回归记录 '+String(i+1).padStart(2,'0'),status:'completed',lastActivityAt:time(-360000-i*300000)}));
 const moreRunning=Array.from({length:9},(_,i)=>({id:'running-'+i,title:'正在运行 '+String(i+1).padStart(2,'0'),status:'working',outcome:'unconfirmed',createdAt:time(-72*hour-i*1000)}));
 const activity=task=>Date.parse(task.lastActivityAt??task.createdAt??'')||0;
 const row=(id,kind,text,extra={})=>({id,historyId:id,kind,text,status:'completed',turnKey:'second-turn',...extra});
 const items=[
  row('earlier-user','user','先确认报告的时间格式。',{turnKey:'first-turn'}),
  row('earlier-answer','assistant','目前报告使用系统时区。',{turnKey:'first-turn',workerPhase:'final_answer'}),
  row('request','user','改为 UTC，补跨时区测试。'),
  row('summary','reasoningSummary','先定位格式化入口，再覆盖夏令时边界。'),
  row('commentary','assistant','我先读时间格式器，并检查现有测试。',{workerPhase:'commentary'}),
  row('read','tool','',{workerTool:{kind:'read',title:'report.ts',output:'export function formatReport(date: Date) { … }'}}),
  row('search','tool','',{workerTool:{kind:'search',title:'timezone.spec.ts'}}),
  row('commentary2','assistant','定位到格式化入口，现在运行跨时区回归。',{workerPhase:'commentary'}),
  row('edit','tool','',{workerTool:{kind:'edit',title:'report.ts',diffs:[{path:'report.ts',patch:'- localTime(date)\n+ date.toISOString()'}]}}),
  row('command','tool','',{workerTool:{kind:'execute',title:'npm test -- timezone',output:'PASS  timezone.spec.ts\n  ✓ keeps UTC across summer and winter offsets\n  12 tests passed'}}),
  row('failed-command','tool','',{status:'failed',workerTool:{kind:'execute',title:'npm test -- missing-suite',output:'Fixture error: suite not found',exitCode:2}}),
  row('final','assistant','报告已统一输出 UTC，跨时区测试全部通过。\n\n'+Array.from({length:9},(_,i)=>`检查记录 ${i+1}：原始字段和列顺序保持不变，验证涵盖夏令时切换及跨日边界。`).join('\n\n'),{workerPhase:'final_answer'}),
 ];
 let hiddenOnly=false,listFails=false;
 const sends=[];
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname,args=route.request().postDataJSON()?.args??[];
  const selected=tasks.find(t=>t.id===args[0]),json=value=>route.fulfill({json:{value}});
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'synthetic',version:'FIXTURE-worker-workbench',capabilities:{web:true}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(path==='/api/v1/tasks/worker-list')return listFails?route.fulfill({status:503,json:{error:'read_unavailable'}}):json((hiddenOnly?[legacy,older,approval,input,failed,cancelled,blocked,unknown,unconfirmed,unconfirmedDone,pending]:tasks).toSorted((a,b)=>activity(b)-activity(a)));
  if(path==='/api/v1/tasks/worker-updates')return route.fulfill({json:{value:null}});
  if(path==='/api/v1/tasks/worker-observation')return json({
   task:{...selected,status:selected===legacy?'failed':selected?.status,statusCurrent:true},
   items:selected===task?items:[],canContinue:selected===task,revision:'fixture',
   pendingFollowup:selected===running?'fixture-pending-receipt':undefined,
   followupReceipt:selected===running?{id:'fixture-pending-receipt',outcome:'unknown'}:undefined,
  });
  if(path==='/api/v1/tasks/worker-continue'){
   sends.push(args);
   return json({id:args[1],outcome:'accepted'});
  }
  if(path==='/api/v1/tasks/worker-conversation'||path==='/api/v1/tasks/worker-history')return json({status:selected?.status,messages:selected===legacy?[{id:'legacy-reply',role:'assistant',text:'旧记录仍可阅读。'}]:[]});
  const method=names[path];
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const value=await page.evaluate(async({method,args})=>window.fixtureCall.ByName(method,...args),{method,args});
  const snapshot=value?.snapshot||value;
  if(Array.isArray(snapshot?.items))for(const entry of [legacy,task])snapshot.items.push({id:'card-'+entry.id,kind:'assistant',text:entry.title,task:{id:entry.id,title:entry.title,status:entry.status},status:'completed',artifacts:[]});
  return json(value);
 });
 await page.setViewportSize({width:1360,height:900});
 await page.goto(base+'/web.html#/chat');
 const toggle=page.locator('.desktop-split-toggle'),pane=page.locator('.desktop-worker-pane'),chat=page.locator('.desktop-chat-pane');
 const scroll=pane.locator('.worker-chat-scroll'),composer=pane.locator('textarea');
 const card=chat.locator('.task-message-action').filter({hasText:task.title});
 await card.waitFor();
 const mainBottom=()=>page.waitForFunction(()=>{
  const el=document.querySelector('.chat-scroll');
  return el.hasAttribute('data-following')&&Math.abs(el.scrollHeight-el.clientHeight-el.scrollTop)<=1;
 });
 await mainBottom();
 await toggle.click();
 const rows=pane.locator('.desktop-worker-row');
 const taskRow=entry=>rows.filter({hasText:entry.title});
 const expectRows=async expected=>{
  await page.waitForFunction(expected=>JSON.stringify([...document.querySelectorAll('.desktop-worker-row strong')].map(el=>el.textContent))===JSON.stringify(expected),expected.map(entry=>entry.title));
 };
 await expectRows([running,task,boundary]);
 check(await pane.getByRole('heading').count()===1&&await pane.getByRole('button',{name:/查看全部历史|返回近期任务/}).count()===0,'the list still has extra sections or history controls');
 check(await taskRow(running).locator('.desktop-worker-machine').count()===0,'local work has a machine badge');
 await page.clock.setFixedTime(new Date(fixed+1));
 await expectRows([running,task]);
 // The original owner can report a live ACP turn while its input receipt is
 // pending. Leave the old activity timestamp in place until native activity arrives.
 resumed.status='running';
 resumed.outcome='unknown';
 await expectRows([running,resumed,task]);
 await taskRow(resumed).getByRole('img',{name:'运行中',exact:true}).waitFor();
 await toggle.click();
 await pane.waitFor({state:'hidden'});
 await toggle.click();
 await expectRows([running,resumed,task]);
 await page.reload();
 await toggle.waitFor();
 if(await toggle.getAttribute('aria-expanded')==='false')await toggle.click();
 await expectRows([running,resumed,task]);
 resumed.lastActivityAt=time(1);
 await expectRows([resumed,running,task]);
 resumed.status='completed';
 resumed.outcome='accepted';
 await expectRows([running,resumed,task]);
 tasks.push(...manyCompleted);
 await expectRows([running,resumed,task,...manyCompleted.slice(0,5)]);
 await page.screenshot({path:out+'/task-list-compact-wide.png'});
 const divider=page.getByRole('separator');
 await page.setViewportSize({width:810,height:850});
 await divider.press('End');
 await page.emulateMedia({colorScheme:'dark'});
 await page.waitForFunction(()=>document.documentElement.dataset.mode==='dark');
 const badgeLayout=await taskRow(task).evaluate(row=>{
  const title=row.querySelector('strong'),badge=row.querySelector('.desktop-worker-machine'),state=row.querySelector('.desktop-worker-row-state');
  const t=title.getBoundingClientRect(),b=badge.getBoundingClientRect(),s=state.getBoundingClientRect();
  return {badge:badge.textContent,width:row.closest('.desktop-worker-pane').clientWidth,
   truncated:title.scrollWidth>title.clientWidth,badgeFits:badge.scrollWidth<=badge.clientWidth,
   aligned:Math.abs(t.top+t.height/2-b.top-b.height/2)<=1,
   withinRow:t.right<b.left&&b.right<s.left&&row.getBoundingClientRect().right<=innerWidth,
   palette:getComputedStyle(badge).backgroundColor,
  };
 });
 check(badgeLayout.badge==='fedora'&&badgeLayout.width>=320&&badgeLayout.width<390&&badgeLayout.truncated&&badgeLayout.badgeFits&&badgeLayout.aligned&&badgeLayout.withinRow&&badgeLayout.palette!=='rgba(0, 0, 0, 0)',JSON.stringify(badgeLayout));
 await page.screenshot({path:out+'/task-list-compact-split-dark.png'});
 tasks.push(...moreRunning);
 await expectRows([...moreRunning,running]);
 tasks.splice(tasks.length-moreRunning.length,moreRunning.length);
 await expectRows([running,resumed,task,...manyCompleted.slice(0,5)]);
 await page.setViewportSize({width:1360,height:900});
 await divider.press('Home');
 await page.emulateMedia({colorScheme:'light'});
 await divider.press('ArrowLeft');
 await mainBottom();
 await page.setViewportSize({width:700,height:900});
 await chat.waitFor({state:'hidden'});
 await toggle.click();
 await chat.waitFor();
 await mainBottom();
 await page.setViewportSize({width:1360,height:900});
 await chat.locator('.chat-scroll').hover({position:{x:44,y:80}});
 await page.mouse.wheel(0,-300);
 await page.waitForFunction(()=>!document.querySelector('.chat-scroll').hasAttribute('data-following'));
 const readingTop=await chat.locator('.chat-scroll').evaluate(el=>el.scrollTop);
 await page.evaluate(()=>window.fixtureStreamSnapshot({id:'main-layout-reply',text:'Synthetic new reply. '.repeat(40),status:'completed'}));
 await chat.locator('[data-message-id="main-layout-reply"]').waitFor();
 check(Math.abs(await chat.locator('.chat-scroll').evaluate(el=>el.scrollTop)-readingTop)<=1,'new Web chat reply moved the reader');
 await chat.locator('.new-messages').click();
 await mainBottom();
 const taskTab=pane.getByRole('tab',{name:task.title,exact:true});
 await card.click();await taskTab.waitFor();
 await card.click();check(await pane.isVisible(),'task card toggled closed');
 await taskTab.hover();
 const tooltip=pane.getByRole('tooltip');
 await tooltip.getByText('模型：codex/gpt-6.2-sol',{exact:true}).waitFor();
 await page.mouse.move(4,90);
 await pane.locator('.worker-turn-process > button').last().click();
 const groups=pane.locator('.worker-tool-group > button');
 await groups.nth(1).waitFor();
 check(await groups.count()===2,'intermediate message failed to split tool groups');
 check(await groups.locator('.worker-tool-state').count()===0,'operation failure marked the tool group');
 check(await pane.locator('.worker-run-failed').count()===0,'operation failure looked like a task failure');
 await groups.last().click();
 const command=pane.getByRole('button',{name:/^npm test -- timezone/});
 await command.click();
 await pane.locator('.worker-tool-output').getByText(/12 tests passed/).waitFor();
 await pane.getByRole('button',{name:/^npm test -- missing-suite.*操作失败/}).click();
 await pane.locator('.worker-tool-output').getByText('Fixture error: suite not found',{exact:true}).waitFor();
 check((await pane.locator('.worker-exit-code').innerText()).includes('2'),'failed operation lost its exit code');
 await pane.getByRole('textbox',{name:`回复「${task.title}」`,exact:true}).waitFor();
 check(await composer.inputValue()===''&&await composer.getAttribute('placeholder')===null,'empty Worker editor paints a placeholder');
 await composer.fill('仅发送给报告任务的草稿');
 const fitsViewport=()=>page.evaluate(()=>['.desktop-chat-toolbar','.worker-compose'].every(selector=>{
  const box=document.querySelector(selector)?.getBoundingClientRect();
  return box&&box.top>=0&&box.bottom<=innerHeight;
 }));
 check(await fitsViewport(),'fixture banner crops toolbar or composer');
 const width=()=>scroll.evaluate(n=>n.getBoundingClientRect().height);
 const before=await width();
 await scroll.evaluate(n=>{n.scrollTop=0});
 const latest=pane.getByRole('button',{name:'回到最新',exact:true});
 await latest.waitFor();check(await width()===before,'latest button resized the reading region');
 const l=await latest.boundingBox(),s=await scroll.boundingBox();
 check(Math.abs(l.x+l.width/2-s.x-s.width/2)<2&&l.width===l.height,'latest control is not a centered circle');
 check(!(await latest.textContent()).trim(),'latest has visible text');
 await page.screenshot({path:out+'/wide-timeline.png'});
 await latest.press('Enter');
 await latest.waitFor({state:'hidden'});
 check(await width()===before&&await scroll.evaluate(n=>n.scrollHeight-n.clientHeight-n.scrollTop<=2),'latest did not scroll to bottom');

 const newTab=pane.locator('.worker-tab-add');
 await newTab.click();
 await pane.getByRole('img',{name:'运行中',exact:true}).waitFor();
 await chat.locator('.task-message-action').filter({hasText:legacy.title}).click();
 await pane.locator('.worker-turn-terminal, .worker-run-failed').waitFor();
 await pane.locator('.worker-turn-process > button').click();
 await pane.getByText('旧记录仍可阅读。').waitFor();
 await pane.getByRole('tab',{name:legacy.title,exact:true}).hover();
 check(await tooltip.innerText()===legacy.title,'legacy record invented provider or model');
 await newTab.click();
 await pane.getByRole('heading',{name:'任务',exact:true}).waitFor();
 await taskRow(task).click();
 await composer.waitFor();
 check(await composer.inputValue()==='仅发送给报告任务的草稿','task switch lost draft');
 await page.setViewportSize({width:420,height:850});
 await page.emulateMedia({colorScheme:'dark'});
 await page.waitForFunction(()=>document.documentElement.dataset.mode==='dark');
 await chat.waitFor({state:'hidden'});
 await scroll.hover();
 await page.mouse.wheel(0,-2000);
 await latest.waitFor();
 check(!await chat.isVisible()&&await toggle.getAttribute('aria-label')==='返回聊天','narrow navigation did not switch');
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'narrow horizontal overflow');
 check(await fitsViewport(),'narrow banner crops toolbar or composer');
 await page.screenshot({path:out+'/narrow-dark.png'});
 await toggle.click();await pane.waitFor({state:'hidden'});await card.waitFor();
 await toggle.press('Enter');await composer.waitFor();
 check(await composer.inputValue()==='仅发送给报告任务的草稿','narrow toggle lost draft');
 await composer.press('Enter');
 await page.waitForFunction(()=>document.querySelector('.worker-compose textarea')?.value==='');
 check(sends.length===1&&sends[0][0]===task.id&&sends[0][2]==='仅发送给报告任务的草稿','draft did not reach its original task once');
 await newTab.click();
 await taskRow(task).waitFor();
 check(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'narrow list overflows horizontally');
 await page.screenshot({path:out+'/task-list-recent-narrow-dark.png'});
 await pane.getByRole('button',{name:/检查回归测试/}).click();
 await pane.locator('.worker-receipt-check').waitFor();
 check(await pane.locator('.worker-run-failed').count()===0,'pending receipt looked like a task failure');
 listFails=true;await newTab.click();
 await pane.locator('.desktop-worker-list-scroll .text-action').waitFor();
 listFails=false;hiddenOnly=true;
 await pane.locator('.desktop-worker-list-scroll .text-action').click();
 await pane.getByText('暂无运行中或最近完成的任务',{exact:true}).waitFor();
 check(!errors.length,errors.join('\n'));
 return {mainChatSplitAndReturn:true,orderedGroups:2,expandedOutput:true,operationFailure:true,terminalFailure:true,pendingReceipt:true,
  blankNamedComposer:true,originalDraftTarget:true,latestCenterAndHeight:true,narrowToggle:true,oldRecord:true,listRetry:true,recentActivity:true,rollingBoundary:true,oldTaskResumed:true,mixedStates:true,softTarget:8,allTenRunning:true,narrowMachineBadge:badgeLayout,hiddenOnlyEmpty:true,errors};
}
