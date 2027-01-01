// Playwright run-code against script/input-menu-preview.mjs. Use ?locale=en
// or ?locale=zh-CN. Append &commands for the command runs. All data is synthetic.
async page=>{
 // WebKit on macOS uses Option+Tab to include buttons in keyboard navigation.
 const tabKey=page.context().browser()?.browserType().name()==='webkit'?'Alt+Tab':'Tab';
 const {origin,searchParams}=new URL(page.url());
 const zh=searchParams.get('locale')==='zh-CN',locale=zh?'zh-CN':'en';
 const check=(ok,reason)=>{if(!ok)throw Error(reason)};
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const [now,today,yesterday]=await page.evaluate(()=>[new Date(2026,0,1,16),new Date(2026,0,1,15,44,57),new Date(2025,11,31,15,44,57)].map(date=>date.toISOString()));
 await page.clock.setFixedTime(new Date(now));
 const tasks=['caelis','codex','antigravity'].map((runtime,i)=>({
  id:'fixture-'+i,runtime,status:'running',statusCurrent:true,
  title:(zh?['核对项目进度与测试结果','整理变更记录','归档报告']:['Review project progress and test results','Review changes','Archive reports'])[i],
  lastActivityAt:i?today:yesterday,
  ...(!i?{machine:'peer',machineName:'Studio Mac'}:{}),
  modelName:'gpt-6.3-astra',execution:{effort:'high'},
 }));
 // Replay the same marker through the native harness, foreign backends and
 // an ACP relay. Only the first task may use native display semantics.
 tasks.push({...tasks[2],id:'fixture-relay',runtime:'caelis',modelSelector:'acp:antigravity:0123456789abcdef',title:zh?'检查代理结果':'Check relay results'});
 const content=Array.from({length:35},(_,i)=>'PASS  sample-'+(i+1)).join('\n');
 const row=(id,workerTool,status='completed')=>({id,turnKey:'turn',kind:'activity',text:'',workerTool,status});
 const items=[
  {id:'input',turnKey:'turn',kind:'user',text:zh?'核对最新的测试结果。':'Check the latest test results.',status:'completed'},
  {...row('compact'),activity:{kind:'compact'}},
  row('script',{title:'js_exec',kind:'execute',caelis:{action:'script',file:'verify.js',code:'return records.length'},output:content}),
  row('wait',{title:'Task wait',caelis:{action:'wait'}}),
  row('read',{title:'Task read',caelis:{action:'read'},output:'Fixture failure'},'failed'),
  row('other',{title:'Task custom',caelis:{action:'future'},output:'Original details'}),
 ];
 const commands=searchParams.has('commands');
 const prefixText='export GOWORK=off; C=/demo/project; D=/demo/output; ';
 const originals=[
  "rg -n 'state|status' src | head -10",
  Array.from({length:48},(_,i)=>"sample --section "+i+" --format 'summary'").join('\n'),
  'sample --silent '+ 'z'.repeat(360),
  "python3 - <<'PY'\nprint('example')\nPY",
  'go test ./internal/reports -run TestSummary',
  'npm run check -- --noEmit',
 ];
 const wrapped=body=>"/bin/zsh -lc '"+(prefixText+body).replaceAll("'","'\\''")+"'";
 if(commands){
  items.splice(1);
  items[0].text=zh?'核对报告中的测试结果。':'Review the test report.';
  for(const [i,body] of originals.entries()){
   const status=['completed','completed','completed','completed','failed','inProgress'][i];
   items.push(row('cmd'+i,{kind:'execute',command:wrapped(body),title:'Short title',
    output:i===0?'Ready':i===1?content+'\n'+'x'.repeat(400):i===2?'':i===4?'FAIL  TestSummary\nExpected 4 entries, found 3':i===5?'Checking…':content,
    exitCode:i===4?1:i===5?undefined:0},status));
  }
 }
 const source=await (await page.request.get(origin+'/wails/runtime.js')).text();
 const runtime=source.replace('switch(method){',`switch(method){
  case 'LanguagePreferences':return {preference:'${locale}',locale:'${locale}',revision:1};
  case 'CopyText':window.fixtureCommandCopy=args[0];return;
  case 'WorkerTasks':return sampleTasks;
  case 'WorkerTaskHistory':return {messages:[],status:'running'};
  case 'WorkerTaskUpdates':return {observation:{task:sampleTasks.find(t=>t.id===args[0]),activeTurnKey:'turn',items:sampleItems,revision:'1'},
   rows:sampleItems.map(({id})=>({id,revision:'1'}))};
 `)+`\nconst sampleTasks=${JSON.stringify(tasks)},sampleItems=${JSON.stringify(items)};window.fixtureTaskData(sampleTasks);`;
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:runtime}));
 await page.setViewportSize({width:1440,height:820});
 await page.goto(origin+'/index.html?surface=context');
 await page.locator('.desktop-split-toggle').click();
 const pane=page.locator('.desktop-worker-pane'),tip=pane.getByRole('tooltip'),full=tip.locator('.worker-full-time');
 const prefix='output/playwright/worker-display/'+locale+'-'+await page.locator('html').getAttribute('data-mode');
 const capture=name=>pane.screenshot({path:prefix+'-'+name+'.png',animations:'disabled'});
 const list=pane.locator('.desktop-worker-row'),tab=pane.getByRole('tab',{selected:true});
 if(commands){
  await list.nth(1).click();
  const all=pane.locator('.worker-command');
  const button=i=>all.nth(i).locator(':scope > button');
  const group=pane.locator('.worker-command-group > button');
  await group.waitFor();
  check((await group.innerText()).trim()===(zh?'已运行 4 条命令':'Ran 4 commands')&&await group.getAttribute('aria-expanded')==='false','completed command group should start folded');
  await capture('commands-group');
  await group.click();
  await button(3).waitFor();
  await group.click();
  check(await group.getAttribute('aria-expanded')==='false','command group did not collapse manually');
  await group.click();
  await button(5).waitFor();
  for(const [i,body] of originals.entries()){
   const summary=await button(i).locator('.worker-tool-title').textContent();
   check(summary===body.replaceAll('\n',' ↵ '),'wrong summary '+summary);
   const state=await button(i).locator('.worker-tool-action').textContent();
   check(state===(zh?['已运行','运行中']:['Ran','Running'])[i===5?1:0],'wrong status '+state);
  }
  await capture('commands-folded');
  await page.setViewportSize({width:320,height:820});
  const fit=await button(1).locator('.worker-tool-title').evaluate(node=>node.scrollWidth>node.clientWidth&&getComputedStyle(node).textOverflow==='ellipsis'&&node.offsetHeight<32);
  check(fit,'narrow command is not clipped to one line');
  await capture('commands-narrow');
  await button(1).click();
  const expanded=all.nth(1);
  const expected=wrapped(originals[1]);
  const transcript=expanded.locator('.worker-shell-transcript');
  const toggle=expanded.locator('.worker-command-heading .worker-command-toggle');
  await toggle.waitFor();
  check(await toggle.getAttribute('aria-label')===(zh?'展开完整命令':'Show full command')&&await toggle.getAttribute('aria-expanded')==='false','missing localized header toggle');
  // Compare against two rendered lines. WebKit rounds the used line height per line.
  const preview=await transcript.locator('.worker-command-original').evaluate(el=>{
   const reference=el.cloneNode(false);
   reference.removeAttribute('id');
   reference.removeAttribute('data-folded');
   reference.textContent='a\nb';
   el.after(reference);
   const sizes={actual:el.clientHeight,twoLines:reference.clientHeight,full:el.scrollHeight,lineHeight:getComputedStyle(el).lineHeight};
   reference.remove();
   return sizes;
  });
  check(preview.actual===preview.twoLines&&preview.full>preview.actual,'expected two preview lines '+JSON.stringify(preview));
  check(await expanded.locator('.worker-command-original').textContent()===expected,'original command changed');
  check(await transcript.locator('.worker-tool-output').textContent()===content+'\n'+'x'.repeat(400),'output changed');
  check(await expanded.locator('.worker-command-result').textContent()===(zh?'成功':'Succeeded'),'redundant or missing status');
  const copy=expanded.locator('.worker-command-heading .copy-text');
  await copy.press('Enter');
  await page.waitForFunction(value=>window.fixtureCommandCopy===value,expected);
  const fits=()=>transcript.evaluate(node=>{
   const output=node.querySelector('.worker-tool-output');
   return node.scrollHeight>node.clientHeight&&output.getBoundingClientRect().top<node.getBoundingClientRect().bottom
    &&[node,...node.querySelectorAll('*')].every(el=>el.scrollWidth<=el.clientWidth+1&&
     (el===node||!['scroll','auto'].includes(getComputedStyle(el).overflowY)));
  });
  check(await fits(),'narrow view clipped output or nested scrollers');
  await capture('commands-preview');
  await toggle.press('Enter');
  check(await toggle.getAttribute('aria-label')===(zh?'收起命令':'Collapse command')&&await toggle.evaluate(el=>document.activeElement===el),'toggle lost focus or collapse label');
  check(await toggle.getAttribute('aria-expanded')==='true'&&await transcript.locator('.worker-command-original').evaluate(el=>el.clientHeight>=el.scrollHeight),'command did not expand');
  await transcript.focus();
  const header=expanded.locator('.worker-command-heading');
  const offset=()=>header.evaluate(el=>el.getBoundingClientRect().top-el.parentElement.getBoundingClientRect().top);
  const top=await offset();
  await page.keyboard.press('End');
  await page.waitForFunction(()=>[...document.querySelectorAll('.worker-shell-transcript')].some(node=>node.scrollTop>0&&node.scrollTop+node.clientHeight>=node.scrollHeight-1));
  check(await offset()===top,'header scrolled with command');
  await capture('commands-expanded');
  await toggle.press('Space');
  check(await toggle.getAttribute('aria-expanded')==='false','command did not collapse');
  await button(1).click();
  await page.setViewportSize({width:1440,height:820});
  for(const i of [0,2]){
   await button(i).click();
   check(!await all.nth(i).locator('.worker-command-toggle').count(),'unnecessary fold');
   check(await all.nth(i).locator('.worker-tool-output').count()===(i===0?1:0),'unexpected output visibility');
   if(i===0){
    // The same single-line command fits at full width and wraps past two lines when narrow.
    const control=all.nth(i).locator('.worker-command-toggle');
    await page.setViewportSize({width:320,height:820});
    await control.waitFor();
    await page.setViewportSize({width:1440,height:820});
    await control.waitFor({state:'detached'});
   }else{
    check(await all.nth(i).locator('.worker-command-original').evaluate(el=>el.scrollHeight===el.clientHeight),'command without output was clipped');
   }
   await button(i).click();
  }
  await button(4).click();
  await all.nth(4).getByText(/Expected 4 entries/).waitFor();
  check(await all.nth(4).locator('.worker-command-heading .worker-command-result').textContent()===(zh?'运行失败退出码 1':'FailedExit code 1'),'failed status missing');
  await capture('commands-failed');
  check(!errors.length,errors.join(','));
  return {prefix,commands:originals.length,preview,copy:true,scroll:true,errors};
 }
 const metrics=[];
 const shortTime=()=>tip.locator('time').evaluate(node=>Array.from(node.childNodes).filter(child=>child.nodeType===Node.TEXT_NODE).map(child=>child.textContent).join(''));
 const inspect=async (trigger,name,narrow)=>{
  await page.mouse.move(1,10);
  await trigger.hover();
  await tip.getByText(tasks[0].title,{exact:true}).waitFor();
  const layout=await tip.evaluate(node=>{
   const rect=selector=>node.querySelector(selector).getBoundingClientRect();
   const model=rect('.worker-execution'),device=rect('.worker-location');
   return {wrapped:device.top>=model.bottom,overflow:node.scrollWidth-node.clientWidth,
    gap:device.left-model.right};
  });
  layout.short=await shortTime();
  metrics.push({name,...layout});
  check(layout.wrapped===narrow&&layout.overflow<=1&&(narrow||layout.gap>=16),JSON.stringify(metrics));
  check(layout.short===(zh?'· 昨天 15:44':'· Yesterday 15:44'),layout.short);
  check(!await full.isVisible(),'complete time shown without hover');
  await capture(name);
  const clock=await tip.locator('time').boundingBox();
  await page.mouse.move(clock.x+clock.width/2,clock.y+clock.height/2,{steps:28});
  await full.waitFor();
  check(/2025.*15:44:57.*GMT/.test(await full.textContent()),'incomplete full time');
  await capture(name+'-time');
  await page.mouse.move(1,10);
  await tip.waitFor({state:'hidden'});
 };
 await inspect(list.first(),'list',false);
 await page.setViewportSize({width:320,height:820});
 await inspect(list.first(),'narrow-list',true);
 await page.setViewportSize({width:1440,height:820});
 await list.first().focus();
 await page.keyboard.press(tabKey);
 check(await list.nth(1).evaluate(node=>document.activeElement===node),'Tab moved to '+await page.evaluate(()=>document.activeElement.outerHTML.slice(0,110)));
 await full.waitFor();
 check(await shortTime()==='· 15:44','today missing');
 await capture('local-keyboard');
 await page.keyboard.press('Shift+'+tabKey);
 await tip.getByText(tasks[0].title,{exact:true}).waitFor();
 await full.waitFor();
 check(await list.first().getAttribute('aria-describedby')===await tip.getAttribute('id'),'keyboard association');
 await page.keyboard.press('Escape');
 await tip.waitFor({state:'hidden'});
 for(const [index,task] of tasks.entries()){
  if(index)await pane.locator('.worker-tab-add').click();
  await list.nth(index).click();
  await pane.locator('[data-worker-message="observed:compact"]').waitFor();
  const compact=pane.locator('.worker-tool-group.worker-tool-summary');
  check(!await compact.locator('button,.worker-tool-rows').count(),'expandable compact row');
  const group=pane.locator('.worker-tool-group > button');
  const disclosures=await group.evaluateAll(buttons=>buttons.map(button=>button.getAttribute('aria-expanded')));
  check(disclosures.length===(index?3:4)&&disclosures.every(state=>state==='true'),'standalone tool details did not default open: '+disclosures);
  const script=pane.locator('[data-worker-message="observed:script"]');
  const labels=await pane.locator('.worker-turn-process-body').innerText();
  check(index?labels.includes('js_exec')&&labels.includes('Task wait'):labels.includes('verify.js')&&labels.includes(zh?'等待后台任务':'Wait for background task'),labels);
  check(labels.includes('Task custom'),'unknown label lost');
  await pane.locator('[data-worker-message="observed:read"] button').click();
  await pane.getByText('Fixture failure',{exact:true}).waitFor();
  await pane.locator('[data-worker-message="observed:read"] .worker-tool-state').waitFor();
  await script.locator('button').click();
  const pre=script.locator('pre').last();
  await pre.focus();
  await page.keyboard.press('End');
  await page.waitForFunction(()=>[...document.querySelectorAll('.worker-tool-output')].some(el=>el.scrollTop>0));
  check(!await pane.locator('.worker-log-hint').count()&&(await pre.textContent())===content,'scrollable output changed');
  check(await script.locator('pre').count()===(index?1:2),'unexpected source for '+task.id);
  await capture(task.modelSelector?'relay':task.runtime);
  await pane.locator('[data-worker-message="observed:other"] button').click();
  await pane.getByText('Original details',{exact:true}).waitFor();
  if(index===0){
   await inspect(tab,'tab',false);
   await tab.focus();
   await page.keyboard.press('Home');
   await full.waitFor();
   await page.keyboard.press('Escape');
   await tip.waitFor({state:'hidden'});
   await page.setViewportSize({width:320,height:820});
   await inspect(tab,'narrow',true);
   await page.setViewportSize({width:1440,height:820});
  }
 }
 check(!errors.length,errors.join(','));
 return {prefix,metrics,backends:tasks.map(t=>t.modelSelector?'acp via caelis':t.runtime),errors};
}
