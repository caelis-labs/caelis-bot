async page => {
 const only=new URL(page.url()).searchParams.get('reviewCase');
 const check=(ok,message)=>{if(!ok)throw Error(message)};
 const url=new URL(page.url());
 url.searchParams.set('picker','1');
 await page.goto(url.href);
 const image=async name=>{
  if(!only)await page.screenshot({path:'.cache/evidence/review-'+name+'-'+page.context().browser().browserType().name()+'.png',animations:'disabled'});
 };
 const summary=page.locator('.runtime-model-summary');
 const picker=page.locator('.runtime-model-picker');
 if(!only||only==='draft'){
 await summary.first().getByText('Saved Model',{exact:true}).waitFor();
 await page.evaluate(()=>{window.fixtureHoldNextSave=true});
 await summary.first().click();
 await picker.getByRole('button',{name:'Additional codex'}).click();
 await picker.getByRole('button',{name:'确认',exact:true}).click();
 await page.waitForFunction(()=>!!window.fixtureReleaseSave);
 await page.evaluate(()=>window.dispatchEvent(new Event('settings-close')));
 await picker.waitFor({state:'detached'});
 await summary.last().click();
 await picker.getByRole('tab',{name:'Antigravity',exact:true}).click();
 const model=picker.getByRole('button',{name:'Gemini Fixture'});
 await model.click();
 await page.evaluate(()=>window.fixtureReleaseSave());
 await summary.first().getByText('Additional codex').waitFor();
 check(await model.getAttribute('aria-pressed',{timeout:1800})==='true','old save removed the new draft');
 check(await page.evaluate(()=>window.fixtureSelections.length)===1,'the new draft was saved early');
 await image('retained-worker-draft');
 }

 if(!only||only==='errors')for(const [locale,confirm,message] of [
  ['zh-CN','确认','此模型不支持所选推理强度。请选择其他档位。'],
  ['en','Confirm','This model does not support the selected reasoning level. Choose another level.'],
 ]){
  url.searchParams.set('lang',locale);
  await page.goto(url.href);
  await page.locator('html[lang="'+locale+'"]').waitFor({timeout:3000});
  await summary.first().getByText('Saved Model',{exact:true}).waitFor();
  await summary.first().click();
  await picker.getByRole('button',{name:'Additional codex'}).click();
  await page.evaluate(()=>{
   window.fixtureSaveFailure='codex';
   const Message='setup_blocked_worker_effort_unsupported';
   window.fixtureSaveError=Object.assign(new Error(Message),{name:'RuntimeError',cause:{Code:'worker_effort_unsupported',Message}});
  });
  await picker.getByRole('button',{name:confirm,exact:true}).click();
  const error=picker.locator('.operation-error');
  await error.waitFor();
  check((await error.innerText()).includes(message),'known rejection was not localized for '+locale+': '+await error.innerText());
  await image('model-save-error-'+locale);
  await page.evaluate(()=>{window.fixtureSaveError=new Error('GET /private/token.txt?key=secret')});
  await picker.getByRole('button',{name:confirm,exact:true}).click();
  const safe=locale==='en'?'Could not confirm the save':'暂未确认保存结果';
  await error.getByText(safe,{exact:false}).waitFor({timeout:1800});
  check(!(await error.innerText()).includes('secret'),'a private diagnostic reached the picker');
 }

 if(only&&only!=='device')return only;
 url.searchParams.set('lang','zh-CN');
 url.searchParams.set('deviceLogin','1');
 await page.goto(url.href);
 await page.locator('.connection-navigation-row').filter({hasText:'Codex'}).click();
 await page.getByRole('button',{name:'使用 ChatGPT 登录',exact:true}).click();
 await page.getByText('请在浏览器中完成登录，此处会自动更新。',{exact:true}).waitFor();
 await page.evaluate(()=>{window.fixtureDeviceComplete=true;document.dispatchEvent(new Event('visibilitychange'));});
 await page.locator('.codex-runtime-status[data-status=ready]').waitFor({timeout:2500});
 const calls=await page.evaluate(()=>window.fixtureCatalogProbes);
 check(calls.length>=2&&calls.every(([,id])=>id==='codex'),'pending login observed other sources or failed to read completion');
 await page.evaluate(()=>new Promise(resolve=>{
  document.dispatchEvent(new Event('visibilitychange'));
  requestAnimationFrame(()=>requestAnimationFrame(resolve));
 }));
 check(await page.evaluate(()=>window.fixtureCatalogProbes.length)===calls.length,'ready page kept observing login');
 await image('codex-ready');
 return {draft:'retained',errors:['zh-CN','en'],deviceLogin:'ready',sources:calls};
}
