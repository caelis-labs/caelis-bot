// Use script/bubble-preview.mjs with BOT_PREVIEW_SURFACE=artifact-preview,
// BOT_PREVIEW_FIXTURE=document-reader and BOT_READER_SAMPLES from TestDocumentReader.
async page=>{
 const engine=page.context().browser().browserType().name();
 const out='output/playwright/documents/'+engine,errors=[];
 const check=(v,msg)=>{if(!v)throw Error(msg)};
 page.on('pageerror',e=>errors.push([e.message,e.stack]));
 const change=async name=>{
  await page.evaluate(name=>{window.fixtureFile=name;window.dispatchEvent(new Event('artifact-preview-changed'));},name);
  await page.locator('section.artifact-preview-scroll[aria-label="'+name+'"]').waitFor();
 };
 const snap=async name=>{
  await page.mouse.move(1,1);
  await page.screenshot({path:out+'/'+name+'.png',animations:'disabled'});
 };
 const button=name=>page.getByRole('button',{name,exact:true});
 for(const [name,selector,text] of [
  ['notes.md','.document-reader strong','共 366 条'],['index.ts','.reader-source','export const quarter'],['settings.toml','.reader-source','quarter = 3'],
  ['rows.tsv','tbody','July'],['rows.csv','tbody','跨\n行'],['quarter.docx','.reader-source','Quarter'],['quarter.xlsx','.reader-source','A1 Quarter'],['quarter.pptx','.reader-source','Quarter'],
 ]){
  await change(name);
  check((await page.locator(selector).first().textContent()).includes(text),'missing '+name);
  if(name==='notes.md'||name==='rows.csv'){
   await button('源码').click();
   await page.locator('.reader-source').waitFor();
   await button('预览').click();
   await page.locator(selector).first().waitFor();
  }
  if(name==='rows.csv'){
   check(await page.locator('tbody tr').count()===3&&await page.locator('tbody td').last().textContent()==='一条"重复"','CSV quoting');
   await snap('table');
  }
 }
 await change('trend.png');
 await page.locator('.reader-media img').evaluate(el=>el.decode());
 await button('放大').click();
 check(await page.locator('.reader-media').evaluate(el=>el.scrollWidth>el.clientWidth),'zoom');
 await button('适应窗口').click();
 check(await page.locator('.reader-media').evaluate(el=>el.scrollWidth===el.clientWidth),'fit');
 await snap('image-fit');
 await change('pages.pdf');
 const canvas=page.locator('.reader-media canvas');
 await canvas.waitFor();
 check(await canvas.evaluate(el=>el.width>el.height),'PDF first page');
 await button('下一页').click();
 await page.waitForFunction(()=>{const c=document.querySelector('canvas');return c&&!c.hidden&&c.height>c.width});
 await snap('pdf');
 await change('deleted.md');
 await page.locator('.artifact-preview-scroll button').first().waitFor({timeout:15000});
 check(!await page.locator('.document-reader').count(),'stale document');
 await snap('missing');
 check(!errors.length,JSON.stringify(errors));
 return {engine,errors};
}
