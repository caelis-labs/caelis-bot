// Run against script/bubble-preview.mjs with BOT_WORKER_LONG_HISTORY_REPLAY.
// Use ?compare=before in the initial tab URL for the previous PR head build.
async page=>{
 const base=new URL(page.url()),baseline=base.searchParams.get('compare')==='before';
 const origin=base.origin,mode=baseline?'before':'after';
 const out='output/playwright/worker-long-history';
 const worker=origin+'/?surface=worker-task&task=fixture-long-history&fixture=worker-long-history&lang=zh-CN';
 const scroll=page.locator('.worker-chat-scroll'),live=page.locator('[data-worker-message="live-turn/assistant/live"]');
 const check=(value,message)=>{if(!value)throw Error(message);};
 const state=await page.evaluate(()=>sessionStorage.getItem('fixture-long-worker-stage'));
 if(state!==null)await page.evaluate(()=>sessionStorage.removeItem('fixture-long-worker-stage'));
 await page.setViewportSize({width:1120,height:800});
 const first=[];
 for(let i=0;i<3;i++){
  await page.goto(worker);
  await live.getByText('实时追加起点。',{exact:true}).waitFor();
  await page.getByText('正文开头 48。',{exact:true}).waitFor({state:'attached'});
  const sample=await page.evaluate(()=>{
   const reads=window.fixtureLongWorkerReads.filter(read=>['WorkerTaskHistory','WorkerTaskConversation'].includes(read.method));
   const root=document.querySelector('.worker-chat-scroll');
   return {firstContentMs:Math.round(performance.now()-reads[0].at),historyBytes:reads.reduce((bytes,read)=>bytes+read.bytes,0),
    firstReadBytes:reads[0].bytes,historyReads:reads.length,domNodes:root.querySelectorAll('*').length,
    messages:root.querySelectorAll('article[data-worker-message]').length,
    bottomGap:Math.abs(root.scrollHeight-root.clientHeight-root.scrollTop)};
  });
  check(sample.bottomGap<=2,'first open did not start at the newest message');
  first.push(sample);
 }
 await page.screenshot({path:out+'/'+mode+'-first.png'});
 const append=[];
 for(let i=1;i<=5;i++){
  const started=await page.evaluate(i=>{
   sessionStorage.setItem('fixture-long-worker-stage',String(i));return performance.now();
  },i);
  await page.waitForFunction(i=>document.querySelector('[data-worker-message="live-turn/assistant/live"]')?.textContent.includes('实时追加 '+i+'。'),i);
  append.push(await page.evaluate(({i,started})=>{
   const all=window.fixtureLongWorkerReads.filter(read=>read.at>=started&&read.stage===i);
   const observation=all.find(read=>['WorkerTaskObservation','WorkerTaskUpdates'].includes(read.method));
   return {frameMs:Math.round(performance.now()-observation.at),observationBytes:observation.bytes,
    historyBytes:all.filter(read=>['WorkerTaskHistory','WorkerTaskConversation'].includes(read.method)).reduce((bytes,read)=>bytes+read.bytes,0)};
  },{i,started}));
 }
 const bottom=await scroll.evaluate(el=>el.scrollHeight-el.clientHeight-el.scrollTop);
 check(Math.abs(bottom)<=2,'stream append stopped following the latest message');
 if(baseline)return {mode,first,append};

 check(!await page.locator('.worker-chat-earlier').count(),'manual history control is still present');
 const approved=page.locator('.interaction-trigger');
 check(await approved.count()===1,'standalone workbench has more than one approval entry');
 await page.locator('.interaction-collapse').click();
 // Start the paging probe after the newly auto-opened drawer has closed.
 await approved.evaluate(node=>Promise.all(node.closest('.interaction-entry').getAnimations().map(a=>a.finished)));
 const oldHead=await page.locator('article[data-worker-message]').first().getAttribute('data-worker-message');
 await page.evaluate(()=>{window.fixtureHoldWorkerPage=true;});
 await scroll.hover();
 await page.mouse.wheel(0,-10000000);
 await page.waitForFunction(()=>typeof window.fixtureReleaseWorkerPage==='function');
 const before=await page.locator('[data-worker-message="'+oldHead+'"]').evaluate(el=>el.getBoundingClientRect().top);
 await page.evaluate(()=>{window.fixtureHoldWorkerPage=false;window.fixtureReleaseWorkerPage();});
 await page.waitForFunction(id=>document.querySelector('article[data-worker-message]')?.dataset.workerMessage!==id,oldHead);
 const after=await page.locator('[data-worker-message="'+oldHead+'"]').evaluate(el=>el.getBoundingClientRect().top);
 check(Math.abs(after-before)<=2,'prepending shifted the reading anchor: '+(after-before));
 await page.screenshot({path:out+'/after-prepend.png'});
 const original=page.locator('[data-worker-message="long-01-input"]');
 for(let i=0;i<8&&!await original.count();i++){
  const head=await page.locator('article[data-worker-message]').first().getAttribute('data-worker-message');
  await page.mouse.wheel(0,-10000000);
  await page.waitForFunction(id=>document.querySelector('article[data-worker-message]')?.dataset.workerMessage!==id,head);
 }
 const complete=await page.evaluate(()=>{
  const source=window.fixtureLongWorker.at(-1).pages.toReversed().flatMap(page=>page.history.items).filter(row=>row.kind==='user'||row.kind==='assistant');
  const shown=[...document.querySelectorAll('article[data-worker-message]')];
  const normalized=value=>value?.replace(/\s+/g,'');
  const ids=shown.map(node=>node.dataset.workerMessage),original=source.map(row=>row.historyId);
  const full=[1,24,48].flatMap(n=>['long-'+String(n).padStart(2,'0')+'-input','long-'+String(n).padStart(2,'0')+'/assistant/final']);
  return {count:shown.length,expected:source.length,order:ids.join()===original.join(),full:full.map(id=>{
   const row=source.find(row=>row.historyId===id);
   const element=shown.find(node=>node.dataset.workerMessage===id)?.querySelector('.markdown-body');
   return [id,normalized(element?.textContent)===normalized(row?.text)];
  })};
 });
 check(complete.order&&complete.full.every(([,equal])=>equal),'first, middle, last or steer text changed: '+JSON.stringify(complete));
 const historic=page.locator('[data-worker-page="earlier"] [data-worker-message="long-01/tool/read"]');
 check(!await historic.locator('.worker-tool-payload,.worker-group-count').count(),'historic output rendered ahead of disclosure');
 const read=historic.locator('.worker-tool-summary');
 check((await read.innerText()).replace(/\s+/g,' ').trim()==='已读取 records/report.txt','historic read lost its action or target');
 check(!await historic.locator('button,.worker-caret,[aria-expanded]').count(),'historic title-only row received a file grant or disclosure');
 await page.screenshot({path:out+'/after-earliest-tools.png'});
 const held=await scroll.evaluate(el=>el.scrollTop);
 await page.evaluate(()=>{sessionStorage.setItem('fixture-long-worker-stage','6');});
 await page.waitForFunction(()=>window.fixtureLongWorkerReads.some(read=>read.stage===6&&read.method==='WorkerTaskUpdates'));
 check(Math.abs((await scroll.evaluate(el=>el.scrollTop))-held)<=2,'completion jumped away from earlier history');
 const latest=page.getByRole('button',{name:'回到最新'});
 const jump=await latest.boundingBox(),request=await approved.boundingBox();
 check(jump&&request&&jump.y+jump.height<=request.y,'pending request covered the return button');
 await latest.click();
 await page.waitForFunction(()=>{const el=document.querySelector('.worker-chat-scroll');return Math.abs(el.scrollHeight-el.clientHeight-el.scrollTop)<=2;}).catch(()=>{throw Error('jump to latest did not reach the bottom');});
 await page.reload();
 await live.getByText(/实时追加 5。/).waitFor();
 check(!await original.count(),'reopen eagerly rendered earlier pages');
 check(Math.abs(await scroll.evaluate(el=>el.scrollHeight-el.clientHeight-el.scrollTop))<=2,'reopen moved away from the latest text');
 await page.screenshot({path:out+'/after-reopen.png'});

 await page.setViewportSize({width:430,height:800});
 await page.goto(origin+'/?surface=context&fixture=worker-long-history&lang=zh-CN');
 await page.evaluate(()=>localStorage.setItem('caelis.chat.split',JSON.stringify({open:true,task:'fixture-long-history',ratio:.5})));
 await page.reload();
 await live.getByText(/实时追加 5。/).waitFor();
 check(await approved.count()===1,'narrow shared window duplicated the #377 bell');
 check(await page.locator('[data-interaction-drawer]').getAttribute('data-count')==='1','the original approval was counted more than once');
 await page.locator('.approval-dock-panel').waitFor();
 await page.getByRole('heading',{name:'检查隔离记录',exact:true}).waitFor();
 await page.screenshot({path:out+'/after-narrow-approval.png'});
 return {mode,first,append,complete,anchorDeltaPx:after-before};
}
