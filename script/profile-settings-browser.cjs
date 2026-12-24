async page=>{
 const assert=(value,label)=>{if(!value)throw Error(label)};
 const url=new URL(page.url());
 url.searchParams.set('picker','1');
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const retired=new URL(url);
 retired.searchParams.set('retiredAccount','1');
 await page.goto(retired.href);
 await page.getByText('Codex 连接已失效。请在 Caelis 登录 ChatGPT 并重新选模型。',{exact:true}).waitFor();
 assert((await page.locator('.runtime-model-summary').first().innerText()).includes('ChatGPT'),'legacy account must prompt for ChatGPT sign-in');
 await page.addInitScript(()=>{
  const model=(id,name,profile)=>({id,name,profile,uses:[],unavailable:false});
  const connections=[
   {kind:'provider',id:'chatgpt',name:'chatgpt',models:[model('chatgpt/gpt-5.4','GPT-5.4','provider:one')]},
   {kind:'agent',id:'codex',name:'Codex CLI',models:[{...model('acp:codex:abc','ACP · codex — GPT-5.4','acp:codex:abc'),remote:'gpt-5.4'}]},
   {kind:'provider',id:'deepseek',name:'deepseek',models:[model('deepseek/deepseek-flash','DeepSeek Flash','provider:two')]},
   {kind:'agent',id:'antigravity',name:'Antigravity',models:[model('acp:antigravity:long','ACP · antigravity — Gemini 3 Pro Experimental Long Context Preview','acp:antigravity:long')]},
  ];
  const models=connections.flatMap(g=>g.models.map(m=>({model:m.profile,name:m.name,efforts:['low','high'],defaultEffort:'high',serviceTiers:[]})));
  const roles=['breeze','orbit','zenith','guardian','guardian-screen'].map((id,i)=>({id,modelIds:models.map(m=>m.model),selection:{model:i===4?'':models[[2,0,1,0][i]].model,effort:i===4?'':'high'},inherited:i===4}));
  let revision=1;
  window.writes=[];
  const done={id:'test',revision:'2',sequence:3,stage:'complete'};
  window.fixtureProfileMethods={
   ProfileConfiguration:()=>structuredClone({revision:String(revision),models,connections,team:{revision:String(revision),available:true,roles,models}}),
   RuntimeConnectionCatalog:kind=>({choices:({'api-key':['deepseek','magpie','ollama','xiaomi','custom'],account:['chatgpt','grok'],'installed-agent':['codex','antigravity']})[kind].map(id=>({id,name:id,custom:id==='custom'}))}),
   SetupCatalog:({action})=>action==='endpoints'?[{value:'https://example.invalid/v1'}]:['deepseek-pro','deepseek-reasoner'].map(value=>({value,label:value})),
   StartRuntimeConnection:({kind,choice,model:id})=>{
    if(kind==='agent')window.startedCLI=choice;
    if(window.failConnect)return {...done,stage:'failed',message:'连接失败'};
    if(choice==='chatgpt')return {...done,sequence:1,revision:'1',stage:'authorization',authorization:{url:'https://example.invalid/authorize?state=private-test',canSubmit:false}};
    if(choice==='codex')return {...done,sequence:1,stage:'models',models:[{id:'gpt-5.5',name:'GPT-5.5'}]};
    connections[2].models.push(model(choice+'/'+id,id,'provider:'+id));revision++;return done;
   },
   WaitRuntimeConnection:(_,after)=>new Promise(resolve=>{if(after===1)window.finishLogin=()=>resolve({...done,sequence:2,stage:'models',models:[{id:'gpt-5.5',name:'GPT-5.5'}]})}),
   AdvanceRuntimeConnection:({input})=>{connections[0].models.push(model('chatgpt/'+input.model,input.model,'provider:'+input.model));revision++;return done},
   CancelRuntimeConnection:()=>{},
   ChangeProfileConfiguration:(_,change)=>{
    window.writes.push(change);
    if(change.expectedRevision!==String(revision))return {outcome:'conflicted'};
    if(change.action==='remove-profiles')for(const group of connections)group.models=group.models.filter(m=>!change.profiles.includes(m.profile));
    if(change.action==='bind')roles.find(r=>r.id===change.id).selection=change.selection;
    revision++;return {outcome:'committed'};
   }
  };
 });
 await page.goto(url.href);
 const shot=async name=>{
  const path='.cache/evidence/profiles-'+url.searchParams.get('theme')+'-'+page.viewportSize().width+'-'+name+'.png';
  await page.screenshot({path,animations:'disabled'});
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'horizontal overflow');
 };
 const rows=page.locator('.profile-row'),add=page.locator('.profile-header .primary'),grid=page.locator('.profile-grid'),options=page.locator('.provider-connection .model-picker-options button');
 const sources=page.locator('.model-source-row');
 await sources.first().waitFor();
 assert(await page.locator('.runtime-model-summary').count()===2&&!await page.locator('.model-source-status').count(),'global controls');
 for(const index of [1,2]){
  await sources.nth(index).click();
  await sources.first().waitFor({state:'detached'});
  assert(!await page.locator('.runtime-model-summary').count(),'duplicate selector');
  await page.keyboard.press('Escape');
 }
 await shot('home');
 await sources.first().click();
 await rows.nth(3).waitFor();
 await page.mouse.move(1,1);
 await shot('list');
 const filter=page.locator('.profile-tools input[type=search]');
 const narrow=page.viewportSize().width<500;
 assert(await rows.first().evaluate(el=>el.offsetHeight)===(narrow?58:46),'row height');
 await filter.fill('GPT-5.4');assert(await rows.count()===2,'duplicate name lost');
 await filter.fill('Codex CLI');assert(await rows.count()===1,'source search');
 await filter.fill('Pro');assert(await rows.count()===1,'provider prefix matched Pro');
 await filter.fill('provider:two');assert(await rows.count()===1,'profile ID search');
 await filter.fill('');
 const trash=rows.first().locator('button');
 if(narrow)await trash.tap();else{
  await trash.focus();
  assert(await trash.evaluate(b=>getComputedStyle(b).opacity==='1'),'keyboard remove hidden');
  await page.keyboard.press('Enter');
 }
 const modal=page.locator('.profile-confirm');
 await modal.getByText('取消').click();
 assert(await rows.count()===4,'cancel deleted');

 await page.getByText('实验性功能',{exact:true}).first().click();
 await page.locator('.runtime-experiments [role=switch]').nth(1).waitFor();
 await page.keyboard.press('Escape');
 await page.getByText('代理团队',{exact:true}).first().click();
 await page.locator('.task-title').last().waitFor();
 await shot('team');
 const teamPicker=page.locator('.runtime-team .runtime-model-summary');
 await teamPicker.first().click();
 const picker=page.locator('.runtime-model-picker');
 await picker.locator('.model-picker-options button').filter({hasText:'GPT-5.4'}).first().click();
 await picker.locator('button.primary').click();
 await picker.waitFor({state:'detached'});
 assert(await page.evaluate(()=>window.writes[0].action==='bind'&&window.writes[0].id==='breeze'&&!window.fixtureSelections.length),'team changed global');

 await page.keyboard.press('Escape');
 await add.click();
 await grid.getByText('ChatGPT').waitFor();
 await shot('providers');
 await filter.fill('codex');assert(await grid.locator('button').count()===1,'separate Codex CLI from ChatGPT');
 assert(!await page.evaluate(()=>window.startedCLI),'listing providers started an agent');
 await grid.getByText('Codex CLI').click();
 await options.first().waitFor();
 assert(await page.evaluate(()=>window.startedCLI==='codex'),'explicit CLI selection');
 assert(!await page.locator('.provider-config-footer').count(),'unexpected detection step');
 await page.locator('.profile-header button').click();
 await grid.getByText('ChatGPT').click();
 await page.evaluate(()=>window.failConnect=true);
 await page.locator('.provider-config-footer .primary').click();
 await page.locator('.provider-connection .settings-note[role=status]').last().waitFor();
 await page.evaluate(()=>window.failConnect=false);
 await page.locator('.profile-header button').click();
 await grid.getByText('ChatGPT').click();
 await page.locator('.provider-config-footer .primary').click();
 await page.locator('.authorization-primary').waitFor();
 assert(!await options.count()&&!await page.getByText(/private-test/).count(),'account models or private URL shown before login');
 await shot('chatgpt');
 await page.evaluate(()=>window.finishLogin());
 await options.nth(1).waitFor();
 assert(await options.first().isDisabled(),'existing account choice');
 await options.nth(1).click();
 await page.locator('.provider-connection .setup-end button.primary').click();
 await rows.nth(4).waitFor();
 await add.click();

 await grid.getByText('DeepSeek').click();
 await page.locator('.provider-connection input[type=password]').fill('synthetic');
 await page.locator('.provider-config-footer .primary').click();
 await page.locator('.profile-header button').click();
 await page.locator('.provider-connection input[type=password]').waitFor();
 await page.locator('.provider-config-footer .primary').click();
 await options.nth(2).waitFor();
 await filter.fill('pro');assert(await options.count()===1,'model search');
 await filter.fill('');
 await shot('models');
 assert(await options.first().isDisabled(),'already added');
 await options.nth(1).focus();
 await page.keyboard.press('End');assert(await options.nth(2).evaluate(b=>b===document.activeElement),'End');
 await page.keyboard.press('ArrowDown');assert(await options.nth(1).evaluate(b=>b===document.activeElement),'skip disabled');
 await page.keyboard.press('Home');await page.keyboard.press('Space');await page.keyboard.press('ArrowDown');await page.keyboard.press('Enter');
 await page.locator('.provider-config-footer .primary').click();
 await rows.nth(6).waitFor();
 await shot('added');
 assert(await page.locator('.profile-row.is-new').count()===2,'multi-connect highlight');
 await rows.filter({hasText:'DeepSeek Flash'}).click({button:'right'});
 await page.locator('.profile-menu').getByText('批量管理').click();
 await filter.fill('Codex CLI');
 await page.locator('.profile-tools input[type=checkbox]').check();
 await filter.fill('');
 await page.getByText('移除所选',{exact:false}).click();
 assert(await modal.locator('.profile-pair').count()===2,'remove confirmation');
 await shot('remove');
 await modal.locator('.setup-end button').last().click();
 await rows.nth(5).waitFor({state:'detached'});
 await rows.nth(4).waitFor();
 assert(await page.evaluate(()=>window.writes[1].profiles.sort().join(',')==='acp:codex:abc,provider:two'),'wrong profile ids');
 const one=rows.filter({hasText:'Antigravity'}).locator('button');
 if(narrow)await one.tap();else{await one.focus();await page.keyboard.press('Enter')}
 await modal.locator('.setup-end button').last().click();
 await rows.nth(4).waitFor({state:'detached'});
 await rows.nth(3).waitFor();
 assert(await page.evaluate(()=>window.writes[2].profiles.join(',')==='acp:antigravity:long'&&!window.fixtureSelections.length),'single removal changed preferences');

 assert(!errors.length,errors.join(' '));
}
