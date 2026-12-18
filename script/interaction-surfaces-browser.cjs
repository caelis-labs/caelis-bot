// Run against script/bubble-preview.mjs with the built renderer. All provider
// data and dispatches stay inside the fixture, including the held-pointer race.
async page=>{
 const base=new URL(page.url()).origin;
 const check=(ok,why)=>{if(!ok)throw Error(why);};
 const errors=[];
 page.on('pageerror',error=>errors.push(error.message));
 const engine=page.context().browser().browserType().name();
 const line='git diff -- docs/审批流程.md';
 const options=[
  {id:'persist:α',scope:'allow_always',labelKey:'chat.allowOnce',label:'Always allow for this project'},
  {id:'reject/7',scope:'reject_once',labelKey:'chat.decline',label:'此次拒绝'},
  {id:'run-once',scope:'allow_once',labelKey:'chat.allowOnce',label:'Run just this command'},
 ];
 const request={id:'acp-1',title:line,action:'permission',status:'pending',taskTitle:'发布记录',
  description:'核对文档改动，保留本地草稿。',command:{line,directory:'/work/neon'},choices:options};
 const secret={id:'token',title:'测试凭据',secret:true,type:'string',options:[]};
 const form={id:'form',titleKey:'chat.confirmationRequired',status:'pending',questions:[
  {id:'regions',type:'select',multiple:true,title:'选择比较目标',options:[{id:'local',label:'本地'},{id:'prior',label:'上一版'}]},
  {id:'choice',type:'boolean',title:'保留原始记录？',options:[]},secret],
  choices:[{id:'answer',labelKey:'chat.submitAnswer'},{id:'cancel',label:'取消'}]};
 const question={shortId:'Q42',binding:'round-17',answerScope:'isolated',taskTitle:'发布记录',state:'',
  title:'这次验收采用哪种记录方式？',context:'也可以补充你自己的要求。',options:['简洁摘要','保留完整记录'],expiresAt:Math.floor(Date.now()/1000)+3600};
 const publish=(approvals,cards=[])=>page.evaluate(([a,c])=>window.fixtureInteractions(a,c),[approvals,cards]);
 const shell=page.locator('[data-interaction-drawer]');
 const card=shell.locator('.interaction-form:not([hidden])');
 const buttons=card.locator('.approval-choices button');
 const ready=()=>page.locator('[data-state=expanded][data-interaction-drawer]:not([data-guarded])').waitFor();
 const next=()=>shell.getByRole('button',{name:'下一项'}).click();
 const prev=()=>shell.getByRole('button',{name:'上一项'}).click();
 const verifyFit=async()=>check(await shell.evaluate(el=>{
  const box=el.getBoundingClientRect();
  const regions=[el,...el.querySelectorAll('.interaction-header,.interaction-body,.approval-choices,button,pre')].filter(e=>e.getClientRects().length);
  return box.x>=0&&box.right<=innerWidth+.5&&box.y>=0&&box.bottom<=innerHeight+.5&&regions.every(e=>e.scrollWidth<=e.clientWidth+1);
 }),'clipping or horizontal scroll');
 for(const surface of ['history','bubble']){
  const pet=surface==='bubble';
  const out='output/playwright/v4/'+engine+'-'+surface;
  await page.emulateMedia({colorScheme:'light',reducedMotion:'no-preference'});
  await page.setViewportSize(pet?{width:360,height:480}:{width:640,height:690});
  await page.goto(base+'/?surface='+surface+'&lang=zh-CN&fixture=interaction-drawer&questionCase=empty');
  await page.waitForFunction(()=>!!window.fixtureInteractions);
  const editor=page.locator('.composer-editor');
  if(!pet)await editor.fill('编辑区草稿');
  await publish([request]);
  await ready();
  check(await page.locator('h3:visible').count()===1&&await card.locator('pre code').innerText()===line,'duplicate heading or changed line');
  check(!await shell.locator('.interaction-warning').count(),'invented sandbox flag');
  check(JSON.stringify(await buttons.allTextContents())===JSON.stringify(options.map(o=>o.label)),'changed ACP names or order');
  check(await buttons.first().getAttribute('data-tone')==='persistent'&&await buttons.last().getAttribute('data-tone')==='primary','persistent choice looks primary');
  if(!pet)check(await editor.evaluate(el=>document.activeElement===el),'arrival took editor focus');
  await verifyFit();
  await shell.screenshot({path:out+'-acp.png'});
  await shell.locator('.interaction-collapse').click();
  await publish([{...request,description:'同一请求刷新'}]);
  await card.getByText('同一请求刷新').waitFor({state:'attached'});
  check(await shell.getAttribute('data-state')==='collapsed','refresh overrode manual collapse');
  await publish([request,form]);
  const password=card.locator('input[type=password]');
  await password.waitFor();
  await ready();
  check(!await card.locator('input:not([type=password])').count(),'select gained free input');
  await password.fill('fixture-only');
  await publish([request,form],[question]);
  await shell.locator('.interaction-new').waitFor();
  check(await password.evaluate(el=>document.activeElement===el),'new arrival interrupted editing');
  await card.getByText('本地',{exact:true}).click();
  await card.getByText('上一版',{exact:true}).click();
  await card.locator('.question-options').nth(1).locator('button').first().click();
  await next();
  const input=card.getByRole('textbox',{name:'你的回答'});
  await input.fill('保留这段草稿');
  await page.keyboard.press('Escape');
  const trigger=shell.locator('.interaction-trigger');
  await trigger.focus();
  await page.keyboard.press('Enter');
  await ready();
  check(await input.inputValue()==='保留这段草稿'&&await shell.locator('time').count()===1,'question draft or deadline lost');
  await prev();
  await ready();
  check(await password.inputValue()==='fixture-only','switched request lost the secret draft');
  await buttons.first().click();
  await page.waitForFunction(()=>window.fixtureDecision?.id==='form');
  const answered=await page.evaluate(()=>window.fixtureDecision);
  check(answered.choice==='answer'&&answered.answers.token[0]==='fixture-only'&&answered.answers.regions.join()==='local,prior'&&answered.answers.choice[0]==='true','native multi-field answer changed');
  await card.locator('[data-question-pending]').waitFor();
  await ready();
  await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
  await page.setViewportSize(pet?{width:360,height:480}:{width:348,height:485});
  await verifyFit();
  await shell.screenshot({path:out+'-question-dark.png'});
  const option=card.locator('.question-prompt-options button').first();
  await option.focus();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.waitForFunction(()=>window.fixtureQuestionResult?.[0]==='Q42');
  const reply=await page.evaluate(()=>window.fixtureQuestionResult);
  check(reply[1]==='round-17'&&reply[2]==='2'&&reply[3].startsWith('isolated.'),'option index, binding or receipt namespace changed');
  await card.locator('[data-approval-id="acp-1"]').waitFor();
  await ready();
  const replacement={...request,id:'acp-2'};
  const point=await buttons.first().boundingBox();
  await page.mouse.move(point.x+20,point.y+15);
  await page.mouse.down();
  await publish([replacement]);
  await card.locator('[data-approval-id="acp-2"]').waitFor();
  check(await shell.evaluate(e=>!e.getAnimations().length),'motion not reduced');
  await ready();
  await page.mouse.up();
  check(await page.evaluate(()=>window.fixtureDecisions.length===1),'held press approved replacement');
  await buttons.first().focus();
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await page.waitForFunction(()=>window.fixtureDecision?.id==='acp-2');
  await shell.waitFor({state:'detached'});
  check(await page.evaluate(()=>window.fixtureDecisions.length===2&&window.fixtureDecision.choice==='reject/7'),'duplicate submission or wrong ACP optionId');
  const rule='allow '+('commands/verification/'.repeat(24))+'end';
  const command='git status -- '+('sample-path/'.repeat(40))+'file.md';
  await publish([{id:'codex',titleKey:'chat.approveCommand',status:'pending',action:command,target:'/work',choices:[
   {id:'decision-0',labelKey:'chat.allowSession',scope:'session'},
   {id:'decision-1',labelKey:'chat.allowCommandRule',scope:'rule',details:rule},
   {id:'decision-2',labelKey:'chat.allowOnce',scope:'once'},
   {id:'decision-3',labelKey:'chat.decline',scope:'deny'}]}]);
  await ready();
  check(await buttons.first().textContent()==='允许本次会话'&&await buttons.nth(2).textContent()==='允许这一次','unlabelled enum not localized');
  check(await card.locator('pre code').innerText()===command&&await buttons.nth(1).locator('code').innerText()===rule,'long command/rule truncated');
  for(const selector of ['.interaction-body','.approval-choices']){
   check(await card.locator(selector).evaluate(e=>{e.scrollTop=e.scrollHeight;return e.scrollTop>0&&e.scrollTop+e.clientHeight>=e.scrollHeight-1;}),'inaccessible '+selector);
  }
  await verifyFit();
  await buttons.last().click();
  await page.waitForFunction(()=>window.fixtureDecision?.id==='codex');
  check(await page.evaluate(()=>window.fixtureDecision.choice==='decision-3'),'native enum ID changed');
  await shell.waitFor({state:'detached'});
  await publish([],[{...question,binding:'round-18',options:[]}]);
  await ready();
  check(!await card.locator('.question-prompt-options').count(),'invented free text options');
  await card.locator('.question-dismiss').click();
  await page.waitForFunction(()=>window.fixtureQuestionResult?.[1]==='round-18');
  check(await page.evaluate(()=>window.fixtureQuestionResult.length===3&&!window.fixtureQuestionResult[2].startsWith("isolated.")),'dismiss sent an answer');
  await shell.waitFor({state:'detached'});
  await publish([],[{...question,binding:'round-19',options:[],expiresAt:0}]);
  await ready();
  check(!await shell.locator('time').count(),'invented deadline');
  await input.fill('原样提交回答');
  await input.press('Enter');
  await page.waitForFunction(()=>window.fixtureQuestionResult?.[1]==='round-19');
  check(await page.evaluate(()=>window.fixtureQuestionResult[2]==='原样提交回答'),'free text submission changed');
  await shell.waitFor({state:'detached'});
  if(!pet)check(await editor.textContent()==='编辑区草稿','editor draft lost');
 }
 check(errors.length===0,errors.join('\n'));
 return 'PASS original names, IDs, draft retention, keyboard, held press, scroll, receipt bindings and dismiss on both surfaces';
}
