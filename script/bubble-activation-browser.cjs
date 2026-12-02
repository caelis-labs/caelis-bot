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
 return {height:await page.locator('.bubble-shell').evaluate(e=>e.getBoundingClientRect().height),calls};
}
