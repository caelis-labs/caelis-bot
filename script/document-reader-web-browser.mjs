// Run against cmd/web-fixture -reader, using only the generated fixture
// pairing code. The Web browser receives neither file paths nor local handles.
async (page,code)=>{
 const engine=page.context().browser().browserType().name();
 const out='output/playwright/documents/'+engine;
 const errors=[],reads=[];
 page.on('pageerror',e=>errors.push(e.message));
 page.on('response',r=>{if(r.url().includes('preview-artifact'))reads.push(r.status())});
 const check=(value,label)=>{if(!value)throw Error(label)};
 await page.locator('input[type=password]').fill(code);
 await page.locator('input[type=password]').press('Enter');
 const dialog=page.locator('dialog[open]').last();
 const open=async name=>{
  await page.locator('.artifact-link').filter({hasText:name}).first().click();
  await dialog.locator('.document-reader').waitFor();
 };
 const close=async()=>{
  await page.keyboard.press('Escape');
  await page.locator('dialog[open]').waitFor({state:'detached'});
 };
 await open('REPORT.html');
 const report=dialog.frameLocator('iframe');
 await report.locator('footer').waitFor();
 check((await report.locator('footer').textContent()).includes('366'),'missing tail');
 for(const width of [1280,480]){
  await page.setViewportSize({width,height:860});
  check(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1),'dialog overflow');
  await page.screenshot({path:out+'/web-'+width+'.png',animations:'disabled'});
 }
 await dialog.locator('.reader-bar button').nth(1).click();
 await dialog.locator('.reader-source').waitFor();
 await close();
 await open('rows.csv');
 check(await dialog.locator('tbody tr').count()===3,'table rows');
 await close();
 await open('pages.pdf');
 await dialog.locator('canvas').waitFor();
 await close();
 await open('trend.png');
 await dialog.locator('img').evaluate(el=>el.decode());
 await close();
 check(!errors.length&&reads.length===4&&reads.every(code=>code===200),JSON.stringify({errors,reads}));
 return {engine,reads,errors};
}
