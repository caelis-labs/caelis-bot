// Playwright CLI run-code against cmd/web-fixture -chat-fusion. It operates
// the built native chat in Chromium, bridged to the production Go service.
async page => {
 const origin=new URL(page.url()).origin;
 const assert=(ok,message)=>{if(!ok)throw new Error(message)};
 const control=async body=>{
  const r=await page.request.post(origin+'/fixture/chat',{data:{Owner:'A',...body}});
  assert(r.ok(),'fixture '+JSON.stringify(body)+' returned '+r.status());
  return r.status()===204?undefined:r.json();
 };
 const state=()=>control({Action:'state'});
 const select=Owner=>control({Action:'select',Owner});
 const row=text=>page.locator('[data-message-id]').filter({hasText:text});
 const editor=()=>page.locator('.composer-editor');
 const item=(Owner,ID,Text,Status='completed',Kind='assistant')=>control({Action:'item',Owner,Item:{ID,Kind,Status,Text,TurnKey:'shared-turn'}});
 const open=async()=>{await page.goto(origin+'/?surface=history&lang=zh-CN');await editor().waitFor();};
 const settle=async text=>{await row(text).waitFor();return row(text).getAttribute('data-message-id');};
 const poll=async check=>{
  const deadline=Date.now()+10000;
  for(;;){if(await check())return;if(Date.now()>deadline)throw Error('fixture condition timed out');await new Promise(r=>setTimeout(r,30));}
 };
 const startQuote=async (source,reply)=>{
  const message=row(source).locator('.message');
  await message.scrollIntoViewIfNeeded();
  await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  await message.click({button:'right'});
  await page.getByRole('menuitem',{name:/引用|^Quote$/}).click({timeout:5000});
  await editor().fill(reply);
  await page.locator('button.send').click();
 };
 const quote=async (source,reply)=>{
  await startQuote(source,reply);
  await row(reply).waitFor();
  await poll(async()=> (await state()).items.some(i=>i.text===reply&&i.status!=='sending'));
 };
 const sourceA='A original <ref>\n\n<a2ui>\n$/answer = "local"\nroot = Form(child=field,title="A unique form")\nfield = TextField("Fixture value",$/answer)\n</a2ui>';
 const sourceB='B original <ref>';
 const expectedRows=async()=>page.locator('[data-message-id]').evaluateAll(nodes=>nodes.map(n=>n.getAttribute('data-message-id')));
 const phase=new URL(page.url()).searchParams.get('verify')??'run';
 await open();
 if(phase==='restored-action'){
  await row('A original').waitFor();
  await quote('A original','Quote after restart');
  const saved=await state();
  assert(saved.active==='B'&&saved.received.A.length===2&&saved.received.B.length===2,'reopened source used current route or replayed');
  assert(saved.received.A[1].Fence==='fixture-session-A'&&saved.received.A[1].ModelText.includes('A original &lt;ref&gt;'),'SQLite restart lost the original Session or quote');
  return {restoredAction:true,order:await expectedRows(),...saved};
 }
 if(phase==='restart'){
  await row('A original').waitFor();
  await row('Selected B ordinary').waitFor();
  const saved=await state();
  assert(saved.active==='B','restart lost selected route');
  assert(saved.received.A.length===1&&saved.received.B.length===2,'restart replayed a delivery');
  assert(await row('A original').locator('.chat-a2ui-submit').count()===0,'settled form reopened');
  assert((await row('Quote to B').locator('.sent-quote').innerText()).includes('B original <ref>'),'quote changed on restart');
  return {restart:true,order:await expectedRows(),...saved};
 }
 await item('A','same-local','A original','inProgress');
 const a=await settle('A original');
 await select('B');
 await item('B','same-local','B original','inProgress');
 const b=await settle('B original');
 assert(a!==b,'local IDs collided');
 await item('B','same-local',sourceB);
 await item('A','same-local',sourceA);
 await page.getByText('A unique form',{exact:true}).waitFor();
 await item('A','same-local','A original','inProgress');
 assert((await expectedRows()).slice(0,2).join(',')===[a,b].join(','),'completion changed first-seen order');
 const field=page.getByRole('textbox',{name:'Fixture value'});
 await field.fill('edited without dispatch');
 assert((await state()).received.A.length===0&&(await state()).received.B.length===0,'local edit sent to a Runtime');
 await control({Action:'block',Owner:'A'});
 const submit=row('A original').locator('.chat-a2ui-submit');
 await submit.click();
 await poll(async()=> (await state()).received.A.length===1);
 assert(await submit.isDisabled(),'in-flight card can submit again');
 await select('A');
 assert((await state()).active==='A'&&await submit.isDisabled(),'switch waited for the original native receipt');
 await control({Action:'release',Owner:'A'});
 await poll(async()=> (await state()).items.some(i=>i.text.includes('edited without dispatch')&&i.kind==='user'));
 const afterCard=await state();
 assert(afterCard.active==='A'&&afterCard.received.B.length===0&&afterCard.received.A[0].Fence==='fixture-session-A','card lost original owner while switching');
 await quote('B original','Quote to B');
 const afterQuote=await state();
 assert(afterQuote.active==='A'&&afterQuote.received.B.length===1&&afterQuote.received.A.length===1,'quote changed active route or duplicated');
 assert(afterQuote.received.B[0].ModelText==='<reference>\nB original &lt;ref&gt;\n</reference>\n\nQuote to B',
  'quote lost or changed native context: '+JSON.stringify(afterQuote.received.B[0]));
 await select('B');
 await editor().fill('Selected B ordinary');
 await page.locator('button.send').click();
 await poll(async()=> (await state()).received.B.length===2);
 assert((await state()).received.B[1].Fence==='','ordinary send bound to old owner');
 await item('A','deleted-source','Unavailable original\n\n<a2ui>\n$/answer = "local"\nroot = Form(child=field,title="Unavailable form")\nfield = TextField("Value unavailable",$/answer)\n</a2ui>');
 await control({Action:'ready',Owner:'A',Ready:false});
 await row('Unavailable original').locator('.chat-a2ui-submit').click();
 await row('Unavailable original').getByText(/答案未发送|answers weren.t sent/).waitFor();
 assert((await state()).received.A.length===1&&(await state()).received.B.length===2,'unavailable action fell back');
 await startQuote('Unavailable original','Preserve unavailable quote draft');
 await page.getByText(/原会话暂不可用|original conversation is unavailable/).waitFor();
 assert((await editor().innerText()).includes('Preserve unavailable quote draft'),'unavailable quote lost its draft');
 assert((await state()).received.A.length===1&&(await state()).received.B.length===2,'unavailable quote fell back');

 const before=await expectedRows();
 await open();
 await row('Unavailable original').waitFor();
 assert((await expectedRows()).join(',')===before.join(','),'reopen reordered or duplicated messages');
 assert(await row('A original').locator('.chat-a2ui-submit').count()===0,'settled form is submittable');
 return {a,b,order:before,...await state()};
}
