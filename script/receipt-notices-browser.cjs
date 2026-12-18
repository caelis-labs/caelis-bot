// Run in the isolated native preview (interaction-drawer, context surface) or
// in a paired cmd/web-fixture -receipt-notices session. No real requests.
async page=>{
 const url=new URL(page.url());
 const web=!url.searchParams.has('fixture');
 const check=(value,message)=>{if(!value)throw Error(message);};
 const bell=page.locator('.history-surface > footer .interaction-trigger');
 const panel=page.locator('.history-surface > footer .approval-dock-panel');
 const entry=page.locator('[data-interaction-drawer]');
 const row=panel.locator('.interaction-form:not([hidden])');
 const next=panel.getByRole('button',{name:'下一项',exact:true});
 const editor=page.locator('.history-surface .composer-editor');
 const calls=[];
 page.on('request',request=>{
  const method=new URL(request.url()).pathname;
  if(/\/(question-receipt|answer-question|dismiss-question|decide)$/.test(method))calls.push({method,args:request.postDataJSON()?.args});
 });
 const out='output/playwright/interaction-notices';
 const load=async stage=>{
  if(web)await page.goto(url.origin+'/#/chat');
  else {
   await page.goto(url.origin+'/?surface=context&lang=zh-CN&fixture=interaction-drawer&questionCase='+stage);
   if(stage==='receipts-expired'){
    await page.evaluate(()=>localStorage.removeItem('caelis.chat.split'));
    await page.reload();
   }
  }
  await editor.waitFor();
 };
 const count=async n=>{
  if(!n){await entry.waitFor({state:'detached'});return;}
  await entry.and(page.locator('[data-count="'+n+'"]')).waitFor();
 };
 await page.emulateMedia({colorScheme:'dark'});
 await page.setViewportSize({width:390,height:710});
 if(!web){
  await load('receipts-expired');
  await count(0);
  await page.reload();
  await editor.waitFor();
  await count(0);
  await page.getByText('Q16',{exact:true}).waitFor();
  check(await page.getByText('Q17',{exact:true}).isVisible(),'Q17 historical record was lost');
 }
 await load('receipts-mixed');
 await count(web?3:2);
 await panel.waitFor();
 await panel.locator('.interaction-collapse').click();
 await editor.fill('保留这段未发送的草稿');
 await bell.click();
 await page.locator('[data-interaction-drawer][data-state=expanded]:not([data-guarded])').waitFor();
 check(await editor.evaluate(node=>node===document.activeElement),'opening changed focus');
 check(await panel.evaluate(node=>{const r=node.getBoundingClientRect(),editor=document.querySelector('.composer-editor').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.bottom<editor.top&&node.scrollWidth<=node.clientWidth+1;}),'panel clipped or obscured the editor');
 check(await page.locator('.desktop-window-tools .interaction-trigger').count()===0,'old toolbar entry remains');
 check(await page.locator('footer .interaction-trigger').count()===1,'duplicate or missing composer entry');
 await page.keyboard.press('Tab');
 check(await panel.evaluate(node=>node.contains(document.activeElement)),'Tab missed the opened panel');
 await editor.click();
 await panel.waitFor({state:'hidden'});
 check(await editor.textContent()==='保留这段未发送的草稿','outside click changed the draft');
 await bell.click();
 await panel.waitFor();
 if(web){
  await row.getByRole('button',{name:'拒绝',exact:true}).waitFor();
  check(await row.getByRole('button',{name:'关闭通知',exact:true}).count()===0,'approval can be hidden as an exception');
  await next.click();
 }
 if(!await row.getByText('Q18',{exact:true}).count())await next.click();
 await row.getByText('Q18',{exact:true}).waitFor();
 check(await row.getByText('投递结果待核对',{exact:true}).isVisible(),'unknown status not shown');
 check(await panel.evaluate(node=>node.scrollWidth<=node.clientWidth+1),'receipt controls overflow at narrow width');
 await page.screenshot({path:out+'/'+(web?'web':'desktop')+'-narrow-notice.png'});
 await row.getByRole('button',{name:'检查回执',exact:true}).click();
 await row.getByText('已检查 · 投递结果仍待确认',{exact:true}).waitFor();
 if(web)check(calls.length===1&&calls[0].method.endsWith('/question-receipt')&&calls[0].args[0]==='Q18'&&calls[0].args[1]==='isolated-Q18'&&calls[0].args[2]==='fixture-attempt-Q18','read did not use original identity or replayed an operation');
 else check(await page.evaluate(()=>window.fixtureReceiptReads?.length===1&&window.fixtureReceiptReads[0][0]==='Q18'&&!window.fixtureQuestionResult),'desktop read replayed');
 await row.getByRole('button',{name:'关闭通知',exact:true}).click();
 await count(web?2:1);
 check(await panel.evaluate(node=>node.contains(document.activeElement)),'focus left remaining requests after closing a notice');
 check(await panel.getByText('Q18',{exact:true}).count()===0,'dismissed receipt remains in queue');
 if(!web){
  await page.evaluate(()=>window.fixtureInteractionStage('receipts-mixed'));
  await count(1);
  await page.evaluate(()=>{dispatchEvent(new Event('history-close'));dispatchEvent(new Event('history-open'));});
 }
 await page.reload();
 await count(web?2:1);
 if(await bell.isVisible())await bell.click();
 await panel.waitFor();
 if(web)await next.click();
 await row.getByRole('heading',{name:'验收记录用哪种格式？'}).waitFor();
 check(await row.getByRole('button',{name:'关闭通知',exact:true}).count()===0,'pending question can be silenced');
 const answer=row.getByRole('textbox',{name:'你的回答'});
 await answer.fill('暂时保存');
 await page.keyboard.press('Escape');
 await panel.waitFor({state:'hidden'});
 await count(web?2:1);
 if(await bell.isVisible())await bell.click();
 check(await answer.inputValue()==='暂时保存','collapse discarded the answer draft');
 await page.screenshot({path:out+'/'+(web?'web':'desktop')+'-narrow-pending.png'});
 if(web){
  await page.getByRole('button',{name:'打开任务面板'}).click();
  await page.locator('.desktop-worker-list').getByText('等待测试确认',{exact:true}).click();
  const worker=page.locator('.desktop-worker-pane');
  await worker.locator('[data-interaction-drawer][data-count="2"]').waitFor();
  await worker.locator('.approval-dock-panel').waitFor();
  await worker.getByRole('button',{name:'拒绝',exact:true}).waitFor();
  check(calls.length===1,'closing, reload or Worker navigation dispatched a request');
 }else{
  await page.goto(url.origin+'/?surface=worker-task&task=fixture-drawer-worker&lang=zh-CN&fixture=interaction-drawer&questionCase=receipts-mixed');
  const worker=page.locator('.worker-controls');
  await worker.locator('[data-interaction-drawer][data-count="1"]').waitFor();
  await worker.locator('.approval-dock-panel').waitFor();
  await worker.getByRole('heading',{name:'验收记录用哪种格式？'}).waitFor();
  check(!await page.evaluate(()=>window.fixtureQuestionResult),'restoration submitted a pending question');
  await load('receipts-retry');
  await count(2);
  await page.clock.install();
  await page.evaluate(()=>window.fixtureInteractionStage('receipts-expiring'));
  await count(1); // The old receipt is still dismissed.
  await page.evaluate(()=>window.fixtureInteractionStage('receipts-expiring-fresh'));
  await page.clock.runFor(1000);
  await count(2);
  await page.clock.fastForward(4500);
  await count(1);
  check(!await page.evaluate(()=>window.fixtureQuestionResult),'expiry dispatched an operation');
 }
 console.log('PASS '+(web?'Web HTTP':'desktop React')+' original receipt read only, expired count, dismiss, reload, draft, keyboard and Worker scope');
}
