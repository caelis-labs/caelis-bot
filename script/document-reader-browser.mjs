// Use script/bubble-preview.mjs with BOT_PREVIEW_SURFACE=artifact-preview,
// BOT_PREVIEW_FIXTURE=document-reader and BOT_READER_SAMPLES from TestDocumentReader.
async page=>{
 const engine=page.context().browser().browserType().name();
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
 const direct=async sandbox=>{
  check(!await page.locator('.reader-bar,.reader-note,.reader-source').count(),'extra HTML controls');
  check(await page.locator('.reader-html').getAttribute('sandbox')===sandbox,'frame permissions');
  check(await frame.locator('body').evaluate(()=>{
   try{return !window.parent.document;}catch(error){return error.name==='SecurityError';}
  }),'frame shared the host origin');
 };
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
 await direct('');
 await page.evaluate(()=>{localStorage.setItem('selection','host only');});
 await change('interactive.htm');
 await frame.getByText('Charlie',{exact:true}).waitFor();
 await direct('allow-scripts');
 await frame.locator('#filter').fill('Br');
 check(await frame.locator('#list button').count()===1,'filter');
 await frame.getByText('Bravo',{exact:true}).click();
 await frame.locator('dialog[open]').waitFor();
 check(await frame.locator('dialog p').textContent()==='Bravo','guest storage');
 await frame.getByText('Close',{exact:true}).click();
 await frame.locator('dialog[open]').waitFor({state:'hidden'});
 await frame.locator('#filter').press('Enter');
 await frame.locator('dialog[open]').waitFor();
 check(await frame.locator('dialog p').textContent()==='Keyboard','keyboard listener');
 check(await page.evaluate(()=>localStorage.getItem('selection'))==='host only','host storage changed');
 await page.evaluate(()=>{
  window.fixtureSamples['unsafe.html']={kind:'html',text:`
   <meta http-equiv="refresh" content="0;url=/reader-probe"><base href="/reader-probe">
   <script src="/reader-probe"></script><link rel="stylesheet" href="/reader-probe">
   <style>@import "/reader-probe";body{background:url(/reader-probe)}</style>
   <iframe src="/reader-probe"></iframe><form action="/reader-probe"><input></form>
   <img src="/reader-probe" onerror="parent.fixtureProbe=1" srcset="/reader-probe 1x">
   <a href="/reader-probe" target="_top">no navigation</a><div id="generated"></div><p>safe content</p>
   <script>
    const isolated = ['parent','top','opener','location','open','fetch','XMLHttpRequest','WebSocket',
     'Worker','postMessage','FileReader','webkit','chrome','wails','_wails','navigator','indexedDB']
     .every(key => typeof globalThis[key] === 'undefined');
    const output = document.getElementById('generated');
    output.innerHTML = '<input type="file"><img src="file:///reader-probe"><iframe src="/reader-probe"></iframe>'+
     '<a href="/reader-probe" target="_top">dynamic link</a><button onclick="this.textContent=String(isolated)">test isolation</button>';
   </script>`};
  window.fixtureSamples['loop.html']={kind:'html',text:`
   <button onclick="this.textContent='Responsive'">After interrupt</button>
   <script>while(true){}</script>`};
  window.fixtureSamples['static.htm']={kind:'html',text:`
   <meta http-equiv="refresh" content="0;url=/reader-probe"><script src="/reader-probe"></script>
   <form action="/reader-probe"><input name="remove"></form><img src="file:///reader-probe">
   <a href="/reader-probe" target="_top">offline</a>`};
  window.fixtureSamples['huge.html']={kind:'html',truncated:true,text:'<h1>partial</h1>'};
  window.fixtureSamples['dense.html']={kind:'html',text:'<i></i>'.repeat(80001)};
 });
 const before=page.url();
 await change('unsafe.html');
 await frame.getByText('test isolation').click();
 await frame.getByText('true',{exact:true}).waitFor();
 await direct('allow-scripts');
 check(!await frame.locator('body :is(iframe,script,link,form,[href],[src],[srcset],[onclick],[onerror],input[type=file],meta[http-equiv=refresh])').count(),'active markup');
 await frame.getByText('no navigation').click();
 await frame.getByText('dynamic link').click();
 check(page.url()===before&&!await page.evaluate(()=>window.fixtureProbe),'frame reached host');
 await change('interactive.htm');
 await frame.getByText('Charlie',{exact:true}).waitFor(); // fresh guest storage
 await change('loop.html');
 await frame.getByText('After interrupt').click();
 await frame.getByText('Responsive').waitFor();
 await change('static.htm');
 await frame.getByText('offline').click();
 await direct('');
 check(!await frame.locator('script,[href],[src],form,meta[http-equiv=refresh]').count()&&page.url()===before,'active static report');
 await change('dense.html');
 await page.locator('.reader-note').waitFor();
 check(!await page.locator('iframe.reader-html').count(),'over-limit DOM rendered');
 await change('huge.html');
 await page.locator('.reader-note').waitFor();
 check(!await page.locator('iframe.reader-html').count(),'partial HTML rendered');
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
 await change('REPORT.html');
 await report();
 check(!errors.length&&!requests.length,JSON.stringify({errors,requests}));
 return {engine,size,requests,errors};
}
