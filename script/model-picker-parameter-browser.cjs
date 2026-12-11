async page => {
 const url=new URL(page.url());
 const theme=url.searchParams.get('theme')||'dark';
 const evidence='.cache/evidence/model-parameters-'+page.context().browser().browserType().name()+'-'+theme;
 const assert=(ok,message)=>{if(!ok)throw Error(message)};
 const scope=page.locator('.runtime-model-picker');
 const summaries=page.locator('.runtime-model-summary');
 const readout=scope.locator('.model-effort-value');
 const slider=scope.getByRole('slider',{name:'推理强度',exact:true});
 const radio=name=>scope.getByRole('radio',{name,exact:true});
 const model=name=>scope.getByRole('button',{name,exact:true});
 const saved=()=>page.evaluate(()=>window.fixtureSelections);
 const fits=locator=>locator.evaluateAll(elements=>elements.every(element=>{
  const range=document.createRange();
  range.selectNodeContents(element);
  const bounds=element.getBoundingClientRect();
  return [...range.getClientRects()].every(rect=>rect.left>=bounds.left-1&&rect.right<=bounds.right+1);
 }));
 const errors=[];
 url.searchParams.set('picker','1');

 for(const width of [322,1040]){
  await page.setViewportSize({width,height:width===322?640:760});
  for(const [index,entry] of ['conversation','work'].entries()){
   await page.goto(url.href);
   await summaries.nth(index).click();
   await scope.getByRole('tab',{name:'Codex',exact:true}).click();
   await model('Additional codex').click();
   await slider.press('ArrowLeft');
   const value=await readout.count()?await readout.innerText():'';
   await model('Custom Speed Fixture').click();
   const names=await scope.locator('.model-speed-named .model-speed-icon').allTextContents();
   if(value!=='中')errors.push(width+' '+entry+' effort was '+JSON.stringify(value)+', expected visible 中');
   if(names.join(',')!=='Reserved,Throughput lane')errors.push(width+' '+entry+' visible custom speed names were '+JSON.stringify(names));
   if(errors.length)continue;
   assert(await slider.getAttribute('aria-valuetext')==='中','keyboard effort readout diverged from its accessibility value');
   assert(await fits(scope.locator('.model-speed-named .model-speed-icon')),'a custom speed name was clipped');
   await radio('Reserved').press('ArrowRight');
   assert(await radio('Throughput lane').isChecked(),'keyboard did not select the named speed');
   assert((await saved()).length===0,'the parameter draft saved before confirmation');
   await page.screenshot({path:evidence+'-'+width+'-'+entry+'-named.png',animations:'disabled'});
   await scope.getByRole('button',{name:'确认',exact:true}).click();
   await scope.waitFor({state:'detached'});
   const [choice]=await saved();
   assert(choice[0]===entry&&choice[2].effort==='medium'&&choice[2].serviceTier==='throughput','save lost the original parameter IDs');

   await summaries.nth(index).click();
   await model('Custom Speed Fixture').waitFor();
   assert(await radio('Throughput lane').isChecked(),'custom speed did not read back');
   assert(await readout.innerText()==='中','the visible reasoning value did not read back');
   await model('Additional codex').click();
   for(const [name,icons] of [['Standard',1],['Fast',1],['Ultrafast',2]]){
    const tier=radio(name);
    const face=tier.locator('..').locator('.model-speed-icon');
    assert(await face.innerText()===''&&await face.locator('svg').count()===icons,name+' lost its icon-only design');
    await tier.click();
    assert(await tier.isChecked(),name+' was not selectable in one click');
   }
   await page.mouse.move(0,0);
   await page.screenshot({path:evidence+'-'+width+'-'+entry+'-icons.png',animations:'disabled'});
   await scope.getByRole('button',{name:'取消',exact:true}).click();
   assert((await saved()).length===1,'cancel wrote the draft');
  }
 }
 assert(!errors.length,errors.join('\n'));
 return {theme,widths:[322,1040],entries:['conversation','work'],effort:'中',namedTier:'throughput'};
}
