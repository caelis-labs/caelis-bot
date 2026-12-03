// Start cmd/web-fixture -drawer with an empty isolated profile, then pair
// with that fixture and open its main Chat before running this check.
async page=>{
 const origin=new URL(page.url()).origin;
 const drawer='[data-interaction-drawer]';
 const out='output/playwright/interaction-drawer';
 await page.setViewportSize({width:1360,height:850});
 await page.goto(origin+'/#/chat');
 await page.locator(drawer).waitFor();
 await page.locator(drawer+' .interaction-trigger').click();
 await page.screenshot({path:out+'/web-chat.png'});
 const main=await page.context().newPage();
 try{
  await main.goto(origin+'/#/chat');
  await main.locator(drawer).waitFor();
  await page.getByRole('button',{name:'打开任务面板'}).click();
  await page.getByText('等待测试确认',{exact:true}).click();
  const worker=page.locator('.desktop-worker-pane');
  await worker.locator(drawer).waitFor();
  const chat=page.locator('.desktop-chat-pane');
  await chat.locator(drawer+' .interaction-trigger').click();
  const geometry=await page.evaluate(()=>{
   const bounds=selector=>document.querySelector(selector).getBoundingClientRect();
   const chat=bounds('.desktop-chat-pane'),worker=bounds('.desktop-worker-pane');
   const chatBell=bounds('.desktop-chat-toolbar .interaction-trigger');
   const workerBell=bounds('.desktop-worker-pane .interaction-trigger');
   const panel=bounds('.desktop-chat-toolbar .approval-dock-panel');
   const transcript=bounds('.history-surface .chat-scroll');
   return {aligned:Math.abs(chatBell.y-workerBell.y)<=2,contained:panel.left>=chat.left&&panel.right<=worker.left,
    belowToolbar:transcript.top>=bounds('.desktop-chat-toolbar').bottom};
  });
  if(!Object.values(geometry).every(Boolean))throw Error('Split toolbar or panel crossed its pane '+JSON.stringify(geometry));
  await worker.locator(drawer+' .interaction-trigger').click();
  await page.locator('.desktop-chat-toolbar .approval-dock-panel').waitFor({state:'hidden'});
  const command=worker.locator(drawer+' pre code').first();
  if(!(await command.textContent()).includes('toolbar button icons accessibility'))throw Error('Worker lost the original command');
  await page.screenshot({path:out+'/web-worker.png'});
  await worker.getByRole('button',{name:'拒绝',exact:true}).click();
  await worker.locator(drawer).waitFor({state:'hidden'});
  await main.locator(drawer).waitFor({state:'hidden'});
  await main.reload();
  await main.getByText('已过期',{exact:true}).waitFor();
  if(await main.locator(drawer).count())throw Error('Original settled request reopened');
 }finally{
  await main.close();
 }
}
