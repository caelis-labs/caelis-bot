async page => {
 const base=new URL(page.url()).origin;
 await page.goto(base+'/?surface=bubble&lang=zh-CN');
 const copy=page.locator('.bubble-copy');
 await copy.getByText(/已固定|固定/).waitFor();
 if(await page.locator('.bubble-chat-action').count())throw Error('fixed footer still occupies layout');
 await page.evaluate(()=>{window.fixtureBubbleCalls=[];fixtureSet('table');});
 await copy.getByText('两个 issue',{exact:false}).waitFor();
 const current=()=>page.evaluate(()=>window.fixtureBubbleCalls.slice());
 const expectCalls=async(expected,label)=>{
  const actual=await current();
  if(JSON.stringify(actual)!==JSON.stringify(expected))throw Error(label+': '+JSON.stringify(actual));
 };
 const body=copy.getByText('两个 issue',{exact:false});
 await body.hover();
 await page.locator('.message-bubble.reading').waitFor();
 await body.click();
 await expectCalls(['OpenHistory'],'click');
 await copy.press('Enter');
 await expectCalls(['OpenHistory','OpenHistory'],'Enter');
 await copy.press('Space');
 await expectCalls(['OpenHistory','OpenHistory','OpenHistory'],'Space');
 const link=copy.getByRole('link').first();
 await link.focus();
 await link.press('Enter');
 await page.getByRole('button',{name:'关闭这条预览'}).or(page.locator('.bubble-action:visible').last()).first().click();
 const calls=await page.evaluate(()=>window.fixtureBubbleCalls);
 if(JSON.stringify(calls)!==JSON.stringify(['OpenHistory','OpenHistory','OpenHistory','OpenMessageLink','DismissPreview']))throw Error(JSON.stringify(calls));
 await page.screenshot({path:'.cache/evidence/bubble-browser.png'});
 const height=await page.locator('.bubble-shell').evaluate(e=>e.getBoundingClientRect().height);
 const notice=async(message,taskId,unavailable=false)=>{
  await page.evaluate(({message,taskId,unavailable})=>{
   window.fixtureBubbleCalls=[];window.fixtureWorkerUnavailable=unavailable;
   window.dispatchEvent(new CustomEvent('terminal-notice',{detail:{message,taskId,pending:true}}));
  },{message,taskId,unavailable});
  await copy.getByText(message,{exact:true}).waitFor();
  if(taskId&&(await page.locator('body').innerText()).includes(taskId))throw Error('private task identifier appeared in a bubble');
 };
 await notice('等待终端确认…','original-opening');
 await page.getByRole('button',{name:'查看后台任务',exact:true}).click();
 await expectCalls([['OpenWorkerTask','original-opening']],'original task');
 await notice('等待终端关闭确认…','original-closing',true);
 await copy.press('Enter');
 await expectCalls([['OpenWorkerTask','original-closing'],'OpenHistory'],'unavailable task');
 await notice('等待确认…');
 await copy.getByText('等待确认…',{exact:true}).click();
 await expectCalls(['OpenHistory'],'notice without a task');
 await notice('等待上一个任务确认…','older-task','delayed');
 await copy.press('Space');
 await expectCalls([['OpenWorkerTask','older-task']],'older task');
 await notice('等待下一个任务确认…','newer-task');
 await copy.press('Enter');
 await page.evaluate(()=>window.fixtureRejectWorker());
 await expectCalls([['OpenWorkerTask','newer-task']],'late failure displaced a newer choice');
 return {height,calls,noticeNavigation:true};
}
