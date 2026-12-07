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
 const groups=page.locator('.worker-tool-group');
 const group=id=>groups.filter({has:page.locator('[data-worker-message="'+id+'"]')});
 const callIDs=(prefix,count)=>Array.from({length:count},(_,i)=>'fixture-turn/tool/'+prefix+'-'+String(i).padStart(3,'0'));
 const cloneIDs=callIDs('clone',110),testIDs=callIDs('go',34);
 const clone=group(cloneIDs[0]),go=group(testIDs[0]);
 const rows=group=>group.locator('.worker-tool-rows > [data-worker-message]');
 const assertGroup=async (group,ids,label)=>{
  await group.locator('.worker-group-count').getByText('工具调用（'+ids.length+'）',{exact:true}).waitFor();
  const actual=await rows(group).evaluateAll(elements=>elements.map(e=>e.dataset.workerMessage));
  check(actual.join()===ids.join(),label+' has incorrect expanded order or membership');
 };
 const assertBoundary=async ()=>{
  const first=await page.locator('.worker-turn').last().evaluate(turn=>[...turn.children].slice(0,5).map(element=>
   element.dataset.workerMessage??element.querySelector('.worker-group-label')?.textContent));
  check(first[0]==='fixture-input'&&first[1]==='fixture-turn/assistant/clone'&&
   first[2]?.startsWith('运行 git clone fixture worktree')&&first[3]==='fixture-turn/assistant/test'&&
   first[4]?.startsWith('运行 Go 测试'),'tool groups crossed the original message boundaries: '+first.join('|'));
 };
 await page.setViewportSize({width:1120,height:780});
 await page.goto(url);
 await stage(0);await page.reload();
 await page.getByText('正在克隆仓库并核对文件。',{exact:true}).waitFor();
 await stage(1);
 await assertGroup(clone,cloneIDs.slice(0,70),'initial activity');
 await stage(2);
 await assertGroup(clone,cloneIDs,'closed clone group');
 await assertGroup(go,testIDs,'test group');
 await assertBoundary();
 await go.locator('> button .worker-spinner').waitFor({state:'attached'});
 await go.locator('> button').click();
 await page.screenshot({path:out+'/detailed-summaries.png'});

 await clone.locator('> button').click();
 await rows(clone).first().waitFor();
 await rows(clone).first().locator('> button').click();
 await rows(clone).first().locator('.worker-tool-output').waitFor();
 await page.screenshot({path:out+'/expanded-native-call.png'});
 await stage(3);
 await page.waitForFunction(()=>window.fixtureToolReplayReads.includes('status-and-output-updates'));
 await assertGroup(clone,cloneIDs,'closed group after cache pressure');
 await assertGroup(go,testIDs,'existing calls after outputs grew');
 await go.locator('> button .worker-spinner').waitFor({state:'detached'});
 check(await clone.locator('> button').getAttribute('aria-expanded')==='true','history recovery replaced the original disclosure');
 await assertBoundary();
 await clone.locator('> button').click();

 // The earlier page adds a different group and does not shift or renumber either later group.
 await page.locator('.worker-chat-earlier').click();
 await page.getByText('读取 3 个文件 · go.mod',{exact:true}).waitFor();
 await page.getByText('工具调用（4）',{exact:true}).waitFor();
 await assertGroup(clone,cloneIDs,'closed group after earlier page');
 await assertGroup(go,testIDs,'test group after earlier page');
 await page.getByText('读取 3 个文件 · go.mod',{exact:true}).scrollIntoViewIfNeeded();
 await page.screenshot({path:out+'/earlier-page.png'});

 await stage(4);
 await assertGroup(go,callIDs('go',35),'test group after one new invocation');
 await assertGroup(clone,cloneIDs,'closed group during append');
 await page.getByText('核心 Go 包的 race 测试通过。',{exact:true}).waitFor();
 await page.evaluate(()=>sessionStorage.setItem('fixture-tool-replay-hold-history','1'));
 await page.reload();
 const partial=groups.first();
 await partial.locator('.worker-group-count').getByText(/^已加载 /).waitFor();
 const partialCount=await rows(partial).count();
 check(partialCount>0&&partialCount<110,'cold window incorrectly claims a full group');
 check((await partial.locator('.worker-group-count').textContent()).includes(String(partialCount)),'loaded count disagrees with available details');
 await page.screenshot({path:out+'/bounded-window.png'});
 await page.evaluate(()=>{
  sessionStorage.removeItem('fixture-tool-replay-hold-history');
  window.fixtureReleaseToolHistory();
 });
 await assertGroup(go,callIDs('go',35),'reopened test group from persisted session');
 await assertGroup(clone,cloneIDs,'reopened clone group from persisted session');
 await assertBoundary();
 await page.screenshot({path:out+'/reopened-after-append.png'});
 check(!errors.length,errors.join('\n'));
 console.log('PASS original order and counts: 70, 110/34, 110/34 after updates, 110/35 after new call and reopen');
}
