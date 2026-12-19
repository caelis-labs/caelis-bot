// Run against script/input-menu-preview.mjs. Only the task bridge is synthetic.
async page=>{
 const origin=new URL(page.url()).origin;
 const engine=page.context().browser().browserType().name();
 const out='output/playwright/worker-split-invocations/'+engine;
 const check=(ok,reason)=>{if(!ok)throw Error(reason)};
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const input=[
  '核对季度报告中图表与导出表格的数据是否一致，重点检查跨月记录和重复条目。',
  '使用归档目录里的两张预览图和已脱敏的 CSV，按月份核对新增、留存和导出数量。',
  '先保留原始记录，重复条目按编号去重，并单独记录缺少时间戳的行。',
  '如果发现差异，标出月份和对应指标，给出修正前后的数字。',
  '对照桌面和移动版预览，确认修正后两种布局展示相同的统计结果。',
  '最后汇总检查范围、差异和复核结果，附一份可重复执行的检查清单。',
 ].join('  \n');
 const task={id:'sample-reports',title:'核对季度报告与导出数据',runtime:'codex',statusCurrent:true};
 const row=(id,kind,text,extra={})=>({id,historyId:id,kind,text,status:'completed',turnKey:'report',...extra});
 const reply=(id,text)=>row(id,'assistant',text,{workerPhase:'commentary'});
 const picture=target=>row(target,'activity','',{activity:{kind:'image',target}});
 // Match the Codex projection in TestWorkerCommandActionsPreserveExecution.
 // A search target, when available, is the path basename, never the query.
 const command=(id,command,output,exitCode,activity={kind:'execute',target:''})=>row(id,'activity',output,{
  workerTool:{kind:'execute',title:command,command,exitCode},activity,status:exitCode?'failed':'completed'});
 const raw="/bin/zsh -lc 'export LANG=C; node scripts/compare.mjs --quarter Q3 --format csv --check-duplicates'";
 const output='July     128 / 128\nAugust   142 / 142\nSeptember 96 / 97\nDuplicate row found in September';
 const rows=[
  row('request','user',input),reply('plan','我会先核对统计口径，再用两张预览图检查结果。'),
  command('schema','cat metrics.json','{}',0,{kind:'read',target:'metrics.json'}),
  command('search','rg month report.csv','month,count',0,{kind:'search',target:'report.csv'}),
  command('compare',raw,output,1),
  reply('progress','9 月多出一条重复记录，去重后是 96 条。我会再对照两张预览图。'),
  {...picture('desktop-report.png'),artifacts:[{id:'report-preview',name:'desktop-report.png'}]},picture('mobile-report.png'),
  row('steer','user','请把三个月的合计也列出来。'),
  command('check','node scripts/totals.mjs --quarter Q3','128 + 142 + 96 = 366',0),
 ];
 const final=row('answer','assistant','三个月共 **366 条**。7 月 128 条，8 月 142 条，9 月去重后 96 条。桌面和移动版的数字都与导出表一致。',{workerPhase:'final_answer'});
 const complex='cat metrics.json | rg month && node scripts/compare.mjs';
 const extra=[
  rows[0],...rows.slice(2,6),command('file','cat totals.json','{}',0,{kind:'read',target:'totals.json'}),
  command('files','cat *.json','{}',0,{kind:'read'}),reply('next','Checking directories'),
  command('list','ls data','totals.json',0,{kind:'list',target:'data'}),reply('verify','Verifying totals'),
  command('pipeline',complex,'366',0,{kind:'execute'}),reply('lookup','Looking for remaining duplicates'),
  {...command('query','rg duplicate data','',undefined,{kind:'search'}),status:'inProgress'},
 ];
 const readFile={id:'worker-read:fixture',name:'metrics.json',path:'/sample/quarter/data/metrics.json'};
 const read=row('native-read','tool','',{workerTool:{kind:'read',title:'data/metrics.json',readFile,output:'{}'}});
 const search=row('native-search','tool','',{workerTool:{kind:'search',title:'month',output:'month,count'}});
 const verify=row('verify','tool','',{status:'failed',workerTool:{kind:'execute',
  title:'node scripts/compare.mjs --quarter Q3 --format csv --check-duplicates',output}});
 const dedicated=[
  rows[0],rows[1],read,search,verify,rows[5],rows[8],final,
 ];
 const native=[
  rows[0],read,
  row('update','tool','',{workerTool:{kind:'edit',title:'Fix totals',diffs:[{path:'data/metrics.json',before:'97',after:'96'}]}}),
  {...search,status:'in_progress'},
 ];
 const caelis=[
  rows[0],row('source','activity','',{activity:{kind:'read',target:'metrics.json'},
   workerTool:{kind:'read',title:'Read data/metrics.json',output:'{}'}}),
  row('grep','activity','',{activity:{kind:'search',target:''},
   workerTool:{kind:'search',title:'Grep report.csv',output:'month,count'}}),
  row('save','activity','',{activity:{kind:'edit',target:'report.csv'},
   workerTool:{kind:'edit',title:'Patch report.csv',output:'96'}}),
 ];
 const stages=[rows.slice(0,3),[...rows,{...final,status:'inProgress',text:'正在汇总三个月的结果…'}],[...rows,final],extra,native,caelis,dedicated].map((items,index)=>{
  const done=index===2||items===dedicated,revision=String(index);
  const current={...task,runtime:items===native||items===dedicated?'antigravity':items===caelis?'caelis':'codex',status:done?'completed':'running'};
  const observation={task:current,items,revision,activeTurnKey:done?undefined:'report',canContinue:done};
  return {
   WorkerTasks:[current],
   WorkerTaskUpdates:{observation,rows:items.map(({id})=>({id,revision}))},
   WorkerTaskObservation:observation,
   WorkerTaskHistory:{messages:[],status:current.status,history:{items,elapsedMs:done?{report:38500}:{}}},
  };
 });
 const source=await(await page.request.get(origin+'/wails/runtime.js')).text();
 const runtime=source.replace('switch(method){',`switch(method){
  case 'LanguagePreferences':{
   const locale=sessionStorage.getItem('fixture-language')||'zh-CN';
   return {preference:locale,locale,revision:1};
  }
  case 'ShowArtifactPreview':(window.selectedFiles??=[]).push(args);return;
  case 'CopyText':window.copied=args[0];return;
  case 'OpenArtifact':window.openedImage=args[0];return;
  case 'WorkerTerminalAvailable':return false;
  case 'WorkerTasks':case 'WorkerTaskHistory':case 'WorkerTaskUpdates':case 'WorkerTaskObservation':
   return samples[Number(sessionStorage.getItem('step'))][method];
 `)+`\nconst samples=${JSON.stringify(stages)};window.fixtureTaskData(samples[Number(sessionStorage.getItem('step'))].WorkerTasks);`;
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:runtime}));
 const step=n=>page.evaluate(n=>sessionStorage.setItem('step',String(n)),n);
 const pane=page.locator('.desktop-worker-pane');
 const at=id=>pane.locator(`[data-worker-message="${id}"]`);
 const process=pane.locator('.worker-turn-process > button');
 const group=pane.locator('.worker-command-group > button');
 const capture=async name=>{
  await page.mouse.move(1,1);
  await pane.screenshot({path:out+'/'+name+'.png',animations:'disabled'});
 };
 const copy=async(button,expected)=>{
  await page.evaluate(()=>window.copied=null);
  await button.click();
  await page.waitForFunction(value=>window.copied===value,expected);
 };
 // Check the regular Phosphor SVG that actually painted, independently
 // of CSS classes, tooltips, or the label a component says it rendered.
 const icons={read:'M213.66,82.34',search:'M229.66,218.34',edit:'M227.31,73.37',
  execute:'M128,128a8,8',mixed:'M226.76,69'};
 const line=async(button,expected,icon)=>{
  const text=(await button.innerText()).replace(/\s+/g,' ').trim();
  check(text===expected,'expected '+expected+', saw '+JSON.stringify(text));
  const svg=button.locator(':scope > svg').first();
  const path=await svg.locator('path').first().getAttribute('d');
  check(await svg.isVisible()&&path.startsWith(icons[icon]),expected+' has wrong icon '+path.slice(0,18));
 };
 const detail=async(id,original,output,result)=>{
  const item=at(id);
  await item.locator('> button').click();
  const header=item.locator('.worker-command-heading');
  check(await header.textContent()==='Shell'+result,'incorrect Shell heading, result or exit code '+id);
  check(await item.locator('.worker-command-original').textContent()===original,'lost underlying command '+id);
  check(await item.locator('.worker-tool-output').textContent()===output,'lost output '+id);
  const button=item.locator('.copy-text');
  await button.focus();
  await copy(button,original);
  await button.blur();
 };
 const noCommand=async item=>{
  check(!await item.locator('.worker-command-line,.worker-command-original,.copy-text,.worker-exit-code').count()&&
   !/Shell|退出码|Exit code/.test(await item.innerText()),'invented a command or exit code in '+await item.innerText());
 };
 const passive=async(id,expected,icon,linked=false)=>{
  const row=at(id);
  await line(row.locator('.worker-tool-summary'),expected,icon);
  check(!await row.locator('.worker-caret,.worker-tool-payload,[aria-expanded],.worker-disclosure').count(),'readonly disclosure '+id);
  check(await row.locator('button,a,[tabindex]').count()===(linked?1:0),'unexpected focus target '+id);
  if(!linked)return;
  const link=row.getByRole('button',{name:readFile.name});
  await page.mouse.move(1,1);
  const underlined=style=>link.evaluate((el,style)=>{
   const css=getComputedStyle(el);
   return css.borderBottomStyle===style&&css.borderBottomWidth==='1px'&&
    css.borderBottomColor!=='rgba(0, 0, 0, 0)'&&el.getBoundingClientRect().height>1;
  },style);
  check(await underlined('dotted'),'missing resting underline');
  await link.hover();
  check(await link.getAttribute('title')===readFile.path&&await underlined('solid'),'missing path or hover underline');
  await page.evaluate(()=>window.selectedFiles=[]);
  await link.click();
  await link.press('Enter');
  await link.press('Space');
  await page.waitForFunction(()=>window.selectedFiles.length===3);
  check(JSON.stringify(await page.evaluate(()=>window.selectedFiles))===JSON.stringify(Array(3).fill([readFile.id])),'wrong reader target');
  check(await group.getAttribute('aria-expanded')==='true','selection toggled group');
  await link.blur();
 };
 const toolDetail=async(id,heading,output)=>{
  const item=at(id);
  await item.locator('> button').click();
  check(await item.locator('.worker-command-heading > span').first().innerText()===heading,'incorrect tool heading '+id);
  check(await item.locator('.worker-tool-output').textContent()===output,'lost tool output '+id);
  await noCommand(item);
 };
 await page.emulateMedia({colorScheme:'light',reducedMotion:'reduce'});
 await page.setViewportSize({width:1640,height:920});
 await page.evaluate(task=>localStorage.setItem('caelis.chat.split',JSON.stringify({open:true,task,ratio:.4})),task.id);
 await step(0);
 await page.goto(origin+'/index.html?surface=context');
 await line(at('schema').locator('> button'),'已运行 cat metrics.json','execute');
 await at('schema').locator('> button').click();
 await step(1);
 await group.waitFor();
 check(await group.getAttribute('aria-expanded')==='false','inspected command kept a settled group open');
 await group.click();
 await at('schema').locator('.worker-command-original').waitFor();
 check(await group.getAttribute('aria-expanded')==='true','could not reopen settled command group');
 await step(2);
 await at('answer').locator('.worker-message-actions').waitFor();
 check(await process.getAttribute('aria-expanded')==='true','completion closed inspected process');
 await at('schema').locator('.worker-command-original').waitFor();

 const metrics=[];
 for(const [width,size] of [[1640,'wide'],[844,'narrow']]){
  await page.setViewportSize({width,height:920});
  await step(1);
  await page.reload();
  await at('answer').getByText('正在汇总三个月的结果…').waitFor();
  await page.locator('.desktop-chat-panels[data-split]').waitFor();
  check(await process.getAttribute('aria-expanded')==='true','live process hidden');
  check(await group.getAttribute('aria-expanded')==='false'&&await at('schema').count()===0,'command group not folded');
  await line(group,'已运行命令','execute');
  const images=pane.locator('.worker-images');
  await images.hover();
  const label=await images.locator('.worker-group-label').innerText(),names=await images.getAttribute('title');
  check(label==='已处理 2 张图片'&&names==='desktop-report.png\nmobile-report.png'&&
   !await images.locator('[aria-expanded]').count(),'image names or summary lost '+JSON.stringify({label,names}));
  const file=images.getByRole('link',{name:'desktop-report.png'});
  check(await file.evaluate(link=>getComputedStyle(link.closest('.worker-image-files')).opacity==='1'),'hover hid the registered image');
  await file.click();
  await page.waitForFunction(()=>window.selectedFiles?.length===1);
  check(await page.evaluate(()=>window.selectedFiles[0].length===1&&window.selectedFiles[0][0]==='report-preview'&&window.openedImage===undefined),
   'registered image did not open exclusively in the reader');
  check(await images.getByRole('link').count()===1,'invented a link to an unregistered file');
  await file.blur();
  check(await at('check').locator('> button').count()===1,'single command hidden');
  const preview=at('request').locator('.user-message-toggle');
  const geometry=await pane.evaluate(node=>{
   const box=s=>node.querySelector(s).getBoundingClientRect();
   const body=box('.worker-user-text > div'),bubble=box('.worker-user-bubble'),progress=box('[data-worker-message="progress"]');
   const range=document.createRange();
   range.selectNodeContents(node.querySelector('.worker-user-text p'));
   const lines=new Set([...range.getClientRects()].filter(rect=>rect.width>0&&rect.top<body.bottom&&rect.bottom>body.top).map(rect=>rect.top));
   return {width:node.clientWidth,unused:node.clientWidth-bubble.width,lines:lines.size,
    before:progress.top-box('.worker-command-group').bottom,after:box('.worker-images').top-progress.bottom};
  });
  metrics.push(geometry);
  check(geometry.unused<=50&&geometry.lines===5&&geometry.before===geometry.after&&geometry.before<=8,JSON.stringify(geometry));
  check(!await at('steer').locator('.user-message-toggle').count(),'short steer was clamped');
  await capture(size+'-live');
  await step(2);
  await process.getByText('用时 38s',{exact:true}).waitFor();
  check(await process.getAttribute('aria-expanded')==='false'&&!await at('plan').count()&&!await at('progress').count(),'completed process leaked');
  check((await pane.locator('article').evaluateAll(rows=>rows.map(r=>r.dataset.workerMessage))).join()==='request,steer,answer','unexpected folded order');
  await capture(size+'-result');
  await at('request').hover();
  await copy(at('request').locator('.copy-text'),input);
  await preview.click();
  check(await preview.getAttribute('aria-expanded')==='true','long input did not expand');
  await copy(at('request').locator('.copy-text'),input);
  await preview.click();
  await process.click();
  await group.click();
  await line(group,'已运行命令','execute');
  await line(at('schema').locator('> button'),'已运行 cat metrics.json','execute');
  await line(at('search').locator('> button'),'已运行 rg month report.csv','execute');
  await line(at('compare').locator('> button'),'已运行 node scripts/compare.mjs --quarter Q3 --format csv --check-duplicates','execute');
  await detail('schema','cat metrics.json','{}','成功退出码 0');
  await detail('search','rg month report.csv','month,count','成功退出码 0');
  await pane.locator('.worker-chat-scroll').evaluate(el=>el.scrollTop=0);
  await at('search').getByRole('button',{name:'复制命令'}).waitFor();
  await capture(size+'-shell');
  await at('search').locator('> button').click();
  await at('schema').locator('> button').click();
  const compare=at('compare');
  check(!(await compare.locator('> button').innerText()).includes('失败'),'command failed in summary');
  await detail('compare',raw,output,'运行失败退出码 1');
  check(await compare.evaluate(node=>{
   const rect=s=>node.querySelector(s).getBoundingClientRect();
   const button=rect('.copy-text'),cmd=rect('.worker-command-original'),header=rect('.worker-command-heading');
   const scroll=node.closest('.worker-chat-scroll');
   return button.left>=cmd.right-1&&Math.abs(button.top-cmd.top)<2&&header.bottom<=button.top+1&&
    scroll.scrollWidth<=scroll.clientWidth+1&&node.querySelector('.worker-command-heading .worker-command-result').textContent==='运行失败退出码 1'&&
    !node.querySelector('.worker-exit-code');
  }),'command layout changed');
  await compare.locator('.copy-text').blur();
  await group.evaluate(el=>el.scrollIntoView({block:'center'}));
  await capture(size+'-details');
  await process.click();
  check(!await compare.count()&&await at('answer').count()===1,'manual refold failed');

  // Same report and outputs, this time with dedicated ACP read and search
  // calls followed by an execute title without a command or exit code.
  await step(6);
  await page.reload();
  await process.click();
  await line(group,'已读取文件、搜索内容并运行了命令','mixed');
  await group.click();
  await passive('native-read','已读取 metrics.json','read',true);
  await passive('native-search','已搜索 month','search');
  await line(at('verify').locator('> button'),'已运行 node scripts/compare.mjs --quarter Q3 --format csv --check-duplicates','execute');
  await pane.locator('.worker-chat-scroll').evaluate(el=>el.scrollTop=0);
  await capture(size+'-tools');
  await at('native-read').getByRole('button').hover();
  await pane.screenshot({path:out+'/'+size+'-hover.png',animations:'disabled'});
  await toolDetail('verify','命令输出',output);
  check(await at('verify').locator('.worker-command-result').textContent()==='运行失败','lost execute result');
 }
 await page.evaluate(()=>sessionStorage.setItem('fixture-language','en'));
 await step(3);
 await page.reload();
 const groups=pane.locator('.worker-command-group > button');
 await line(groups.first(),'Ran commands','execute');
 await groups.first().click();
 await line(at('schema').locator('> button'),'Ran cat metrics.json','execute');
 await line(at('search').locator('> button'),'Ran rg month report.csv','execute');
 await detail('search','rg month report.csv','month,count','SucceededExit code 0');
 await line(groups.last(),'Ran commands','execute');
 await groups.last().click();
 await line(at('files').locator('> button'),'Ran cat *.json','execute');
 await line(at('list').locator('> button'),'Ran ls data','execute');
 await detail('list','ls data','totals.json','SucceededExit code 0');
 await line(at('pipeline').locator('> button'),'Ran '+complex,'execute');
 await detail('pipeline',complex,'366','SucceededExit code 0');
 await line(at('query').locator('> button'),'Running rg duplicate data','execute');
 for(const zh of [false,true]){
  await page.evaluate(zh=>sessionStorage.setItem('fixture-language',zh?'zh-CN':'en'),zh);
  await step(4);
  await page.reload();
  await line(group,zh?'已读取文件并编辑文件 · 正在搜索内容':'Read files and edited files · Searching content','mixed');
  check(await group.getAttribute('aria-expanded')==='true','running mixed tool group did not auto-expand');
  await passive('native-read',zh?'已读取 metrics.json':'Read metrics.json','read',true);
  await passive('native-search',zh?'正在搜索 month':'Searching month','search');
  await line(at('update').locator('.worker-tool-details > button'),zh?'已编辑 metrics.json':'Edited metrics.json','edit');
  await at('update').locator('.worker-tool-details > button').click();
  const diff=at('update').locator('.worker-diff');
  check(await diff.locator('[data-change=remove]').textContent()==='− 97'&&
   await diff.locator('[data-change=add]').textContent()==='+ 96','lost native edit diff');
  await noCommand(at('update'));
  await capture(zh?'native-zh':'native-en');
 }
 await step(5);
 await page.reload();
 await line(group,'已读取文件、搜索内容并编辑文件','mixed');
 check(await group.getAttribute('aria-expanded')==='true','running caelis tool group without following message did not stay open');
 await passive('source','已读取 metrics.json','read');
 await line(at('save').locator('> button'),'已编辑 report.csv','edit');
 await passive('grep','已搜索 Grep report.csv','search');
 await toolDetail('save','编辑文件','96');
 await capture('caelis');
 check(!errors.length,errors.join(', '));
 return {metrics,copy:true,errors};
}
