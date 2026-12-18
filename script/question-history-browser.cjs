// Exercises the built renderer with synthetic history and transport receipts.
async page=>{
 const root=new URL(page.url()).origin;
 const fixture=root+'/?surface=context&lang=zh-CN&fixture=interaction-drawer&questionCase=';
 const question=page.locator('[data-message-id="fixture-wrap-question"]');
 const answer=page.locator('[data-message-id="fixture-wrap-answer"]');
 const original='isolatedhistorytoken'.repeat(16);
 const check=(condition,message)=>{if(!condition)throw Error(message);};

 async function bounds(row,selector){
  const text=row.locator(selector);
  await text.waitFor();
  const dimensions=await text.evaluate(node=>{
   const bubble=node.closest('.message').getBoundingClientRect();
   const range=document.createRange();
   range.selectNodeContents(node);
   const lines=[...range.getClientRects()];
   return {
    lineCount:lines.length,
    inside:lines.every(line=>line.left>=bubble.left-.5&&line.right<=bubble.right+.5&&
     line.top>=bubble.top-.5&&line.bottom<=bubble.bottom+.5),
   };
  });
  check((await text.textContent()).includes(original),'the complete continuous token was lost');
  check(dimensions.lineCount>2&&dimensions.inside,'text was clipped or escaped its bubble: '+JSON.stringify(dimensions));
  return dimensions.lineCount;
 }

 await page.setViewportSize({width:1380,height:900});
 await page.goto(fixture+'question-wrap-pending');
 await page.evaluate(()=>localStorage.removeItem('caelis.chat.split'));
 await page.reload();
 await question.getByText('等待回答',{exact:true}).waitFor();
 await bounds(question,'.interaction-history p > span');
 await page.screenshot({path:'output/playwright/question-history/wide-pending.png'});

 await page.goto(fixture+'question-wrap-accepted');
 await page.reload(); // Rehydrate durable terminal states through the history renderer.
 const wideQuestion=await bounds(question,'.interaction-history p > span');
 const wideAnswer=await bounds(answer,'.interaction-reply-context');
 await answer.getByText('保留隔离测试的完整记录。',{exact:true}).waitFor();
 check(await question.locator('.interaction-history small').count()===0,'question has a status node after success');
 check(await answer.locator('.interaction-reply-status').count()===0,'answer has a status node after success');
 await page.screenshot({path:'output/playwright/question-history/wide-answered.png'});

 const split=page.locator('.desktop-split-toggle');
 if(await split.getAttribute('aria-expanded')==='false')await split.click();
 await page.locator('.desktop-worker-pane').waitFor();
 await page.setViewportSize({width:880,height:940});
 const splitQuestion=await bounds(question,'.interaction-history p > span');
 const splitAnswer=await bounds(answer,'.interaction-reply-context');
 check(splitQuestion>wideQuestion&&splitAnswer>wideAnswer,'narrow split did not exercise additional wrapping');
 check(await answer.locator('.interaction-reply-status').count()===0,'split reintroduced the answer status');
 await page.screenshot({path:'output/playwright/question-history/narrow-split-answered.png'});

 for(const state of ['sending','unknown','rejected']){
  await page.goto(fixture+'question-wrap-'+state);
  await answer.locator('.interaction-reply-status').waitFor();
  check((await answer.locator('.interaction-reply-status').textContent()).trim()!=='已回答','real delivery status was hidden');
 }
 await page.goto(fixture+'sent-receipt');
 await page.evaluate(()=>localStorage.removeItem('caelis.interaction-notice.closed:approval:fixture-drawer-command'));
 await page.reload();
 const bell=page.locator('.interaction-trigger');
 await page.locator('.approval-dock-panel').waitFor();
 const panel=page.locator('.approval-dock-panel');
 check(await panel.locator('.approval-choices').count()===0,'sent decision was offered again');
 await panel.getByRole('button',{name:'关闭通知',exact:true}).click();
 await bell.waitFor({state:'detached'});
 await page.reload();
 await page.locator('.composer-editor').waitFor();
 check(await bell.count()===0,'dismissed receipt reappeared or left an empty entry');
 check(await page.evaluate(()=>!window.fixtureDecision&&!window.fixtureQuestionResult),'UI cleanup dispatched a request');
 return {wideQuestion,wideAnswer,splitQuestion,splitAnswer};
}
