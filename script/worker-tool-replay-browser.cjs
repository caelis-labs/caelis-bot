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
 const cloneSummary='已运行命令、读取文件、搜索文件并编辑文件';
 const goSummary='已运行命令';
 const rows=group=>group.locator('.worker-tool-rows > [data-worker-message]');
 const ensureExpanded=async trigger=>{
  if(await trigger.getAttribute('aria-expanded')==='false')await trigger.click();
 };
 const assertSummaryOnly=async (group,expected,label)=>{
  await group.locator(':scope > button .worker-group-label').getByText(expected,{exact:true}).waitFor();
  check(await group.locator('.worker-group-count').count()===0,label+' leaked tool count in summary');
  const text=(await group.locator(':scope > button').textContent()).trim();
  check(!/git clone|go test|go\.mod|history\.go|\d/.test(text),label+' leaked command/path/count in summary: '+text);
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
 const assertBoundary=async (container,label)=>{
  const first=await container.evaluate(el=>[...el.children].map(element=>
   element.dataset.workerMessage??element.querySelector('.worker-group-label')?.textContent?.trim()));
  const expected=container===latestTurn
   ? ['fixture-input','fixture-turn/assistant/clone',cloneSummary,'fixture-turn/assistant/test',goSummary]
   : ['fixture-turn/assistant/clone',cloneSummary,'fixture-turn/assistant/test',goSummary];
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
 await assertBoundary(latestTurn,'running stage 2');
 await assertGroup(clone,cloneSummary,cloneIDs,'closed clone group',{collapseAfter:true});
 await assertGroup(go,goSummary,testIDs,'test group');
 await page.screenshot({path:out+'/detailed-summaries.png'});

 // Expand clone group and inspect the first native call detail + output.
 await ensureExpanded(clone.locator(':scope > button'));
 await rows(clone).first().waitFor();
 check((await rows(clone).first().textContent()).includes('git clone fixture worktree'),'expanded clone detail lost command title');
 await rows(clone).first().locator(':scope > button').click();
 await rows(clone).first().locator('.worker-tool-output').waitFor();
 await page.screenshot({path:out+'/expanded-native-call.png'});

 await stage(3);
 await page.waitForFunction(()=>window.fixtureToolReplayReads.includes('status-and-output-updates'));
 await assertGroup(clone,cloneSummary,cloneIDs,'closed group after cache pressure');
 await assertGroup(go,goSummary,testIDs,'existing calls after outputs grew',{collapseAfter:true});
 await go.locator(':scope > button .worker-spinner').waitFor({state:'detached'});
 check(await clone.locator(':scope > button').getAttribute('aria-expanded')==='true','history recovery replaced the original disclosure');
 await assertBoundary(latestTurn,'running stage 3');
 await clone.locator(':scope > button').click();

 // Earlier completed turn defaults to collapsed; expanding reveals action summary & 4 read details.
 await page.locator('.worker-chat-scroll').hover();
 await page.mouse.wheel(0,-100000);
 const earlierTurn=turns.first();
 await earlierTurn.getByText('已核对工程配置。',{exact:true}).waitFor();
 const earlierProcessTrigger=earlierTurn.locator(':scope > .worker-turn-process > button');
 check(await earlierProcessTrigger.getAttribute('aria-expanded')==='false','earlier completed turn did not default to collapsed');
 check((await earlierProcessTrigger.textContent()).trim()==='已完成','earlier turn collapsed label mismatch');
 await earlierProcessTrigger.click();
 const earlierGroup=earlierTurn.locator('.worker-tool-group').first();
 await assertSummaryOnly(earlierGroup,'已读取文件','earlier turn read group');
 await ensureExpanded(earlierGroup.locator(':scope > button'));
 const earlierReadTitles=await rows(earlierGroup).locator('.worker-tool-title').allTextContents();
 check(JSON.stringify(earlierReadTitles)===JSON.stringify(['go.mod','README.md','internal/worker/history.go','go.mod']),
  'earlier turn expanded read details mismatch: '+JSON.stringify(earlierReadTitles));
 await earlierGroup.scrollIntoViewIfNeeded();
 await page.screenshot({path:out+'/earlier-page.png'});

 // Stage 4: Turn completes -> auto-collapses process, showing input and final answer outside.
 await stage(4);
 await latestTurn.getByText('核心 Go 包的 race 测试通过。',{exact:true}).waitFor();
 const latestProcessTrigger=latestProcess.locator(':scope > button');
 await latestProcessTrigger.waitFor();
 check(await latestProcessTrigger.getAttribute('aria-expanded')==='false','completed turn did not auto-collapse');
 await ensureExpanded(latestProcessTrigger);
 await assertBoundary(latestProcessBody,'completed expanded stage 4');
 await assertGroup(clone,cloneSummary,cloneIDs,'closed group during append',{collapseAfter:true});
 await assertGroup(go,goSummary,callIDs('go',35),'test group after one new invocation',{collapseAfter:true});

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
 await assertGroup(go,goSummary,callIDs('go',35),'reopened test group from persisted session',{collapseAfter:true});
 await assertBoundary(latestProcessBody,'reopened persisted stage 4');
 await page.screenshot({path:out+'/reopened-after-append.png'});
 check(!errors.length,errors.join('\n'));
 console.log('PASS action summaries and expanded details: 70, 110/34, 110/34 after updates, 110/35 after completion and reopen');
 return {passed:true,cloneRows:110,goRows:35,earlierReadRows:4,partialCount,errors:errors.length};
}
