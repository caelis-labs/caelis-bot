async page=>{
 const url=new URL(page.url()),only=url.searchParams.get('reviewCase');
 url.searchParams.set('picker','1');
 const check=(condition,message)=>{if(!condition)throw Error(message)};
 const summary=page.locator('.runtime-model-summary').first();
 const picker=page.locator('.runtime-model-picker');
 const confirm=picker.getByRole('button',{name:'确认',exact:true});
 const refresh=picker.locator('.model-picker-refresh');
 const openRefresh=()=>picker.locator('.model-picker-source-actions summary').press('Enter');
 const select=label=>picker.getByRole('button',{name:label,exact:true}).click();
 const tab=label=>picker.getByRole('tab',{name:label,exact:true}).click();
 const open=async()=>{
  await page.goto(url.href);
  await summary.getByText('fixture/model').waitFor();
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
  await page.evaluate(()=>{window.fixtureCatalogScript={'RefreshSavedSetup:codex':[{state:'unavailable',models:[]}]}});
  await openRefresh();
  await refresh.click();
  await picker.locator('.settings-note[role=status]').last().waitFor();
  check(await picker.getByRole('button',{name:'Additional codex',exact:true}).isVisible(),'failed observation erased the last good model list');
  check(await confirm.isEnabled(),'unavailable catalog erased a valid draft');
 }
 if(!only||only==='background'){
  await open();
  await tab('Antigravity');
  await picker.getByRole('button',{name:'Gemini Fixture',exact:true}).waitFor();
  await page.evaluate(()=>{window.fixtureCatalogScript={'RefreshSavedSetup:antigravity':[{catalogRefreshing:true}]}});
  await openRefresh();
  await refresh.click();
  await page.waitForFunction(()=>window.fixtureCatalogProbes.some(([method,source])=>method==='RefreshSavedSetup'&&source==='antigravity'));
  await page.waitForFunction(()=>window.fixtureCatalogProbes.filter(([method,source])=>method==='InspectSavedSetup'&&source==='antigravity').length===2,null,{timeout:3200});
  await openRefresh();
  await page.waitForFunction(()=>document.querySelector('.model-picker-refresh')?.disabled===false);
  const calls=await page.evaluate(()=>window.fixtureCatalogProbes);
  check(calls.filter(([method])=>method==='RefreshSavedSetup').length===1&&calls.every(([,source])=>['codex','antigravity'].includes(source)),'observation started another refresh or loaded an unrelated source');
 }
 return only||'all four regressions passed';
}
