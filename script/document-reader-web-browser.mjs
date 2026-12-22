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
 for (const name of ['REPORT.html','interactive.htm']) {
  const download = page.waitForEvent('download');
  await page.locator('.html-file').filter({hasText:name}).getByRole('button').click();
  const file=await download;
  check(file.suggestedFilename()===name&&await file.failure()===null,'wrong download');
  const chunks=[];
  for await(const chunk of await file.createReadStream())chunks.push(chunk);
  check(Buffer.concat(chunks).toString().includes('window.executed=true'),'wrong document bytes');
  check(!await dialog.count()&&!await page.locator('iframe').count(),'embedded HTML');
 }
 await open('rows.csv');
 check(await dialog.locator('tbody tr').count()===3,'table rows');
 await close();
 await open('pages.pdf');
 await dialog.locator('canvas').waitFor();
 await close();
 await open('trend.png');
 await dialog.locator('img').evaluate(el=>el.decode());
 await close();
 check(!errors.length&&reads.length===3&&reads.every(code=>code===200),JSON.stringify({errors,reads}));
 return {engine,reads,errors};
}
