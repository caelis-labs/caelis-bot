// Run with Playwright against script/input-menu-preview.mjs. Only the bridge is synthetic.
async page=>{
 const base=new URL(page.url()).origin,out='output/playwright/worker-steering';
 const check=(value,label)=>{if(!value)throw Error(label)};
 const task={id:'fixture-steering',title:'整理季度简报',status:'completed'};
 const row=(id,kind,text,extra={})=>({id,historyId:id,kind,text,turnKey:'report',status:'completed',artifacts:[],...extra});
 const reply=(id,text)=>row(id,'assistant',text,{workerPhase:'commentary'});
 const tool=(id,kind)=>row(id,'activity','合成记录',{workerTool:{kind,title:'季度简报'}});
 const first=[
  row('input','user','整理本季度的客户反馈，按主题归类。'),
  reply('lead','我会先核对反馈记录，再按主题整理。'),
  tool('read','read'),reply('progress','已核对三个月的记录，正在合并重复条目。'),
  row('steer','user','再标出每个主题的反馈数量。'),
 ];
 const last=[
  tool('count','execute'),reply('counts','可以，我会按去重后的记录统计。'),
  reply('detail','已核对各主题的数量。'),
  row('again','user','最后加一句下季度建议。'),
  reply('suggest','我会根据反馈最多的主题给出建议。'),tool('edit','edit'),
  row('final','assistant','**简报已整理好。** 导出 18 条，检索 12 条，协作 9 条。下季度建议优先支持批量导出。',{workerPhase:'final_answer'}),
 ];
 const history=(items,meta)=>({status:task.status,messages:[],history:{paged:true,items,...meta}});
 const observation={task,revision:'fixture',items:[last.at(-1)],canContinue:true};
 const methods={WorkerTasks:[task],WorkerTaskObservation:observation,
  WorkerTaskUpdates:{observation,rows:[{id:'final',revision:'fixture'}]}};
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:source.replace(
  'switch(method){',`switch(method){
   case 'WorkerTaskHistory':return args[1]?${JSON.stringify(history(first,{elapsedMs:{report:2590000}}))}:${JSON.stringify(history(last,{before:'older'}))};
   case 'WorkerTasks':case 'WorkerTaskObservation':case 'WorkerTaskUpdates':return (${JSON.stringify(methods)})[method];
   case 'UpdateWorkerTaskWindowTitle':return;`
 )}));
 await page.setViewportSize({width:900,height:760});
 await page.emulateMedia({colorScheme:'light',reducedMotion:'reduce'});
 await page.goto(base+'/?surface=worker-task&task='+task.id+'&lang=zh-CN');
 const button=page.locator('.worker-turn-process > button');
 await button.waitFor();
 check(await button.textContent()==='已完成','invented time on partial history');
 await button.click();
 await page.locator('.worker-chat-scroll').press('Home');
 await page.locator('[data-worker-message="input"]').waitFor();
 check(await button.getAttribute('aria-expanded')==='true','prepend lost explicit expansion');
 const verify=async open=>{
  check(await button.textContent()==='用时 43m 10s','missing or repeated turn duration');
  const rows=await page.locator('.worker-turn article,.worker-tool-group,.worker-turn-process-body > .worker-command').evaluateAll(nodes=>nodes.map(n=>n.matches('article')?n.dataset.workerMessage:'tool'));
  const expected=open?[...first,...last].map(item=>item.workerTool?'tool':item.id):['input','steer','again','final'];
  check(rows.join()===expected.join(),'unexpected message sequence '+rows);
  check(await page.locator('.worker-turn').evaluate(node=>{
   const label=node.querySelector('.worker-turn-process-label');
   return node.children[1].contains(label)&&[...node.querySelectorAll('.assistant .markdown-body')].every(body=>
    Math.abs(body.getBoundingClientRect().left-label.getBoundingClientRect().left)<1);
  }),'disclosure misplaced or indented');
  await page.mouse.move(0,0);
  await page.screenshot({path:out+'/'+(open?'expanded':'collapsed')+'.png'});
 };
 await button.click();await verify(false);
 await button.click();await verify(true);
 await button.click();await verify(false);
 return {inputs:3,pages:2,tools:3};
}
