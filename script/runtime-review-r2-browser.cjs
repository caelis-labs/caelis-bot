async page=>{
 const url=new URL(page.url()),only=url.searchParams.get('reviewCase');
 url.searchParams.set('picker','1');
 const check=(condition,message)=>{if(!condition)throw Error(message)};
 const summary=page.locator('.runtime-model-summary').first();
 const picker=page.locator('.runtime-model-picker');
 const confirm=picker.getByRole('button',{name:'确认',exact:true});
 const retry=picker.locator('.model-picker-recovery button');
 const select=label=>picker.getByRole('button',{name:label,exact:true}).click();
 const tab=label=>picker.getByRole('tab',{name:label,exact:true}).click();
 const open=async()=>{
  await page.goto(url.href);
  await summary.getByText('Saved Model').waitFor();
  await summary.click();
  await picker.getByRole('button',{name:'Saved Model',exact:true}).waitFor();
 };
 const dispose=()=>page.evaluate(()=>window.dispatchEvent(new Event('settings-close')));
 if(!only||only==='out-of-order'){
  await open();
  await page.evaluate(()=>{window.fixtureHoldSaveReply='codex'});
  await select('Additional codex');
  await confirm.click();
  await page.waitForFunction(()=>!!window.fixtureReleaseSaveReply);
  await dispose();
  await picker.waitFor({state:'detached'});
  await summary.click();
  await tab('Antigravity');
  await select('Gemini Fixture');
  await confirm.click();
  await picker.waitFor({state:'detached'});
  await summary.getByText('Gemini Fixture').waitFor();
  await page.evaluate(()=>new Promise(resolve=>{
   window.fixtureReleaseSaveReply();
   requestAnimationFrame(()=>requestAnimationFrame(resolve));
  }));
  check((await summary.innerText()).includes('Gemini Fixture'),'late first reply replaced the current choice');
 }
 if(!only||only==='visible'){
  await open();
  await select('Additional codex');
  await tab('Antigravity');
  await picker.getByRole('button',{name:'Gemini Fixture',exact:true}).waitFor();
  check(await confirm.isDisabled(),'confirmation would save a model hidden on another tab');
  await tab('Codex');
  check(await confirm.isEnabled(),'returning to the draft source lost a valid choice');
 }
 if(!only||only==='unavailable'){
  await open();
  await select('Additional codex');
  await tab('Antigravity');
  await page.evaluate(()=>{window.fixtureCatalogScript={
   'InspectSavedSetup:codex':[{catalogStale:true}],
   'RefreshSavedSetup:codex':[{catalogStale:true}],
  }});
  await tab('Codex');
  await retry.click();
  await retry.waitFor();
  check(await page.evaluate(()=>window.fixtureCatalogProbes.filter(([method,source])=>method==='RefreshSavedSetup'&&source==='codex').length===1),'retry did not refresh the unavailable source once');
  check(await picker.getByRole('button',{name:'Additional codex',exact:true}).isVisible(),'failed observation erased the last good model list');
  check(await confirm.isEnabled(),'unavailable catalog erased a valid draft');
 }
 if(!only||only==='background'){
  await open();
  await page.evaluate(()=>{
   const parameters={model:'antigravity/new',name:'Observed Model',efforts:['high'],defaultEffort:'high',serviceTiers:[]};
   window.fixtureCatalogScript={
    'InspectSavedSetup:antigravity':[{state:'unavailable',models:[]}],
    'InspectSetup:antigravity':[{models:[{value:parameters.model,parameters}]}],
    'RefreshSavedSetup:antigravity':[{catalogRefreshing:true}],
   };
  });
  await tab('Antigravity');
  await picker.locator('.model-picker-empty button').click();
  await picker.getByRole('button',{name:'Observed Model',exact:true}).waitFor();
  const calls=await page.evaluate(()=>window.fixtureCatalogProbes);
  const observations=calls.filter(([,source])=>source==='antigravity').map(([method])=>method);
  check(observations.join(',')==='InspectSavedSetup,RefreshSavedSetup,InspectSetup','retry must refresh once and then observe the catalog');
  check(calls.every(([method,source])=>source==='antigravity'||source==='codex'&&method==='InspectSavedSetup'),'observation refreshed or loaded an unrelated source');
 }
 return only||'all four regressions passed';
}
