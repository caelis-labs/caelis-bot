// Playwright run-code on a paired, fresh cmd/web-fixture page (zh-CN).
// Only use synthetic data. The fixture owns all selection writes.
async(page,noGL=false)=>{
 const check=(ok,what)=>{if(!ok)throw Error(what)};
 check(await page.locator('.web-editing').filter({hasText:'测试后端'}).count()===1,'requires web-fixture');
 const button=name=>page.getByRole('button',{name,exact:true});
 const open=()=>button('设置').click();
 const enter=()=>button('外观').click();
 const preview=page.locator('.character-preview');
 const ready=()=>preview.locator(noGL?'img:visible':'canvas').waitFor();
 const failed=()=>preview.getByText('暂时无法显示预览。').waitFor({timeout:16000});
 const choose=async name=>{
  await button(name).click();
  await page.locator('.wardrobe-actions .primary:enabled').waitFor();
 };
 const leave=async action=>{
  if(action==='Esc')await page.keyboard.press('Escape');else await button(action).click();
  await page.waitForURL(action==='常规'?/#\/settings\/general$/:/#\/chat$/,{timeout:1500});
  await preview.waitFor({state:'detached'});
 };
 const errors=[],models=[];
 let overview=0,writes=0;
 page.on('pageerror',error=>errors.push(error.name));
 page.on('request',request=>{
  const path=new URL(request.url()).pathname;
  if(path.endsWith('/setup-overview'))overview++;
  if(path.endsWith('/select-appearance'))writes++;
  if(path.endsWith('.glb')&&path.startsWith('/models/'))models.push(path);
 });
 await open();
 await page.locator('#appearance-theme').waitFor();
 check(!await page.locator('#pet-size').count(),'desktop scale control on Web');
 await enter();await ready();
 for(const name of ['星空小魔女','莓果冬日','樱粉茶会','鲸鱼娘']){
  await choose(name);
  check(await button(name).getAttribute('aria-pressed')==='true','wrong set '+name);
 }
 check(await button('头饰').isDisabled()&&await button('衣装').isDisabled(),'mixed whale');
 await button('取消').click();
 check(await button('鼠尾草裙').getAttribute('aria-pressed')==='true','cancel');
 await button('头饰').click();await choose('星空小魔女');
 await button('衣装').click();await choose('樱粉茶会');
 await button('头饰').click();
 check(await button('星空小魔女').getAttribute('aria-pressed')==='true','lost headwear');
 if(!noGL){
  const dial=preview.getByRole('slider');
  await dial.press('ArrowRight');
  check(await dial.getAttribute('aria-valuenow')==='15','rotation');
 }
 check(!writes,'trial persisted');
 await preview.evaluate(node=>node.dataset.settingsDirty='true');
 await button('常规').click();await button('关闭设置').click();await page.keyboard.press('Escape');
 check(page.url().endsWith('/appearance'),'dirty form discarded');
 await preview.evaluate(node=>delete node.dataset.settingsDirty);
 await leave('常规');
 const unavailable=route=>route.fulfill({status:503,json:{error:'unavailable'}});
 await page.route('**/setup-overview',unavailable);
 const broken=noGL?'**/poster.png':'**/caelis-garden-outfit-v4.glb';
 await page.route(broken,unavailable);
 await enter();await failed();await leave('常规');
 await enter();await failed();await leave('关闭设置');
 await open();await enter();await failed();await leave('Esc');
 check(!overview&&!writes,'unexpected setup or write');
 await page.unroute(broken,unavailable);

 // Direct hashes still require setup. Their retry must be clickable in the panel.
 await open();await page.evaluate(()=>{location.hash='#/settings/appearance'});
 const retry=page.locator('.web-settings-panel>.operation-error button');
 await retry.waitFor();check(overview>0,'direct route skipped admission');
 await page.unroute('**/setup-overview',unavailable);
 await retry.click();await ready();
 // Hold an actual hash restore, then resolve it after a newer local action.
 // Include a stale rejection so the recovery banner cannot resurface either.
 for(const action of ['常规','关闭设置','Esc']){
  let release;
  const gate=new Promise(resolve=>{release=resolve;});
  const pending=[];
  const hold=route=>{
   const response=gate.then(()=>action==='关闭设置'?unavailable(route):
    route.fulfill({json:{value:{hasRuntimeChoice:false}}}));
   pending.push(response.then(()=>route.request().response()).then(r=>r.finished()));
   return response;
  };
  await page.route('**/setup-overview',hold);
  const started=page.waitForRequest('**/setup-overview');
  await page.evaluate(()=>{location.hash='#/tasks'});
  await started;
  await leave(action);
  check(pending.length>0,'no pending setup read');
  release();
  await Promise.all(pending);
  await page.unroute('**/setup-overview',hold);
  await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));
  check(page.url().endsWith(action==='常规'?'#/settings/general':'#/chat'),'stale navigation won');
  check(!await page.locator('.web-content>.operation-error,.web-settings-panel>.operation-error').count(),'stale recovery');
  if(action!=='常规')await open();
  if(action!=='Esc'){await enter();await ready();}
 }
 // Force a local history write to reject once. Both close paths must expose
 // the retry above the inert workspace and settle without a page error.
 for(const action of ['关闭设置','Esc']){
  await enter();await ready();
  await page.evaluate(()=>{
   const replace=history.replaceState;
   history.replaceState=function(...args){
    if(args[2]==='#/chat'){history.replaceState=replace;throw new Error('fixture');}
    return replace.apply(this,args);
   };
  });
  if(action==='Esc')await page.keyboard.press('Escape');else await button(action).click();
  await retry.click();
  await page.waitForURL(/#\/chat$/);
  await open();
 }
 // Substitute only the selected pack metadata. Serve real self-contained model bytes.
 await page.route('**/content-state',async route=>{
  const response=await route.fetch(),body=await response.json(),a=body.value.appearance;
  a.revision++;a.key='fixture/import';a.model='/models/stick.glb';
  await route.fulfill({response,json:body});
 });
 // Observe actual cancellation, including a remount of the identical URL.
 await page.evaluate(()=>{
  const send=window.fetch;
  window.cancelled=0;
  window.fetch=(url,init)=>{
   if(url==='/models/stick.glb')init.signal.addEventListener('abort',()=>window.cancelled++);
   return send(url,init);
  };
 });
 const glb='**/models/stick.glb';
 if(noGL){
  await enter();await failed();await leave('Esc');
  check(!models.includes('/models/stick.glb'),'unavailable WebGL fetched model');
 }else{
  const hold=()=>{};
  await page.route(glb,hold);
  for(const [index,action] of ['常规','关闭设置','Esc','switch','timeout'].entries()){
   if(index===2||index===3)await open();
   const started=page.waitForRequest(glb);
   await enter();await started;
   if(action==='switch'){
    await choose('鼠尾草裙');await ready();await leave('常规');
   }else if(action==='timeout'){
    await failed();await leave('常规');
   }else await leave(action);
   await page.waitForFunction(n=>window.cancelled===n,index+1);
  }
  await page.unroute(glb,hold);
  await page.route(glb,unavailable);
  const before=models.length;
  await enter();await failed();await leave('常规');
  check(models.length===before+3,'unexpected retry budget');
  await page.unroute(glb,unavailable);
  await enter();await preview.locator('canvas').waitFor();
  await leave('关闭设置');
 }
 check(!errors.length,'unexpected page errors '+errors.join(','));
}
