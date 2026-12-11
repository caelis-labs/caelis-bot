// playwright-cli run-code --filename=script/telegram-link-browser-check.mjs
// Fresh context on telegram-link-preview; every Telegram destination is intercepted.
async page=>{
 const base=new URL(page.url()).origin,baseline=new URL(page.url()).searchParams.has('baseline'),apiCalls=[];
 await page.goto(base+'/acceptance');
 const source=await(await page.request.get(base+'/wails/runtime.js')).text();
 const routes=await page.evaluate(async()=>(await import('/src/web-routes.ts')).webRoutes);
 const names=Object.fromEntries(Object.entries(routes).map(([name,route])=>[route.path,name.split('.').at(-1)]));
 await page.addInitScript({content:'(()=>{'+source.replace('export const Call=','window.fixtureCall=')+'window.fixtureWindowOpens=0;window.open=()=>{window.fixtureWindowOpens++;return null;};})();'});
 await page.context().route('https://t.me/**',route=>route.fulfill({contentType:'text/html',body:'<!doctype html><title>Synthetic Telegram target</title><p>Intercepted locally. No Telegram connection.</p>'}));
 await page.route('**/api/v1/**',async route=>{
  const path=new URL(route.request().url()).pathname;
  if(path==='/api/v1/bootstrap')return route.fulfill({json:{csrf:'fixture',version:'FIXTURE-telegram',capabilities:{web:true}}});
  if(path==='/api/v1/composer/claim')return route.fulfill({json:{editing:true,epoch:'fixture'}});
  if(path==='/api/v1/events')return route.fulfill({contentType:'text/event-stream',body:': fixture\n\n'});
  if(path==='/api/v1/tasks/worker-list')return route.fulfill({json:{value:[]}});
  const method=names[path];apiCalls.push(method??'unsupported');
  if(['DisconnectTelegram','ForgetTelegram'].includes(method))throw Error('unexpected configuration mutation');
  if(!method)return route.fulfill({status:404,json:{error:'fixture_unavailable'}});
  const args=route.request().postDataJSON()?.args??[];
  if(method==='ConnectTelegram'){
   if(!['','SYNTHETIC_INVALID_TOKEN'].includes(args[0])||args[1]!==false)throw Error('unexpected fixture connection arguments');
   if(args[0]){
    await page.evaluate(()=>{fixtureTelegram.issue='invalid_token'});
    return route.fulfill({status:400,json:{error:'invalid_token'}});
   }
  }
  const value=await page.evaluate(async({method,args})=>fixtureCall.ByName(method,...args),{method,args});
  return route.fulfill({json:{value}});
 });
 await page.goto(base+'/web.html#/settings/telegram');
 if(baseline){
  await page.getByText('等待配对',{exact:true}).waitFor();
  const before=apiCalls.length,pages=page.context().pages().length;
  await page.getByRole('button',{name:'在 Telegram 打开',exact:true}).click();await page.waitForTimeout(700);
  const result=await page.evaluate(()=>({windowOpenCalls:fixtureWindowOpens,nativeCalls:fixtureNativeLinks.length,stillWaiting:!!document.querySelector('.telegram-state-pairing'),hash:location.hash}));
  result.popups=page.context().pages().length-pages;result.navigationReads=apiCalls.slice(before).filter(m=>m==='SetupOverview').length;
  if(result.popups||result.windowOpenCalls||result.nativeCalls||!result.stillWaiting||!result.navigationReads)throw Error('baseline did not reproduce navigation-only failure');
  return {baseline:true,...result};
 }
 await page.getByRole('heading',{name:'在 Telegram 中配对'}).waitFor();
 await page.getByText('@fixture_caelis_bot',{exact:true}).waitFor();
 const expected=await page.evaluate(()=>fixtureTelegram.pairURL),opened=[];
 const open=async(link,url,keyboard=false)=>{
  const pending=page.waitForEvent('popup');
  if(keyboard){await link.focus();await page.keyboard.press('Enter');}else await link.click();
  const target=await pending;await target.waitForLoadState();
  if(target.url()!==url)throw Error('destination or full parameters changed');
  if(!await target.evaluate(()=>window.opener===null&&document.referrer===''))throw Error('external link leaked opener/referrer');
  opened.push({exactTarget:true,keyboard,startPreserved:new URL(url).searchParams.has('start')});await target.close();
 };
 const link=page.getByRole('link',{name:'打开 Telegram',exact:true});
 if(await link.getAttribute('href')!==expected)throw Error('pair payload missing from anchor');
 await open(link,expected);await open(link,expected,true);
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.fixtureCopied=text}}}));
 await page.getByRole('button',{name:'复制配对链接',exact:true}).click();
 if(!await page.evaluate(()=>fixtureCopied===fixtureTelegram.pairURL))throw Error('copied link lost payload');
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('synthetic permission denied')}}}));
 await page.getByRole('button',{name:'复制配对链接',exact:true}).click();
 const manual=page.getByRole('textbox',{name:'完整配对链接',exact:true});await manual.waitFor();
 if(await manual.inputValue()!==expected)throw Error('manual copy fallback lost payload');
 await page.screenshot({path:'output/playwright/telegram-web-copy-fallback.png'});
 await page.setViewportSize({width:390,height:800});
 if(!await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))throw Error('pair-link fallback overflowed a narrow window');
 await page.screenshot({path:'output/playwright/telegram-web-copy-narrow.png'});
 await page.setViewportSize({width:1280,height:720});
 await page.evaluate(()=>{Object.assign(fixtureTelegram,{candidate:'Synthetic Owner',confirmationId:'fixture-confirmation'})});
 await page.getByRole('heading',{name:'确认 Telegram 账号'}).waitFor();
 if(await page.locator('.channel-account-avatar').textContent()!=='SO')throw Error('candidate avatar did not match the reported account');
 await page.getByText('Synthetic Owner 是你的 Telegram 账号吗？',{exact:true}).waitFor();
 await page.getByRole('button',{name:'是，连接我的账号',exact:true}).waitFor();
 if(await page.getByText('已连接',{exact:true}).count())throw Error('candidate silently authorized');
 await page.getByRole('button',{name:'是，连接我的账号',exact:true}).click();await page.getByText('已连接',{exact:true}).waitFor();
 await open(page.getByRole('link',{name:'在 Telegram 打开',exact:true}),'https://t.me/fixture_caelis_bot');
 await page.evaluate(()=>Object.assign(fixtureTelegram,{paired:false,owner:'',candidate:'',pairURL:'',issue:'pairing_expired'}));
 await page.getByText('配对链接已过期，请重新连接获取新链接。',{exact:true}).waitFor();
 if(await link.count()||await page.getByRole('link',{name:'在 Telegram 打开',exact:true}).count()||await manual.count())throw Error('expired pairing kept a usable link');
 await page.evaluate(()=>Object.assign(fixtureTelegram,{issue:'',pairURL:'javascript:alert(1)'}));
 await page.getByRole('button',{name:'打开 Telegram',exact:true,disabled:true}).waitFor();
 await page.getByRole('button',{name:'重新生成链接',exact:true}).click();
 await link.waitFor();
 const regenerated=await link.getAttribute('href');
 if(regenerated===expected||!new URL(regenerated).searchParams.has('start')||await manual.count())throw Error('new pairing link kept stale clipboard state or payload');
 const reentry={};
 const manage=page.locator('.telegram-manage'),forget=manage.getByRole('button',{name:'移除连接',exact:true});
 const noticeFor={
  webhook:'此 Bot 正通过其他服务接收消息。',
  credential:'无法读取本机 Telegram 凭据。',
  invalid_token:'Token 无效，请从 BotFather 重新复制 API Token。',
 };
 for(const [issue,message] of Object.entries(noticeFor)){
  await page.evaluate(issue=>Object.assign(fixtureTelegram,{enabled:false,bot:'fixture_caelis_bot',pairURL:'',issue}),issue);
  await page.getByRole('alert').filter({hasText:message}).waitFor();
  reentry[issue]={};
  for(const width of [1280,390]){
   await page.setViewportSize({width,height:width===390?840:900});
   await forget.click();
   const confirmation=manage.getByRole('group');
   await confirmation.waitFor();
   const dimensions=await page.evaluate(()=>{
    const widthOf=selector=>{
     const rect=document.querySelector(selector).getBoundingClientRect();
     return [rect.left,rect.right];
    };
    return Object.fromEntries([
     ['field','.telegram-token-field'],['notice','.telegram-notice, #telegram-token-error'],
     ['manage','.telegram-manage'],['confirmation','.telegram-forget'],
    ].map(([name,selector])=>[name,widthOf(selector)]));
   });
   for(const box of [dimensions.notice,dimensions.manage,dimensions.confirmation]){
    if(box.some((edge,i)=>Math.abs(edge-dimensions.field[i])>1))throw Error(`reentry ${issue} at ${width}px was misaligned: ${JSON.stringify(dimensions)}`);
   }
   reentry[issue][width]=dimensions;
   await page.screenshot({path:`output/playwright/pr432/telegram-${issue}-${width}.png`});
   await confirmation.press('Escape');
   await confirmation.waitFor({state:'hidden'});
  }
 }
 await page.evaluate(()=>Object.assign(fixtureTelegram,{enabled:false,bot:'',pairURL:'',issue:''}));
 await manage.waitFor({state:'hidden'});
 await open(page.getByRole('link',{name:'创建 Telegram Bot',exact:true}),'https://t.me/BotFather');
 const form=page.locator('.telegram-token-form'),input=page.getByLabel('Bot Token',{exact:true}),submit=form.getByRole('button',{name:'连接 Telegram'});
 if(!await submit.isDisabled()||await input.getAttribute('type')!=='password')throw Error('initial token form must be masked and empty');
 const geometry=async()=>page.evaluate(()=>{
  const rect=selector=>document.querySelector(selector).getBoundingClientRect();
  const pane=rect('.settings-main'),field=rect('.telegram-token-field'),submit=rect('.telegram-connect');
  return {width:innerWidth,ratio:field.width/pane.width,equal:field.width===submit.width,
   centered:Math.abs((field.left+field.right)-(pane.left+pane.right))<18,
   fits:document.documentElement.scrollWidth<=innerWidth&&field.left>=pane.left&&field.right<=pane.right};
 });
 await page.setViewportSize({width:1280,height:820});
 const wide=await geometry();
 if(!wide.equal||!wide.centered||wide.ratio<.56||wide.ratio>.64)throw Error('unexpected desktop geometry '+JSON.stringify(wide));
 await page.screenshot({path:'output/playwright/telegram-setup-wide.png'});
 await page.setViewportSize({width:390,height:700});
 const narrow=await geometry();
 if(!narrow.equal||!narrow.fits||narrow.ratio<.85)throw Error('unexpected narrow geometry '+JSON.stringify(narrow));
 await page.screenshot({path:'output/playwright/telegram-setup-narrow.png'});
 await page.getByText('如何获取 Bot Token？',{exact:true}).click();
 await page.getByText(/新建 Bot：.*\/newbot/).waitFor();
 await page.getByText(/已有机器人？.*\/mybots/).waitFor();
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{readText:async()=>{throw Error('synthetic permission denied');}}}));
 await page.getByRole('button',{name:'粘贴 Bot Token'}).click();
 await page.getByText('请在输入框中手动粘贴 Bot Token。').waitFor();
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,value:{readText:async()=> 'SYNTHETIC_INVALID_TOKEN'}}));
 await page.getByRole('button',{name:'粘贴 Bot Token'}).click();
 await input.press('Enter');
 await form.getByRole('alert').waitFor();
 if(await input.inputValue()||await input.getAttribute('aria-invalid')!=='true'||!await submit.isDisabled())throw Error('invalid token was retained or lost inline feedback');
 await page.screenshot({path:'output/playwright/telegram-invalid-narrow.png'});
 const web={opened,windowOpenCalls:await page.evaluate(()=>fixtureWindowOpens),copy:true,manualCopy:true,narrowFits:true,candidateThenExplicitConfirmation:true,expiredLinkRemoved:true,invalidProtocolDisabled:true,nativeOpenCalls:await page.evaluate(()=>fixtureNativeLinks.length)};
 if(web.windowOpenCalls||web.nativeOpenCalls)throw Error('web used a programmatic/native opener');
 const before=apiCalls.length;
 const refused=await page.evaluate(async()=>{try{await (await import('/src/desktop.ts')).desktop('OpenTelegramSetup',true);return false;}catch{return true;}});
 if(!refused||apiCalls.slice(before).some(method=>['SetupOverview','unsupported'].includes(method)))throw Error('native-only method silently navigated or dispatched to server');
 web.nativeOnlyMethodRefused=true;
 // Default (desktop) transport still invokes the native method, never anchors.
 await page.goto(base+'/acceptance');const native=page.getByRole('button',{name:'打开 Telegram',exact:true});await native.waitFor();
 await native.click();await page.waitForFunction(()=>fixtureNativeLinks.length===1);
 if(!await page.evaluate(()=>fixtureNativeLinks[0].pair===true&&fixtureNativeLinks[0].url===fixtureTelegram.pairURL))throw Error('desktop opener contract changed');
 await page.getByRole('button',{name:'复制配对链接',exact:true}).click();
 if(!await page.evaluate(()=>fixtureCopied===fixtureTelegram.pairURL))throw Error('desktop copy lost payload');
 await page.evaluate(()=>{fixtureOpenFailure=true});await native.click();
 await page.getByText('无法打开 Telegram。配对时请复制完整配对链接，在浏览器中打开。',{exact:true}).waitFor();
 if(!await page.getByRole('button',{name:'复制配对链接',exact:true}).isEnabled())throw Error('opener failure removed fallback');
 await page.screenshot({path:'output/playwright/telegram-desktop-opener-fallback.png'});
 return {web,setup:{wide,narrow,reentry,clipboardFallback:true,invalidCleared:true},desktop:{nativeMethod:true,pairArgument:true,fullPayload:true,copyFallback:true},configurationMutations:apiCalls.filter(m=>['ConnectTelegram','DisconnectTelegram','ForgetTelegram'].includes(m)).length};
}
