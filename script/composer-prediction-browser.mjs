// Run against script/input-menu-preview.mjs with an installed Playwright module.
import assert from 'node:assert/strict';
const {chromium,webkit}=await import(process.env.WORKER_PEER_PLAYWRIGHT_MODULE||'playwright');
for(const engine of [chromium,webkit]){
 const browser=await engine.launch();
 try{
  const context=await browser.newContext({viewport:{width:484,height:680}});
  const page=await context.newPage();
  page.setDefaultTimeout(6000);
  await context.addInitScript(()=>{
   const snapshot={revision:1,processEpoch:'fixture',phase:'completed',connection:'ready',canSend:true,items:[],approvals:[],references:[],reviews:[],lastReceipt:{id:'history',outcome:'accepted'}};
   let draft={revision:1,text:'',referenceIds:[]};
   window.deactivate=()=>window.dispatchEvent(new Event('blur'));
   window.activate=()=>window.dispatchEvent(new Event('focus'));
   window.switchSession=()=>{delete snapshot.predictionKey;snapshot.processEpoch='other';snapshot.revision++;};
   window.counts={sent:0,samples:0,cancels:0};
   const saved=JSON.parse(sessionStorage.getItem('fixture')||'null');
   if(saved){Object.assign(snapshot,saved.snapshot);window.counts=saved.counts;draft=saved.draft;}
   window.savePanel=()=>sessionStorage.setItem('fixture',JSON.stringify({snapshot,draft,counts:window.counts}));
   window.attach=attached=>{window.attached=attached;window.dispatchEvent(new CustomEvent('files-changed',{detail:''}));};
   const enabled=()=>localStorage.getItem('fixture.enabled')==='true';
   window.fixtureProfileMethods={
    CapturePreferences:()=>({enabled:false,includeBot:false}),
    FeatureCapabilities:()=>({capture:{available:true,enabled:false}}),
    PredictionsEnabled:enabled,
    SetPredictionsEnabled:value=>localStorage.setItem('fixture.enabled',String(value)),
    Draft:()=>draft, DraftFiles:()=>window.attached?[{id:'file',name:'example.txt',size:10}]:[],
    SaveDraft:d=>draft={...d,revision:d.revision+1},
    LocalChatSnapshot:()=>({changed:true,snapshot:structuredClone({...snapshot,predictionKey:enabled()?snapshot.predictionKey:undefined})}),
    Submit:({id,foreground})=>{
     snapshot.predictionKey=enabled()&&foreground&&!window.unsupported?id:undefined;
     if(window.hold){
      snapshot.phase='working';snapshot.currentTurn='active';snapshot.canSend=false;
      window.complete=()=>{snapshot.phase='completed';snapshot.currentTurn='';snapshot.canSend=true;snapshot.revision++;};
     }
     window.counts.sent++;
     snapshot.revision++;
     draft={revision:draft.revision+1,text:'',referenceIds:[]};
     return snapshot.lastReceipt={id,outcome:'accepted'};
    },
    ComposerPrediction:(_,id,live)=>{
     window.live=live;
     if(sessionStorage.getItem('cached')===id)return '继续写第二段。';
     window.counts.samples++;
     return new Promise(resolve=>{window.finishPrediction=()=>{sessionStorage.setItem('cached',id);resolve('继续写第二段。');};});
    },
    CancelComposerPrediction:(_,id)=>{
     if(sessionStorage.getItem('cached')===id)return '继续写第二段。';window.counts.cancels++;},
   };
  });
  const settings=await context.newPage();
  const url=new URL('/desktop-settings-preview.html?section=extras',process.argv[2]);
  await settings.setViewportSize({width:960,height:720});
  await settings.goto(url.href);
  const toggle=settings.locator('#predictions-enabled:enabled');
  await toggle.waitFor({timeout:8000});
  assert.equal(await toggle.isChecked(),false);
  const shot=async name=>{
   if(process.env.PREDICTION_SHOTS&&engine===chromium)
    await settings.screenshot({path:process.env.PREDICTION_SHOTS+'/'+name+'.png'});
  };
  await shot('off');
  await toggle.check();
  await toggle.waitFor();
  await settings.reload();
  await toggle.waitFor();
  assert.equal(await toggle.isChecked(),true);
  await shot('on');
  await settings.goto(url.href+'&lang=en');
  await toggle.waitFor();
  await shot('english');
  await page.bringToFront();
  await page.goto(process.argv[2]);
  const editor=page.locator('.composer-editor[contenteditable=true]'),preview=page.locator('.composer-prediction');
  const send=async n=>{
   await editor.fill('写第一段。');
   await editor.press('Enter');
   await page.waitForFunction(n=>window.counts.samples===n,n);
  };
  await editor.waitFor();
  assert.equal(await page.evaluate(()=>window.counts.samples),0);
  await send(1);
  assert.equal(await page.evaluate(()=>window.live),true);
  await editor.fill('草稿');
  await page.waitForFunction(()=>window.counts.cancels===1);
  await page.evaluate(()=>window.finishPrediction());
  assert.equal(await editor.textContent(),'草稿');
  await send(2);
  await page.evaluate(()=>window.finishPrediction());
  await preview.waitFor();
  assert.equal(await editor.textContent(),'');
  await settings.evaluate(()=>document.querySelector('#predictions-enabled').click());
  await preview.waitFor({state:'hidden'});
  await settings.evaluate(()=>document.querySelector('#predictions-enabled').click());
  await preview.waitFor();
  assert.equal(await page.evaluate(()=>window.counts.samples),2);
  await editor.dispatchEvent('compositionstart');
  await preview.waitFor({state:'hidden'});
  await editor.dispatchEvent('compositionend');
  await preview.waitFor();
  await editor.fill('草稿');
  await preview.waitFor({state:'hidden'});
  await editor.selectText();await editor.press('Backspace');
  await preview.waitFor();
  await page.evaluate(()=>window.deactivate());
  await preview.waitFor({state:'hidden'});
  await page.evaluate(()=>window.activate());
  await preview.waitFor();
  await page.evaluate(()=>window.attach(true));
  await preview.waitFor({state:'hidden'});
  await page.evaluate(()=>window.attach(false));
  await preview.waitFor();
  await page.evaluate(()=>window.savePanel());
  await page.reload();
  await editor.focus();
  await preview.waitFor();
  assert.equal(await page.evaluate(()=>window.counts.samples),2);
  await send(3);
  await page.evaluate(()=>window.finishPrediction());
  await preview.waitFor();
  await editor.press('Tab');
  assert.equal(await editor.textContent(),'继续写第二段。');
  await editor.press('End');
  await page.keyboard.insertText('再润色。');
  assert.equal(await editor.textContent(),'继续写第二段。再润色。');
  await editor.selectText();await editor.press('Backspace');
  await preview.waitFor();
  assert.deepEqual(await page.evaluate(()=>window.counts),{sent:3,samples:3,cancels:1});
  for(const [index,action] of ['deactivate','switchSession'].entries()){
   await send(index+4);
   await page.evaluate(action=>window[action](),action);
   await page.waitForFunction(n=>window.counts.cancels===n,index+2);
   await page.evaluate(()=>window.finishPrediction());
   assert.equal(await preview.count(),0);
   if(action==='deactivate')await page.evaluate(()=>window.activate());
  }
  await page.evaluate(()=>{window.unsupported=true;});
  await editor.fill('不支持采样的连接');
  await editor.press('Enter');
  await page.waitForFunction(()=>window.counts.sent===6);
  await editor.waitFor();
  assert.deepEqual(await page.evaluate(()=>window.counts),{sent:6,samples:5,cancels:3});
  // The turn completes behind a draft. A fresh panel can claim the
  // still-unspent foreground opportunity after clearing the draft.
  await page.evaluate(()=>{window.unsupported=false;window.hold=true;});
  await editor.fill('等我回来');
  await editor.press('Enter');
  await page.waitForFunction(()=>window.counts.sent===7);
  await editor.fill('新草稿');
  await page.evaluate(()=>{window.complete();});
  await page.waitForFunction(()=>window.fixtureProfileMethods.Draft().text==='新草稿');
  await page.evaluate(()=>window.savePanel());
  assert.equal(await page.evaluate(()=>window.counts.samples),5);
  await page.reload();
  await editor.focus();
  assert.equal(await editor.textContent(),'新草稿');
  assert.equal(await page.evaluate(()=>window.counts.samples),5);
  await editor.selectText();await editor.press('Backspace');
  await page.waitForFunction(()=>window.counts.samples===6);
  assert.equal(await page.evaluate(()=>window.live),false);
  await page.evaluate(()=>window.finishPrediction());
  await preview.waitFor();
  assert.equal(await page.evaluate(()=>window.counts.samples),6);
  // Same receipt, no native prediction key. The old text must disappear.
  await page.evaluate(()=>window.switchSession());
  await preview.waitFor({state:'hidden'});
  assert.equal(await page.evaluate(()=>window.counts.samples),6);
  console.log(engine.name(),'passed');
 }finally{await browser.close();}
}
