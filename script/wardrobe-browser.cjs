// Run against a fresh paired cmd/web-fixture -reader with zh-CN.
// The reader seeds a synthetic assistant message for the second tab.
async page=>{
 const check=(ok,what)=>{if(!ok)throw Error(what)};
 await page.locator('.web-editing').filter({hasText:'测试后端'}).waitFor();
 const button=name=>page.getByRole('button',{name,exact:true});
 const click=name=>button(name).click();
 let writes=0;
 page.on('request',request=>{if(request.url().endsWith('/select-appearance'))writes++;});
 const history=await page.context().newPage();
 try{
  await history.goto(new URL(page.url()).origin);
  const avatar=history.locator('.portrait-avatar img').first();
  await avatar.waitFor({state:'attached'});
  const original=await avatar.getAttribute('src');
  await click('设置');await click('外观');
  await click('头饰');await click('星空小魔女');await click('莓果冬日');await click('星空小魔女');
  await click('衣装');await click('樱粉茶会');
  await page.locator('.wardrobe-actions .primary:enabled').waitFor();
  check(!writes&&await avatar.getAttribute('src')===original,'trial escaped settings');
  // A rejected write must leave the previous selection available to cancel.
  const path='**/select-appearance';
  await page.route(path,route=>{
   const body=route.request().postDataJSON();
   body.args[0]='fixture:unavailable';
   return route.continue({postData:JSON.stringify(body)});
  });
  await click('确认');
  await page.locator('.appearance-settings .operation-error').waitFor();
  await page.unroute(path);
  check(writes===1&&await avatar.getAttribute('src')===original,'failed save changed avatar');
  await click('取消');await click('套装');
  check(await button('鼠尾草裙').getAttribute('aria-pressed')==='true','lost original');
  await click('樱粉茶会');await click('头饰');await click('星空小魔女');
  await click('确认');
  await history.locator('.portrait-avatar img[src*="sakura-tea-v2/with-caelis-star-witch-v2"]').first().waitFor({state:'attached'});
  check(writes===2,'unexpected write count');
  await page.reload();await click('头饰');
  check(await button('星空小魔女').getAttribute('aria-pressed')==='true','headwear not restored');
  await click('衣装');
  check(await button('樱粉茶会').getAttribute('aria-pressed')==='true','clothing not restored');
  // An unavailable history thumbnail must never reset the saved actor.
  let resets=0;
  history.on('request',r=>{if(r.url().endsWith('/fallback-appearance'))resets++;});
  await click('套装');
  for(const [name,id] of [['棱彩裙','prism'],['水手服','sailor']]){
   const poster='/portraits/ne10-'+id+'-v1/poster.png';
   await history.route('**'+poster,r=>r.abort(),{times:1});
   await click('Ne10 · '+name);
   await page.locator('.wardrobe-actions .primary:enabled').waitFor();
   await click('确认');
   await history.waitForFunction(()=>document.querySelector('img.bot-avatar[data-fallback]')?.naturalWidth>0);
   check(!resets,'thumbnail failure reset '+id);
   await history.reload();
   await history.waitForFunction(src=>document.querySelector('img.bot-avatar[src="'+src+'"]')?.naturalWidth>0,poster);
  }
 }finally{await history.close();}
}
