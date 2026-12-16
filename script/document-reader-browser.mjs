// Use script/bubble-preview.mjs with BOT_PREVIEW_SURFACE=artifact-preview,
// BOT_PREVIEW_FIXTURE=document-reader and BOT_READER_SAMPLES from TestDocumentReader.
async page=>{
 const base=new URL(page.url()).origin,engine=page.context().browser().browserType().name();
 const out='output/playwright/documents/'+engine,errors=[],requests=[];
 const check=(v,msg)=>{if(!v)throw Error(msg)};
 page.on('pageerror',e=>errors.push([e.message,e.stack]));
 page.on('request',r=>{if(r.url().includes('reader-probe'))requests.push(r.url())});
 await page.route('**/*reader-probe*',r=>r.abort());
 const change=async name=>{
  await page.evaluate(name=>{window.fixtureFile=name;window.dispatchEvent(new Event('artifact-preview-changed'));},name);
  await page.locator('section.artifact-preview-scroll[aria-label="'+name+'"]').waitFor();
 };
 const snap=async name=>{
  await page.mouse.move(1,1);
  await page.screenshot({path:out+'/'+name+'.png',animations:'disabled'});
 };
 const frame=page.frameLocator('.reader-html');
 const report=async()=>{
  await frame.getByText('核对完成，第三季度合计 366 条。').waitFor();
  await frame.locator('summary').click();
  await frame.locator('img').last().evaluate(el=>el.decode());
  check(await frame.locator('img').last().evaluate(el=>el.naturalWidth)===940,'inline PNG lost');
  await frame.locator('summary').click();
  await frame.locator('h1').evaluate(el=>el.ownerDocument.defaultView.scrollTo(0,0));
 };
 await report();
 const size=await page.evaluate(()=>window.fixtureSamples['REPORT.html'].size);
 check(size>3*1024*1024,'under-sized fixture');
 for(const width of [1024,480]){
  await page.setViewportSize({width,height:840});
  await snap('desktop-'+width);
  check(await frame.locator('body').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'report overflow');
 }
 const button=name=>page.getByRole('button',{name,exact:true});
 await button('源码').click();
 check((await page.locator('.reader-source').textContent()).startsWith('<!doctype html>'),'source missing');
 await button('下一页').click();
 await snap('source');
 await button('预览').click();
 await frame.locator('h1').waitFor();
 await page.evaluate(()=>{
  window.fixtureSamples['unsafe.html']={kind:'html',text:'<meta http-equiv="refresh" content="0;url=/reader-probe"><base href="/reader-probe"><script>parent.fixtureProbe=1;fetch("/reader-probe")</script><link rel="stylesheet" href="/reader-probe"><style>@import "/reader-probe";body{background:url(/reader-probe)}</style><iframe src="/reader-probe"></iframe><form action="/reader-probe"><input></form><img src="/reader-probe" onerror="parent.fixtureProbe=1" srcset="/reader-probe 1x"><a href="/reader-probe" target="_top">no navigation</a><p>safe content</p>'};
  window.fixtureSamples['huge.html']={kind:'html',truncated:true,text:'<h1>partial</h1>'};
 });
 await change('unsafe.html');
 await frame.getByText('safe content').waitFor();
 const sandbox=await page.locator('iframe.reader-html').getAttribute('sandbox');
 check(sandbox===''&&!await frame.locator('iframe,script,link,form,[href],[src],meta[http-equiv=refresh]').count(),'active HTML');
 await frame.getByText('no navigation').click();
 check(!await page.evaluate(()=>window.fixtureProbe),'frame reached host');
  check(await frame.locator('body').evaluate(()=>{try{return !window.parent.document;}catch(error){return error.name==='SecurityError';}}),'frame shared the host origin');
 await change('huge.html');
 await page.locator('.reader-note').waitFor();
 check(!await page.locator('iframe.reader-html').count(),'partial HTML rendered');
 for(const [name,selector,text] of [
  ['notes.md','.document-reader strong','共 366 条'],['index.ts','.reader-source','export const quarter'],['settings.toml','.reader-source','quarter = 3'],
  ['rows.tsv','tbody','July'],['rows.csv','tbody','跨\n行'],['quarter.docx','.reader-source','Quarter'],['quarter.xlsx','.reader-source','A1 Quarter'],['quarter.pptx','.reader-source','Quarter'],
 ]){
  await change(name);
  check((await page.locator(selector).first().textContent()).includes(text),'missing '+name);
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
 await change('REPORT.html');
 await report();
 check(!errors.length&&!requests.length,JSON.stringify({errors,requests}));
 return {engine,size,requests,errors};
}
