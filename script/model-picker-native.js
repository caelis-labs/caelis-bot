// Loaded only by the native settings preview with the synthetic transport.
window.runModelPickerFixture=async(stage,onboarding)=>{
 const model=name=>[...document.querySelectorAll('.model-picker-rows button')].find(item=>item.textContent===name);
 const dialog=()=>document.querySelector('.runtime-model-picker');
 const summaries=()=>[...document.querySelectorAll('.runtime-model-summary')];
 const button=(scope,text)=>[...scope.querySelectorAll('button')].find(item=>item.textContent===text);
 const tier=(scope,value)=>scope.querySelector('.model-speed-segments input[value="'+value+'"]');
 const check=(ok,message)=>{if(!ok)throw Error(message)};
 const settle=()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
 const wait=async predicate=>{
  const deadline=performance.now()+5000;
  for(let item;(item=predicate())||performance.now()<deadline;){
   if(item)return item;
   await settle();
  }
  throw Error('model picker fixture did not reach the requested state');
 };
 const open=async(index=0)=>{
  (await wait(()=>summaries()[index]&&!summaries()[index].disabled&&summaries()[index])).click();
  return wait(()=>dialog()?.open&&dialog());
 };
 if(new URLSearchParams(location.search).has('gateway')){
  const providers=()=>document.querySelector('.onboarding-provider-list button');
  if(stage==='capture'){
   (await wait(()=>document.querySelector('.onboarding-route-primary'))).click();
   (await wait(providers)).click();
   await wait(()=>model('Fixture Model 1')?.getAttribute('aria-pressed')==='true'&&document.querySelector('.runtime-effort-control'));
   await settle();
  }
  const bounds=selector=>document.querySelector(selector).getBoundingClientRect();
  const back=bounds('.setup-back'),title=bounds('.provider-brand-title');
  const panel=bounds('.provider-config-group'),list=bounds('.model-picker-list'),parameters=bounds('.model-parameters');
  const page=document.querySelector('.setup-page');
  const geometry={left:panel.left,right:innerWidth-panel.right,backGap:title.top-back.bottom,
   parameterGap:parameters.top-list.bottom,overflow:page.scrollWidth-page.clientWidth,
   footerBottom:bounds('.provider-config-footer').bottom};
  if(stage==='capture')return geometry;
  check(geometry.left>=16&&Math.abs(geometry.left-geometry.right)<=1&&Math.abs(back.left-title.left)<=1&&
   geometry.backGap>=8&&geometry.parameterGap>=8&&geometry.overflow===0&&geometry.footerBottom<=innerHeight,
   'provider layout: '+JSON.stringify(geometry));
  model('Fixture Model 2').click();
  await wait(()=>model('Fixture Model 2').getAttribute('aria-pressed')==='true');
  document.querySelector('.setup-back').click();
  await wait(providers);
  check(!window.fixtureCalls.includes('StartRuntimeConnection'),'browsing started a connection');
  document.querySelector('.setup-back').click();
  window.fixtureRuntimeFailure='codex';
  (await wait(()=>[...document.querySelectorAll('.onboarding-routes button')].find(item=>item.textContent.includes('Codex')))).click();
  await wait(()=>document.querySelector('.runtime-onboarding [role=status] button'));
  check(document.querySelector('.runtime-onboarding h1')?.textContent.includes('Codex')&&!document.body.innerText.includes('Synthetic preparation failure'),
   'preparation failure needs a safe, named retry surface');
  document.querySelector('.setup-back').click();
  await wait(()=>document.querySelector('.onboarding-routes'));
  check(!document.querySelector('.runtime-welcome .operation-error'),'preparation failure followed Back');
  return {returned:true,preparationErrorCleared:true};
 }
 if(stage==='capture'){
  let scope;
  const scrollSamples=[];
  if(onboarding){
   (await wait(()=>[...document.querySelectorAll('.onboarding-routes button')].find(item=>item.textContent.includes('Codex')))).click();
   scope=await wait(()=>document.querySelector('.runtime-onboarding'));
  }else{
   scope=await open();
  }
  const selected=await wait(()=>model('Additional codex'));
  if(!onboarding){
   check(document.activeElement===scope.querySelector('[role=tab][aria-selected=true]'),'initial focus did not enter the active provider tab');
   const summary=summaries()[0];
   const title=summary.querySelector('strong').getBoundingClientRect();
   const detail=summary.querySelector('small').getBoundingClientRect();
   check(summary.querySelector('.model-picker-source-icon')&&summary.getAttribute('aria-label')?.includes('Codex'),
    'model source missing from summary or accessible name');
   check(title.width>0&&detail.width>0&&title.right<=detail.left&&title.top<detail.bottom&&detail.top<title.bottom,
    'model name and effort do not share one line');
   const rows=scope.querySelector('.model-picker-rows');
   const thumb=await wait(()=>scope.querySelector('.model-picker-thumb'));
   check(rows.scrollHeight>rows.clientHeight&&thumb.getBoundingClientRect().height>0,'overflow thumb missing');
   // Check the rendered thumb in the native scroll event, before a later paint
   // could hide a stale frame. The dialog may still be scaling into view.
   const sampleScroll=()=>{
    const track=thumb.parentElement.getBoundingClientRect(),box=thumb.getBoundingClientRect();
    const top=rows.scrollTop,max=rows.scrollHeight-rows.clientHeight;
    scrollSamples.push({top,max,offset:box.top-track.top,expected:(track.height-box.height)*top/max});
   };
   const checkScroll=count=>{
    const sample=scrollSamples.at(-1);
    check(scrollSamples.length===count&&sample.top===rows.scrollTop&&Math.abs(sample.offset-sample.expected)<=0.5,
     'native scroll and thumb diverged: '+JSON.stringify(scrollSamples));
   };
   rows.addEventListener('scroll',sampleScroll,{once:true});
   rows.scrollTop=rows.scrollHeight;
   await settle();
   check(parseFloat(thumb.style.top)>0&&rows.scrollTop===rows.scrollHeight-rows.clientHeight,'thumb did not follow native scroll position');
   checkScroll(1);
   const last=model('Custom Speed Fixture');
   last.focus();
   rows.addEventListener('scroll',sampleScroll,{once:true});
   last.dispatchEvent(new KeyboardEvent('keydown',{key:'Home',bubbles:true,cancelable:true}));
   await settle();
   const bounds=rows.getBoundingClientRect(),first=model('Saved Model').getBoundingClientRect();
   check(document.activeElement===model('Saved Model')&&first.top>=bounds.top-0.5&&first.bottom<=bounds.bottom+0.5,
    'Home focus='+document.activeElement?.textContent+' scrollTop='+rows.scrollTop);
   checkScroll(2);
  }
  document.activeElement?.blur();
  selected.click();
  await settle();
  tier(scope,'priority').click();
  await settle();
  check(window.fixtureSelections.length===0,'draft changed preferences');
  check(model('Additional codex').getAttribute('aria-pressed')==='true','model did not enter draft');
  check(tier(scope,'priority').checked,'speed did not enter draft');
  const rect=scope.getBoundingClientRect();
  check(document.documentElement.scrollWidth<=innerWidth&&rect.left>=0&&rect.right<=innerWidth+1,'picker overflowed the window');
  if(!onboarding){
   check(scope.querySelector('.runtime-dialog-heading .visually-hidden'),'dialog title took a visible row');
   check(scope.querySelectorAll('.model-picker-source-icon').length===3,'provider icons did not render');
   for(const label of scope.querySelectorAll('[role=tab] > span:last-child')){
    const text=document.createRange();
    text.selectNodeContents(label);
    check(text.getBoundingClientRect().width<=label.getBoundingClientRect().width,'provider name clipped: '+label.textContent);
   }
  }
  return {scrollSamples,width:innerWidth,theme:document.documentElement.dataset.mode,selected:model('Additional codex').textContent,
   speed:tier(scope,'priority').getAttribute('aria-label'),overflowRail:!!scope.querySelector('.model-picker-thumb')};
 }
 if(onboarding){
  button(document.querySelector('.runtime-onboarding'),'确认').click();
  await wait(()=>window.fixtureCalls.includes('ActivateRuntime'));
  check(window.fixtureSelections.length===1&&window.fixtureSelections[0].parameters.serviceTier==='priority','onboarding did not save the draft once');
  return {onboarding:window.fixtureSelections[0].parameters};
 }

 button(dialog(),'取消').click();
 await wait(()=>!dialog());
 let scope=await open();
 await wait(()=>model('Saved Model')?.getAttribute('aria-pressed')==='true');
 check(tier(scope,'default').checked&&window.fixtureSelections.length===0,'cancel failed to restore the saved choice');
 const codex=scope.querySelector('[role=tab][aria-selected=true]');
 codex.focus();
 codex.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight',bubbles:true,cancelable:true}));
 check(document.activeElement.textContent==='Antigravity'&&codex.getAttribute('aria-selected')==='true','provider focus switched the draft');
 document.activeElement.click();
 await wait(()=>model('Gemini Fixture'));
 check(!scope.querySelector('.runtime-speed-row'),'provider with one speed rendered a speed switch');
 codex.click();
 (await wait(()=>model('Additional codex'))).click();
 await settle();
 tier(scope,'priority').click();
 await settle();
 button(scope,'确认').click();
 await wait(()=>!dialog());
 await wait(()=>summaries()[0].textContent.includes('Additional codex'));
 scope=await open();
 await wait(()=>model('Additional codex')?.getAttribute('aria-pressed')==='true');
 check(tier(scope,'priority').checked,'saved speed did not read back');
 button(scope,'取消').click();
 await wait(()=>!dialog());

 scope=await open(1);
 scope.querySelector('[role=tab][aria-selected=true]').click();
 (await wait(()=>model('Additional codex'))).click();
 await settle();
 tier(scope,'ultrafast').click();
 await settle();
 button(scope,'确认').click();
 await wait(()=>!dialog());
 scope=await open(1);
 await wait(()=>model('Additional codex')?.getAttribute('aria-pressed')==='true');
 check(tier(scope,'ultrafast').checked,'Worker speed did not read back');
 const [chat,worker]=window.fixtureSelections;
 check(window.fixtureSelections.length===2&&chat[0]==='conversation'&&worker[0]==='work','confirmation did not save both choices once');
 return {chat,worker,probes:window.fixtureCatalogProbes};
};
