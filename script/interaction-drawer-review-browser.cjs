// Run against the built interaction-drawer fixture. It never calls real runtimes.
async page=>{
 const base=new URL(page.url()).origin;
 const fixture=base+'/?lang=zh-CN&fixture=interaction-drawer';
 const worker=fixture+'&surface=worker-task&task=fixture-drawer-worker';
 const drawer=page.locator('[data-interaction-drawer]');
 const out=await Promise.allSettled([
  (async()=>{
   const panel=await page.context().newPage();
   try {
    await panel.goto(worker+'&questionCase=history-unknown');
    await panel.locator('.worker-compose textarea').fill('给原 Worker 的后续消息');
    const send=panel.locator('.worker-compose').getByRole('button',{name:'继续'});
    if(!await send.isEnabled())throw Error('settled unknown approval blocked Worker send');
    await send.click();
    const args=await panel.evaluate(()=>window.fixtureWorkerContinue);
    if(args?.[0]!=='fixture-drawer-worker'||args[2]!=='给原 Worker 的后续消息')throw Error('Worker continuation lost original target');
    if(await panel.locator('[data-interaction-drawer]').count())throw Error('settled unknown appeared in the drawer');
    if(await panel.locator('.interaction-history').count())throw Error('approval history left a timeline row');
   }finally{await panel.close();}
  })(),
  (async()=>{
   const panel=await page.context().newPage();
   try {
    await panel.goto(worker+'&questionCase=answered');
    await panel.locator('.worker-turn-process > .worker-disclosure').first().click();
    await panel.locator('.interaction-history').getByText('已请求输入',{exact:true}).waitFor({timeout:6000});
    if(await panel.locator('.interaction-history small').count())throw Error('answered Worker question retained a success label');
    if(await panel.locator('[data-interaction-drawer] button').count())throw Error('answered Worker question remained actionable');
   }finally{await panel.close();}
  })(),
  (async()=>{
   await page.goto(fixture+'&surface=history&questionCase=retained-online');
   await drawer.locator('.interaction-trigger').click();
   const deny=drawer.getByRole('button',{name:'拒绝',exact:true});
   await deny.waitFor();
   if(!await deny.isEnabled())throw Error('healthy retained Worker was blocked by the main Runtime');
   await page.evaluate(()=>window.fixtureInteractionStage('retained-read-failed'));
   await drawer.getByRole('status').filter({hasText:'等待原请求重新连接'}).waitFor({timeout:6000});
   if(!await deny.isDisabled())throw Error('cached approval was actionable after host observation failed');
   await page.evaluate(()=>window.fixtureInteractionStage('retained-online'));
   await page.waitForFunction(()=>!!document.querySelector('[data-interaction-drawer] .approval-choices button:not(:disabled)'));
   await page.evaluate(()=>window.fixtureInteractionStage('retained-offline'));
   await drawer.getByRole('status').filter({hasText:'等待原请求重新连接'}).waitFor({timeout:6000});
   if(!await deny.isDisabled()||!(await deny.evaluate(button=>Number(getComputedStyle(button).opacity)<.8)))throw Error('unreachable original owner retained an active-looking button');
   await drawer.getByRole('button',{name:'重新检查',exact:true}).click();
   if(!await deny.isDisabled())throw Error('read-only refresh enabled an offline action');
   if(await page.evaluate(()=>!!window.fixtureDecision))throw Error('availability changes dispatched a decision');
   await page.evaluate(()=>window.fixtureInteractionStage('retained-online'));
   await page.waitForFunction(()=>[...document.querySelectorAll('[data-interaction-drawer] .approval-choices button')].some(b=>b.textContent.trim()==='拒绝'&&!b.matches(':disabled')));
   await deny.click();
   const d=await page.evaluate(()=>window.fixtureDecision);
   if(d?.id!=='fixture-drawer-command'||d.choice!=='fixture-deny')throw Error('retained decision changed the original ID');
  })(),
 ]);
 const errors=out.flatMap((result,i)=>result.status==='rejected'?['review '+(i+1)+': '+result.reason.message]:[]);
 if(errors.length)throw Error(errors.join('\n'));
}
