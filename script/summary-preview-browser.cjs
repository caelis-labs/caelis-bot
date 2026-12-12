// Playwright run-code against script/desktop-settings-preview.mjs. Synthetic transport only.
async page=>{
 const base=new URL('/desktop-settings-preview.html',page.url());
 const check=(ok,message)=>{if(!ok)throw Error(message)};
 const source=await (await page.request.get(new URL('/wails/runtime.js',base).href)).text();
 const fixture=source+`
  const read=Call.ByName;
  if(section==='setup')onboarding=true;
  window.summaryReads=[];
  Call.ByName=async(name,...args)=>{
   if(name.endsWith('.ActivateRuntime')){
    const choice=selections.at(-1);
    chatRuntime=choice.settings.runtime;
    chatModel=choice.parameters??{model:choice.model,effort:'medium',serviceTier:''};
   }
   if(name.endsWith('.SetupModels')){
    window.summaryReads.push(args[0]);
    if(params.has('missing'))return null;
    await new Promise(resolve=>window.releaseNames=resolve);
    return catalogFor(args[0]);
   }
   if(name.endsWith('.MediaImage'))return image;
   return read(name,...args);
  };
  let image;
  if(params.has('size')){
   const canvas=document.createElement('canvas');
   canvas.width=Number(params.get('size'));canvas.height=canvas.width===128?128:1152;
   const ctx=canvas.getContext('2d');
   ctx.fillStyle='#2967ab';ctx.fillRect(0,0,canvas.width,canvas.height);
   image=canvas.toDataURL();
   const file={id:'test-image',name:'preview.png'};
   snapshot.items=[{id:'reply',kind:'assistant',status:'completed',text:'![预览图](preview.png)',
    links:[{destination:file.name,file,image:{...file,width:canvas.width,height:canvas.height}}]}];
  }
 `;
 await page.route(/\/wails\/runtime\.js(?:\?import)?$/,route=>route.fulfill({contentType:'text/javascript',body:fixture}));
 const summary=page.locator('.runtime-model-summary').first();
 const gaps=[];
 for(const width of [322,1040]){
  await page.setViewportSize({width,height:width===322?640:708});
  await page.goto(base+'?picker=1&section=setup');
  await page.getByRole('button',{name:/Codex/}).click();
  const setup=page.locator('.runtime-onboarding');
  await setup.getByRole('button',{name:'Additional codex'}).click();
  await setup.getByRole('button',{name:'确认',exact:true}).click();
  await page.waitForFunction(()=>!!window.releaseNames);
  check(await summary.isEnabled()&&!(await summary.innerText()).includes('codex/new'),'pending name blocked the picker or flashed an ID');
  await page.evaluate(()=>window.releaseNames());
  await summary.getByText('Additional codex',{exact:true}).waitFor();
  check(await summary.evaluate(b=>b.title.includes('Additional codex')&&b.title===b.getAttribute('aria-label')),'summary label disagrees with its title');
  check(await page.evaluate(()=>window.summaryReads.join()==='codex'&&!window.fixtureCatalogProbes.length&&
   window.fixtureSelections.length===1&&window.fixtureSelections[0].model==='codex/new'&&!window.fixtureCalls.includes('SaveSelectedModel')),
   'summary changed a selection or inspected another source');
  await summary.press('Enter');
  await page.locator('.runtime-model-picker').getByRole('button',{name:'Additional codex',pressed:true}).waitFor();
  await page.keyboard.press('Escape');
  await page.goto(base+'?picker=1&missing=1');
  await summary.getByText('fixture/model',{exact:true}).waitFor();
  check(await summary.isEnabled(),'missing catalog blocked the picker');

  for(const size of [128,2048]){
   await page.goto(base+'?surface=chat&size='+size);
   const thumb=page.locator('.media-thumbnail'),dialog=page.locator('dialog.chat-image-viewer[open]');
   await thumb.locator('img').evaluate(img=>img.decode());
   await thumb.press('Enter');
   const image=dialog.locator('.screen-full-image');
   await image.evaluate(async img=>{
    await img.decode();
    await Promise.all(img.closest('dialog').getAnimations().map(a=>a.finished));
   });
   const gap=await dialog.evaluate(el=>{
    const button=el.querySelector('.chat-image-close'),style=getComputedStyle(button);
    const ring=parseFloat(style.outlineWidth)+parseFloat(style.outlineOffset);
    if(!button.matches(':focus-visible')||ring<=0||el.scrollWidth>el.clientWidth+1||el.scrollHeight>el.clientHeight+1)return -1;
    return el.querySelector('img').getBoundingClientRect().top-button.getBoundingClientRect().bottom-ring;
   });
   check(gap>=0&&gap<=12,'close focus ring or viewer bounds failed at '+width+' / '+size);
   gaps.push(gap);
   await page.keyboard.press('Tab');
   await page.keyboard.press('Shift+F10');
   await dialog.locator('[role=menuitem]:focus').waitFor();
   await page.keyboard.press('Escape');
   check(await image.evaluate(img=>img===document.activeElement),'menu did not return focus to the image');
   await page.keyboard.press('Escape');
   check(await thumb.evaluate(button=>button===document.activeElement),'viewer did not return focus to the thumbnail');
  }
 }
 return {gaps};
}
