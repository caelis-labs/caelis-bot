// Start cmd/web-fixture -drawer with an empty isolated profile, then pair
// with that fixture and open its main Chat before running this check.
async page=>{
 const origin=new URL(page.url()).origin;
 const drawer='[data-interaction-drawer]';
 const out='output/playwright/interaction-drawer';
 await page.setViewportSize({width:1360,height:850});
 await page.goto(origin+'/#/chat');
 await page.locator(drawer).waitFor();
 await page.locator(drawer+' .approval-dock-panel').waitFor();
 await page.screenshot({path:out+'/web-chat.png'});
 const main=await page.context().newPage();
 try{
  await main.goto(origin+'/#/chat');
  await main.locator(drawer).waitFor();
  await page.getByRole('button',{name:'打开任务面板'}).click();
  await page.locator('.desktop-worker-list').getByText('等待测试确认',{exact:true}).click();
  const worker=page.locator('.desktop-worker-pane');
  await worker.getByText('正在核对审批范围。',{exact:true}).waitFor();
  const bell=page.locator('.history-surface > footer .interaction-trigger');
  if(await page.locator('.interaction-trigger').count()!==1)throw Error('split view duplicated the approval inbox');
  if(await bell.isVisible())await bell.click();
  const panel=page.locator('.history-surface > footer .approval-dock-panel');
  await page.locator(drawer+'[data-state=expanded]:not([data-guarded])').waitFor();
  const withinWindow=await panel.evaluate(node=>{
   const box=node.getBoundingClientRect();
   return box.left>=0&&box.right<=innerWidth&&box.bottom<=innerHeight;
  });
  if(!withinWindow)throw Error('global drawer exceeded the window bounds');
  const command=panel.locator('pre code').first();
  if(!(await command.textContent()).includes('toolbar button icons accessibility'))throw Error('global drawer lost the original command');
  await page.screenshot({path:out+'/web-worker.png'});
  await panel.getByRole('button',{name:'拒绝',exact:true}).click();
  await page.locator(drawer).waitFor({state:'hidden'});
  await main.locator(drawer).waitFor({state:'hidden'});
  await main.reload();
  await main.getByText('已过期',{exact:true}).waitFor();
  if(await main.locator(drawer).count())throw Error('Original settled request reopened');
 }finally{
  await main.close();
 }
}
