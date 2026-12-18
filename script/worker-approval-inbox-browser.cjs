// Built desktop renderer with the isolated interaction-drawer fixture.
async page=>{
 const out='output/playwright/approval-inbox';
 const url=new URL('/?surface=context&lang=zh-CN&fixture=interaction-drawer&questionCase=inbox',page.url()).href;
 const check=(ok,label)=>{if(!ok)throw Error(label);};
 const trigger=page.locator('.interaction-trigger');
 const panel=page.locator('.approval-dock-panel');
 const active=panel.locator('.interaction-form:not([hidden])');
 const worker=page.locator('.desktop-worker-pane');
 const next=()=>panel.getByRole('button',{name:'下一项'}).click();
 const count=n=>page.waitForFunction(n=>document.querySelectorAll('.interaction-trigger').length===(n?1:0)&&
  Number(document.querySelector('[data-interaction-drawer]')?.dataset.count??0)===n,n);
 const decide=async(id,label,choice)=>{
  check(await active.locator('[data-approval-id]').getAttribute('data-approval-id')===id,'wrong original approval displayed');
  await active.getByRole('button',{name:label,exact:true}).click();
  const original=await page.evaluate(()=>window.fixtureDecision);
  check(original.id===id&&original.choice===choice,'decision lost the original ID or option');
 };
 const cleanTimeline=async()=>{
  check(await page.locator('.interaction-history,[data-message-id="fixture-command-notice"],[data-worker-message="fixture-worker-approval-row"]').count()===0,'legacy approval left a timeline row');
  check(await worker.locator('.worker-message').count()===1,'approval occupied a Worker message slot');
  await worker.locator('.worker-command').waitFor();
 };
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 await page.setViewportSize({width:1240,height:760});
 await page.goto(url);
 await page.evaluate(()=>{
  sessionStorage.removeItem('fixture-approval-inbox');
  localStorage.removeItem('caelis.chat.split');
 });
 await page.reload();
 await count(4);
 await page.evaluate(()=>window.dispatchEvent(new CustomEvent('history-open',{detail:{section:'worker:fixture-drawer-worker'}})));
 await worker.getByText('已核对演练分支，准备检查推送计划。',{exact:true}).waitFor();
 check((await trigger.getAttribute('aria-label')).includes('4 项待处理'),'wrong pending total');
 await page.getByText('请核对这次发布演练。',{exact:true}).waitFor();
 await cleanTimeline();
 check(await page.locator('.history-surface > footer .interaction-trigger').count()===1,'wide split lost shared composer entry');
 if(await trigger.isVisible())await trigger.click();
 check((await panel.innerText()).includes('Neon 独立验收'),'Worker source title absent');
 check((await active.locator('pre code:visible').textContent()).includes('git push --dry-run fixture HEAD'),'original command absent');
 await page.screenshot({path:out+'/split-pending.png'});

 await page.setViewportSize({width:430,height:760});
 await page.reload();
 await worker.locator('.interaction-collapse').click();
 await trigger.getByText('2 项待处理',{exact:true}).waitFor();
 await count(2);
 check(!await page.locator('.desktop-chat-pane').isVisible(),'single column did not switch to the Worker');
 check(await worker.locator('.worker-controls .interaction-trigger').count()===1,'active Worker composer lost its scoped entry');
 check(await page.locator('.desktop-window-tools .interaction-trigger').count()===0,'old toolbar entry remains');
 await trigger.focus();
 await page.keyboard.press('Enter');
 await page.keyboard.press(page.context().browser().browserType().name()==='webkit'?'Alt+Tab':'Tab');
 check(await panel.evaluate(node=>node.contains(document.activeElement)),'keyboard could not reach the drawer');
 await worker.locator('[data-interaction-drawer][data-state=expanded]:not([data-guarded])').waitFor();
 check(await panel.evaluate(node=>{
  const box=node.getBoundingClientRect(),composer=document.querySelector('.worker-compose').getBoundingClientRect();
  return box.left>=0&&box.right<=innerWidth&&box.bottom<composer.top;
 }),'drawer escaped the viewport or covered the Worker composer');
 await panel.getByRole('button',{name:'下一项'}).focus();
 await page.keyboard.press('ArrowRight');
 await panel.locator('[aria-label="第 2 项，共 2 项"]').waitFor();
 check((await active.textContent()).includes('访问令牌'),'user-only form missing');
 await page.screenshot({path:out+'/single-column-reloaded.png'});
 await panel.getByRole('button',{name:'收起',exact:true}).click();
 check(!await panel.isVisible(),'explicit collapse did not close the drawer');
 await trigger.click();
 check((await active.textContent()).includes('访问令牌'),'collapse lost current page');
 await decide('fixture-drawer-form','取消','cancel');
 await count(1);
 await decide('fixture-drawer-command','拒绝','fixture-deny');
 await count(0);
 await page.setViewportSize({width:1240,height:760});
 await count(2);
 if(await trigger.isVisible())await trigger.click();
 check((await panel.innerText()).includes('主对话')||(await panel.innerText()).includes('当前对话'),'resident source label missing');
 await next();
 check((await panel.innerText()).includes('其他任务'),'approval for unselected Worker absent');
 await decide('fixture-drawer-other-approval','拒绝','fixture-deny');
 await count(1);
 await decide('fixture-drawer-url','取消','cancel');
 await count(0);
 await page.reload();
 await count(0);
 await worker.getByText('已核对演练分支，准备检查推送计划。',{exact:true}).waitFor();
 await cleanTimeline();
 check(!await worker.locator('[data-interaction-drawer]').count(),'Worker retained stale pending requests');
 await page.screenshot({path:out+'/split-settled-reopened.png'});
 check(errors.length===0,errors.join('\n'));
 console.log('PASS split and single column; four original approvals counted once; decisions, reload and clean timelines');
}
