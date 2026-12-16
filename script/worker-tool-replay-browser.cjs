// Serve the built frontend with script/bubble-preview.mjs and
// BOT_WORKER_TIMELINE_REPLAY set to the export from TestWorkerLongToolTimelineReplay.
async page=>{
 const base=new URL(page.url()).origin;
 const out='output/playwright/worker-tool-replay';
 const url=base+'/?surface=worker-task&task=fixture-long-tools&fixture=worker-tool-replay&lang=zh-CN';
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const check=(ok,label)=>{if(!ok)throw Error(label);};
 const stage=value=>page.evaluate(value=>sessionStorage.setItem('fixture-tool-replay-stage',String(value)),value);
 const turns=page.locator('.worker-turn');
 const latestTurn=turns.last();
 const latestProcess=latestTurn.locator(':scope > .worker-turn-process');
 const latestProcessBody=latestProcess.locator('.worker-turn-process-body');
 const latestGroups=latestTurn.locator('.worker-tool-group');
 const clone=latestGroups.nth(0),go=latestGroups.nth(1);
 const callIDs=(prefix,count)=>Array.from({length:count},(_,i)=>'fixture-turn/tool/'+prefix+'-'+String(i).padStart(3,'0'));
 const cloneIDs=callIDs('clone',110),testIDs=callIDs('go',34);
 const cloneSummary='已运行命令、读取文件、搜索内容并编辑文件';
 const running='正在运行命令',ran='已运行命令';
 const rows=group=>group.locator('.worker-tool-rows > [data-worker-message]');
 const checkCalls=async()=>{
  const labels=['已运行 git clone fixture worktree','已读取 internal/worker/history.go','已搜索 worker transcript','已编辑 internal/worker/history.go'];
  const headings=['命令输出','读取文件','搜索内容','编辑文件'];
  for(const [i,label] of labels.entries()){
   const row=rows(clone).nth(i),button=row.locator(i===1||i===2?'.worker-tool-summary':':scope > button');
   check((await button.innerText()).replace(/\s+/g,' ').trim()===label,'wrong ACP row '+i);
   if(i===1||i===2){
    check(!await row.locator('button,.worker-caret,.worker-tool-payload').count(),'empty read-only disclosure');
    continue;
   }
   await ensureExpanded(button);
   await row.locator('.worker-tool-output').waitFor();
   check(await row.locator('.worker-command-heading > span').first().innerText()===headings[i],'wrong ACP detail '+i);
   check(!await row.locator('.worker-command-line,.copy-text').count()&&
    !(await row.locator('.worker-command-result').innerText()).includes('退出码'),'invented shell data from ACP title '+i);
   await button.click();
  }
 };
 const ensureExpanded=async trigger=>{
  if(await trigger.getAttribute('aria-expanded')==='false')await trigger.click();
 };
 const assertSummaryOnly=async (group,expected,label)=>{
  await group.locator(':scope > button .worker-group-label').getByText(expected,{exact:true}).waitFor();
  check(await group.locator('.worker-group-count').count()===0,label+' leaked tool count in summary');
  const text=(await group.locator(':scope > button').textContent()).trim();
  check(!/git clone|go test|go\.mod|history\.go/.test(text),label+' leaked command/path in summary: '+text);
 };
 const assertGroup=async (group,expectedSummary,ids,label,{collapseAfter=false}={})=>{
  await assertSummaryOnly(group,expectedSummary,label);
  const trigger=group.locator(':scope > button');
  const wasExpanded=await trigger.getAttribute('aria-expanded')==='true';
  await ensureExpanded(trigger);
  await page.waitForFunction(({selector,expectedCount,firstID})=>{
   const all=[...document.querySelectorAll(selector)];
   const match=all.find(el=>el.querySelector('[data-worker-message="'+firstID+'"]'));
   return match&&match.querySelectorAll('.worker-tool-rows > [data-worker-message]').length===expectedCount;
  },{selector:'.worker-turn:last-child .worker-tool-group',expectedCount:ids.length,firstID:ids[0]});
  const actual=await rows(group).evaluateAll(elements=>elements.map(e=>e.dataset.workerMessage));
  check(actual.join()===ids.join(),label+' has incorrect expanded order or membership');
  if(collapseAfter&&!wasExpanded)await trigger.click();
 };
 const assertBoundary=async (label,summary)=>{
  const first=await latestProcessBody.evaluate(el=>[...el.children].map(element=>
   element.dataset.workerMessage??element.querySelector('.worker-group-label')?.textContent?.trim()));
  const expected=['fixture-turn/assistant/clone',cloneSummary,'fixture-turn/assistant/test',summary];
  check(await latestTurn.locator(':scope > [data-worker-message="fixture-input"]').isVisible(),label+' hid the original input');
  check(JSON.stringify(first.slice(0,expected.length))===JSON.stringify(expected),
   label+' tool groups crossed the original message boundaries: '+first.join('|'));
 };

 await page.setViewportSize({width:1120,height:780});
 await page.goto(url);
 await stage(0);await page.reload();
 await page.getByText('正在克隆仓库并核对文件。',{exact:true}).waitFor();
 await stage(1);
 await assertGroup(clone,cloneSummary,cloneIDs.slice(0,70),'initial activity',{collapseAfter:true});

 await stage(2);
 await go.locator(':scope > button .worker-spinner').waitFor({state:'attached'});
 await assertBoundary('running stage 2',running);
 await assertGroup(clone,cloneSummary,cloneIDs,'closed clone group',{collapseAfter:true});
 await assertGroup(go,running,testIDs,'test group');
 await page.screenshot({path:out+'/detailed-summaries.png'});

 // Expand clone group and inspect the first native call detail + output.
 await ensureExpanded(clone.locator(':scope > button'));
 await rows(clone).first().waitFor();
 await checkCalls();
 await rows(clone).first().locator(':scope > button').click();
 await rows(clone).first().locator('.worker-tool-output').waitFor();
 await page.screenshot({path:out+'/expanded-native-call.png'});

 await stage(3);
 await page.waitForFunction(()=>window.fixtureToolReplayReads.includes('status-and-output-updates'));
 await assertGroup(clone,cloneSummary,cloneIDs,'closed group after cache pressure');
 await assertGroup(go,ran,testIDs,'existing calls after outputs grew',{collapseAfter:true});
 await go.locator(':scope > button .worker-spinner').waitFor({state:'detached'});
 check(await clone.locator(':scope > button').getAttribute('aria-expanded')==='true','history recovery replaced the original disclosure');
 await assertBoundary('running stage 3',ran);
 await clone.locator(':scope > button').click();

 // This older ACP output has no recorded turn outcome or final phase.
 await page.locator('.worker-chat-scroll').hover();
 await page.mouse.wheel(0,-100000);
 const earlierTurn=turns.first();
 await earlierTurn.getByText('已核对工程配置。',{exact:true}).waitFor();
 const earlierProcessTrigger=earlierTurn.locator(':scope > .worker-turn-process > button');
 check(await earlierProcessTrigger.getAttribute('aria-expanded')==='true','history without a final reply was hidden');
 check((await earlierProcessTrigger.textContent()).trim()==='执行记录','unconfirmed turn was labelled completed');
 const earlierGroup=earlierTurn.locator('.worker-tool-group').first();
 await assertSummaryOnly(earlierGroup,'已读取文件','earlier turn read group');
 await ensureExpanded(earlierGroup.locator(':scope > button'));
 const earlierReadTitles=await rows(earlierGroup).locator('.worker-tool-title').allTextContents();
 check(JSON.stringify(earlierReadTitles)===JSON.stringify(['go.mod','README.md','internal/worker/history.go','go.mod']),
  'earlier turn expanded read details mismatch: '+JSON.stringify(earlierReadTitles));
 await earlierGroup.scrollIntoViewIfNeeded();
 await page.screenshot({path:out+'/earlier-page.png'});

 // Opening tool details pins their parent process even as the final reply moves outside.
 await stage(4);
 await latestTurn.locator(':scope > article.assistant').getByText('核心 Go 包的 race 测试通过。',{exact:true}).waitFor();
 const latestProcessTrigger=latestProcess.locator(':scope > button');
 await latestProcessTrigger.waitFor();
 check(await latestProcessTrigger.getAttribute('aria-expanded')==='true','completion hid manually opened tool details');
 await assertBoundary('completed expanded stage 4',ran);
 await assertGroup(clone,cloneSummary,cloneIDs,'closed group during append',{collapseAfter:true});
 await assertGroup(go,ran,callIDs('go',35),'test group after one new invocation',{collapseAfter:true});

 // Bounded cold window while history is held: completed turn stays collapsed with no counts,
 // and expanding reveals the bounded subset before persisted history restores all 110 + 35 rows.
 await page.evaluate(()=>sessionStorage.setItem('fixture-tool-replay-hold-history','1'));
 await page.reload();
 await latestTurn.getByText('核心 Go 包的 race 测试通过。',{exact:true}).waitFor();
 check(await latestProcessTrigger.getAttribute('aria-expanded')==='false','reopened completed turn did not default to collapsed');
 check(await page.locator('.worker-group-count').count()===0,'bounded cold window leaked count');
 await ensureExpanded(latestProcessTrigger);
 const partial=latestGroups.first();
 await ensureExpanded(partial.locator(':scope > button'));
 const partialCount=await rows(partial).count();
 check(partialCount>0&&partialCount<110,'cold window incorrectly claims a full group: '+partialCount);
 check(await page.locator('.worker-group-count').count()===0,'expanded cold window leaked count');
 await page.screenshot({path:out+'/bounded-window.png'});

 await page.evaluate(()=>{
  sessionStorage.removeItem('fixture-tool-replay-hold-history');
  window.fixtureReleaseToolHistory();
 });
 check(await latestProcessTrigger.getAttribute('aria-expanded')==='true','history release collapsed manually expanded turn');
 await assertGroup(clone,cloneSummary,cloneIDs,'reopened clone group from persisted session',{collapseAfter:true});
 await assertGroup(go,ran,callIDs('go',35),'reopened test group from persisted session',{collapseAfter:true});
 await assertBoundary('reopened persisted stage 4',ran);
 await page.screenshot({path:out+'/reopened-after-append.png'});
 await ensureExpanded(clone.locator(':scope > button'));
 await checkCalls();
 check(!errors.length,errors.join('\n'));
 console.log('PASS action summaries and expanded details: 70, 110/34, 110/34 after updates, 110/35 after completion and reopen');
 return {passed:true,cloneRows:110,goRows:35,earlierReadRows:4,partialCount,errors:errors.length};
}
