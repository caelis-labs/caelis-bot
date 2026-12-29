import {build} from 'vite';
import {readFileSync,writeFileSync,mkdirSync} from 'node:fs';
import assert from 'node:assert/strict';
// Isolated browser checks with actual GLBs, the web CSP and an in-memory bridge.
const {chromium,webkit}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const [mode,dest,engine='chrome',variant='star-witch']=process.argv.slice(2);
const titles={'star-witch':'星空小魔女','berry-winter':'莓果冬日','sakura-tea':'樱粉茶会'};
assert.ok(Object.hasOwn(titles,variant));
const modelFile='caelis-'+variant+'-v2.glb',title=titles[variant];
const measured=mode==='idle'||mode==='realtime'||mode==='realtime-quiet';
const deterministic=['clock','settings','rest','quiet','stale','cold','corrupt','failure','cycles','masks','masks-quiet'];
const travel=mode==='travel'&&engine==='chrome';
if((!measured&&!travel&&!deterministic.includes(mode))||!dest||!['chrome','webkit'].includes(engine))
 throw Error('Pass a case, output folder and chrome or webkit. See art/caelis/star-witch/README.md.');
mkdirSync(dest,{recursive:true});
const bundle=await build({configFile:false,publicDir:false,logLevel:'error',define:{'process.env.NODE_ENV':'"production"'},oxc:{jsx:{runtime:'automatic'}},build:{
 write:false,lib:{entry:'script/night-rest-fixture.jsx',name:'BotFixture',formats:['iife']},
}});
const script=bundle[0].output.find(f=>f.isEntry).code,css=bundle[0].output.find(f=>f.fileName.endsWith('.css')).source;
const shell=process.env.BOT_HEADLESS_SHELL;
const chromiumOptions=shell?{
 executablePath:shell,args:['--use-mock-keychain','--password-store=basic','--disable-background-networking',
  ...(process.platform==='darwin'?['--use-gl=angle','--use-angle=metal']:[])],
}:{channel:process.env.CHROME_CHANNEL};
const browser=engine==='chrome'?await chromium.launch({...chromiumOptions,headless:true}):await webkit.launch({headless:true});
// Exercise actual requestAnimationFrame and timers without setting the host clock.
const delta=23-new Date().getUTCHours();
const zone=delta===0?'UTC':delta<=12?'Etc/GMT-'+delta:'Etc/GMT+'+(24-delta);
const page=await browser.newPage({viewport:mode==='settings'?{width:660,height:808}:{width:180,height:240},deviceScaleFactor:2,timezoneId:travel?undefined:measured?zone:'Asia/Shanghai',reducedMotion:mode.endsWith('quiet')?'reduce':'no-preference'});
const csp='default-src \'self\'; script-src \'self\'; style-src \'self\' \'unsafe-inline\'; img-src \'self\' http: https: data: blob:; font-src \'self\'; connect-src \'self\'; frame-ancestors \'none\'; object-src \'none\'; base-uri \'self\'';
const errors=[],events=[],requests=[];
const day='builtin:caelis',night=day+'/'+variant;
const witch=day+'/star-witch',berry=day+'/berry-winter',tea=day+'/sakura-tea';
const choose=(key,revision)=>page.evaluate(([key,r])=>{
 window.choose(key,r);
 // Run modelQueue's 80 ms selection timer without sampling another
 // animation frame. The swap checks compare the same composed pose.
 window.step(80,1,false);
},[key,revision]);
const forward=(ms,count=1)=>page.evaluate(([ms,count])=>window.step(ms,count),[ms,count]);
const wall=(hour,minute=0,event='focus')=>page.evaluate(args=>window.wall(...args),[hour,minute,event]);
const emit=(name,detail)=>page.evaluate(args=>window.send(...args),[name,detail]);
const stats=async label=>{
 const value=await page.evaluate(()=>{const {mask,...data}=window.info;return {...data,maskBytes:mask?atob(mask).length:0};});
 if(label){
  console.log(label,value.active,value.depth,value.frames,value.readbacks,value.errors,value.next);
  events.push({label,...value});
 }
 return value;
};
async function until(predicate,value){
 const deadline=performance.now()+15000;
 while(!await page.evaluate(predicate,value)){
  if(performance.now()>=deadline)throw Error('Signal missing: '+(value??predicate.toString()));
  await new Promise(resolve=>setTimeout(resolve,25));
 }
}
const see=key=>until(key=>window.info?.active===key&&window.info.masks>0,key);
async function shot(name){
 await page.screenshot({path:dest+'/'+name+'.png',omitBackground:true,timeout:14000});
}
async function checkDreamMarker(){
 // The fixture mounts just the actor. Use Pet's label during explicit dreaming.
 // Its line box can extend into the hair, so compare the painted glyphs.
 await emit('pet-activity','dreaming');await forward(50,20);
 assert.equal((await stats('dreaming')).activity,'dreaming');
 const marker=await page.evaluate(()=>{
  const label=document.createElement('span');
  label.className='pet-dream';label.textContent='zzz';
  label.style.cssText='animation-play-state:paused;text-shadow:none';
  document.body.append(label);
  document.querySelector('#pet').style.visibility='hidden';
  const r=label.getBoundingClientRect();
  return {pointer:getComputedStyle(label).pointerEvents,inside:r.left>=0&&r.top>=0&&r.right<=innerWidth&&r.bottom<=innerHeight};
 });
 const glyphs=await page.screenshot({omitBackground:true});
 const {ink,covered,overlap}=await page.evaluate(async png=>{
  document.querySelector('.pet-dream').remove();
  const pet=document.querySelector('#pet');pet.style.visibility='';
  const image=new Image();image.src='data:image/png;base64,'+png;await image.decode();
  const canvas=document.createElement('canvas'),w=canvas.width=pet.width,h=canvas.height=pet.height;
  const ctx=canvas.getContext('2d',{willReadFrequently:true});
  const pixels=source=>{
   ctx.clearRect(0,0,w,h);ctx.drawImage(source,0,0,w,h);
   return ctx.getImageData(0,0,w,h).data;
  };
  const text=pixels(image),model=pixels(pet);
  let ink=0,covered=0,overlap=0;
  for(let i=3;i<text.length;i+=4){
   if(model[i]>=64)covered++;
   if(text[i]>=64){ink++;if(model[i]>=64)overlap++;}
  }
  return {ink,covered,overlap};
 },glyphs.toString('base64'));
 assert.deepEqual(marker,{pointer:'none',inside:true});
 assert.ok(ink>0&&covered>0,'both the marker and actor must be painted');
 assert.equal(overlap,0,'zzz must stay clear of the hat and hair');
}
const hold=Promise.withResolvers();
let delay=false,fail=false,corrupt=false;
const latest=()=>requests.filter(r=>r.endsWith(modelFile)).length;
const eventLog=[];
page.on('console',m=>{if(['error','warning'].includes(m.type())&&!m.text().includes('ReadPixels')){console.log(m.type(),m.text().slice(0,160));eventLog.push(m.text().slice(0,160));}});
page.on('pageerror',err=>{errors.push(err.message);console.log('error',err.message.slice(0,150));});
await page.route('**/*',async route=>{
 const url=new URL(route.request().url()),path=url.pathname;
 if(url.origin!=='https://fixture.invalid')return route.abort();
 if(url.protocol==='blob:')return route.continue();
 requests.push(path);
 if(path==='/')return route.fulfill({headers:{'Content-Security-Policy':csp},contentType:'text/html',body:'<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><link rel="stylesheet" href="/styles.css"></head><body style="background:transparent;margin:0"><div id="settings" class="settings-window" style="display:'+(mode==='settings'?'block':'none')+';width:660px;height:808px;background:var(--caelis-content);padding:24px 32px"><\/div><canvas width="180" height="240" style="width:180px;height:240px;display:'+(mode==='settings'?'none':'block')+'" id="pet"></canvas><script src="/script.js"></script></body></html>'});
 if(path==='/wails/runtime.js'&&mode==='settings')return route.fulfill({body:'export const Call={ByName:window.fixtureCall};',contentType:'application/javascript'});
 if(path==='/script.js')return route.fulfill({body:script,contentType:'application/javascript; charset=utf-8'});
 if(path==='/styles.css')return route.fulfill({body:css,contentType:'text/css'});
 if(!/^\/(?:models|portraits|icons)\/[a-z0-9._/-]+$/.test(path)||path.includes('..'))return route.abort();
 const body=readFileSync('frontend/public'+path);
 if(path.endsWith(modelFile)){
  if(delay)await hold.promise;
  if(fail)return route.fulfill({status:503,body:'fixture'});
  if(corrupt){
   const at=body.indexOf(Buffer.from('89504e470d0a1a0a','hex'));
   if(at<0)throw Error('No PNG to mark corrupt');body.writeUInt8(0,at);
  }
 }
 return route.fulfill({body,contentType:path.endsWith('glb')?'model/gltf-binary':path.endsWith('png')?'image/png':'image/webp'});
});
try{
 const starting=measured||['quiet','rest','masks','masks-quiet','cold'].includes(mode)?night:day;
 const session=travel?await page.context().newCDPSession(page):null;
 if(session)await session.send('Emulation.setTimezoneOverride',{timezoneId:'Asia/Shanghai'});
 if(mode==='cold')fail=true;
 await page.goto('https://fixture.invalid/?key='+encodeURIComponent(starting)+(measured?'&measured':mode==='settings'?'&settings=1&hour=21':['quiet','cold','rest','masks','masks-quiet'].includes(mode)?'&hour=23':''));
 if(mode==='idle'){
  await see(night);
  // Poll outside rAF. An extra animation callback can change compositor cadence.
  await page.waitForFunction(()=>window.timing.length&&window.timing.at(-1).at-window.timing[0].at>=18000,
   null,{polling:100,timeout:40000});
  const samples=await page.evaluate(()=>window.timing);
  writeFileSync(dest+'/timing.json',JSON.stringify(samples));
  const gaps=samples.slice(1).map((row,i)=>row.at-samples[i].at);
  const wraps=samples.slice(1).filter((row,i)=>row.phase<samples[i].phase).length;
  const p95=values=>values.sort((a,b)=>a-b)[Math.floor(.95*values.length)];
  console.log({frames:samples.length,wraps,gapP95:p95(gaps),callbackP95:p95(samples.map(row=>row.cost))});
  assert.ok(gaps.every(gap=>gap>0)&&wraps>=3);
  assert.equal((await stats()).errors,0);
  await shot('idle');await page.evaluate(()=>window.retire());
 }else if(measured){
  await see(night);
  await page.waitForFunction(()=>window.info.depth===1,null,{polling:500,timeout:235000});
  await shot('settled');
  const before=await stats('settled');
  // A defined measurement period after the sleep signal. Do not count
  // transition frames, or treat a timeout as evidence of reaching sleep.
  const timing=await page.evaluate(async()=>{
   const start=performance.now();
   await new Promise(resolve=>setTimeout(resolve,12000));
   return {start,end:performance.now(),samples:window.timing};
  });
  const after=await stats('12s asleep');
  const {samples,start,end}=timing;
  const onset=samples.find(r=>r.depth>0).at-samples[0].at;
  const settled=samples.find(r=>r.depth===1).at-samples[0].at;
  function metric(t0,t1){
   const list=samples.filter(row=>row.at>=t0&&row.at<t1);
   const costs=list.map(row=>row.cost).sort((a,b)=>a-b);
   const seconds=(t1-t0)/1000;
   return {seconds,frames:list.length,fps:list.length/seconds,msPerSecond:costs.reduce((n,v)=>n+v,0)/seconds,
    p95ms:costs[Math.floor(.95*costs.length)],reads:list.length?list.at(-1).reads-list[0].reads:0};
  }
  const active=metric(samples[0].at+5000,samples[0].at+175000),sleep=metric(start,end);
  const result={zone,active,sleep,onset,settled,readbacks:after.readbacks-before.readbacks,uploads:after.masks-before.masks};
  console.log(JSON.stringify(result));
  writeFileSync(dest+'/timing.json',JSON.stringify(result,null,2));
  assert.ok(settled>=195000&&settled<197000);
  assert.ok(active.frames>0&&sleep.fps<active.fps);
  if(mode.endsWith('quiet')){
   assert.equal(sleep.frames,0);assert.equal(result.readbacks,0);
  }else{
   assert.ok(onset>=180000&&onset<182000);
   assert.ok(sleep.frames>0&&sleep.fps<11);
   assert.ok(sleep.reads>0&&sleep.reads/sleep.seconds<=1000/180);
  }
  await emit('pet-activity','working');
  await page.waitForFunction(()=>window.info.depth===0&&window.info.activity==='working',null,{timeout:2000});
  await stats('work resumes');await page.evaluate(()=>window.retire());
 }else if(mode==='settings'){
  const selected=page.locator('.wardrobe-items button[aria-pressed=true] span');
  const button=name=>page.getByRole('button',{name,exact:true});
  const select=async name=>{
   await button(name).click();
   await button('确认').click();
   await page.locator('.wardrobe-actions .primary:disabled').waitFor();
  };
  await page.waitForFunction(()=>window.info.calls.includes('ContentState'));
  assert.equal(await page.locator('.wardrobe-items button').count(),0);
  await page.evaluate(()=>window.releaseOptions());
  await selected.waitFor();
  assert.equal((await selected.textContent()).trim(),'鼠尾草裙');
  assert.deepEqual(await page.locator('.wardrobe-items span').allTextContents(),['鼠尾草裙','星空小魔女','莓果冬日','樱粉茶会','鲸鱼娘']);
  const canvas=page.locator('.character-preview canvas');
  await canvas.waitFor();
  const original=await canvas.elementHandle();
  const loading=page.waitForRequest('**/'+modelFile);
  delay=true;
  const switched=select(title);
  await loading;
  assert.ok(await original.evaluate(el=>el.isConnected),'Retain the last complete preview');
  delay=false;hold.resolve();await switched;
  assert.equal(await original.evaluate(el=>el.isConnected),false);
  assert.equal(await canvas.count(),1);
  assert.equal((await selected.textContent()).trim(),title);
  await page.locator('.portrait-avatar img[src*="'+variant+'"]').waitFor();
  await shot('settings-night');
  for(const [id,name] of Object.entries(titles)){
   if(id===variant)continue;
   await select(name);
   assert.equal((await selected.textContent()).trim(),name);
   await page.locator('.portrait-avatar img[src*="'+id+'"]').waitFor();
   assert.equal(await canvas.count(),1);
   await shot('settings-'+id);
  }
  assert.equal(await page.locator('.size-control').count(),0);
  await page.evaluate(()=>{window.loseReply=true;});
  await select('鼠尾草裙');
  await selected.filter({hasText:/^鼠尾草裙$/}).waitFor({timeout:4000});
  assert.equal(await page.locator('.operation-error').count(),0);
  assert.equal(await page.getByText(/日夜自动换装|晚上 8 点|Caelis ·/).count(),0);
  await shot('settings-menu');
  await page.locator('.portrait-avatar img[src*="sage"]').waitFor();
  assert.equal((await stats('settings')).calls.filter(x=>x==='SelectAppearance').length,4);
  const sage=await canvas.elementHandle(),baseline=latest();
  fail=true;await button(title).click();
  await page.getByText(/仍显示上一次的预览/).waitFor({timeout:12000});
  assert.equal(latest()-baseline,3);
  assert.ok(await sage.evaluate(el=>el.isConnected&&el.clientHeight>0));
  assert.equal(await canvas.count(),1);
  await shot('settings-unavailable');
  fail=false;
  assert.ok(await button('确认').isDisabled());
  await button('取消').click();await select(title);
  assert.equal(await sage.evaluate(el=>el.isConnected),false);
  assert.equal(await canvas.count(),1);
  assert.equal((await stats('settings restored')).calls.filter(x=>x==='SelectAppearance').length,5);
 }else{
  const expected=['quiet','rest','masks','masks-quiet'].includes(mode)?night:day;
  await see(expected);const initial=await stats('initial');
  assert.equal(initial.maskBytes,5400);
  if(mode!=='cold')await forward(34,2);await shot('initial');
  if(session){
   // The epoch stays fixed. Crossing time zones must never change the chosen outfit.
   const stamp=await page.evaluate(()=>Date.now());
   for(const [timezoneId,hour,event] of [
    ['Pacific/Auckland',0,'pet-visibility'],
    ['America/New_York',6,'focus'],
    ['Pacific/Honolulu',1,'pageshow'],
   ]){
    await session.send('Emulation.setTimezoneOverride',{timezoneId});
    const clock=await page.evaluate(()=>[Date.now(),new Date().getHours(),new Intl.DateTimeFormat().resolvedOptions().timeZone]);
    assert.deepEqual(clock,[stamp,hour,timezoneId]);
    await emit(event,true);
    const snapshot=await stats(timezoneId);
    assert.equal(snapshot.active,day);
    assert.equal(snapshot.revision,initial.revision);assert.equal(snapshot.presentation,day);
   }
   await session.send('Emulation.setTimezoneOverride',{timezoneId:'Europe/Paris'});
   await forward(1000,2);
   const result=await stats('Paris at minute boundary');
   assert.deepEqual(result.changes,[day]);
   await session.detach();
  }else if(mode==='clock'){
   await forward(1000,2);
   assert.equal((await stats('20:00 stays day')).active,day);
   await wall(23,59,'pageshow');await forward(1000,60);
   assert.equal((await stats('midnight stays day')).active,day);
   await choose(night);await see(night);await forward(34,2);await shot('night');
   assert.equal(requests.filter(x=>x.endsWith('plane.glb')).length,1);
   await wall(6,0,'pageshow');await forward(1000,2);
   assert.equal((await stats('dawn stays night')).active,night);
   await wall(12,0,'focus');await forward(1000,2);
   assert.equal((await stats('noon stays night')).active,night);
   await choose(day,1);await forward(1000,2);
   assert.equal((await stats('manual and stale revision')).active,night);
   // Freeze the working pose across all four draws. A full actor reload
   // or an extra animation tick would invalidate the comparison.
   await emit('pet-activity','working');await forward(1000/30,136);
   const working=await stats('before work swaps');
   for(const [key,name] of [[day,'sage'],[witch,'witch'],[tea,'tea'],[berry,'berry']]){
    await choose(key);await see(key);
    const live=await stats(name+' working');
    assert.equal(live.activity,'working');
    assert.equal(live.presentation,key);
    assert.equal(live.attachments,1);
    assert.equal(live.frames,working.frames);
    await shot(name+'-working');
   }
   await forward(34,2);
   assert.equal((await stats('mid-work swap')).activity,'working');
   await wall(23,59,'pageshow');await forward(1000,60);
   assert.equal((await stats('midnight stays berry')).active,berry);
   await emit('pet-activity','idle');await forward(34,45);await shot('berry');
   await choose(day);await see(day);
   assert.equal((await stats('manual day')).active,day);
   assert.equal(requests.filter(x=>x.endsWith('plane.glb')).length,1);
  }else if(mode==='cycles'){
   const counts={};
   for(let i=0;i<12;i++){
    for(const key of [witch,berry,tea,day]){
     await choose(key);await see(key);await forward(34,3);
     const {Texture,Buffer}=await stats('cycle '+i);
     assert.ok(Texture>0&&Buffer>0);
     counts[key]??={Texture,Buffer};
     assert.deepEqual({Texture,Buffer},counts[key],key+' resource count');
    }
   }
   assert.equal(requests.filter(x=>x.endsWith('plane.glb')).length,1);
  }else if(mode==='stale'){
   delay=true;
   const load=page.waitForRequest('**/'+modelFile);
   await choose(night);await load;await forward(40,3);await shot('delayed');
   assert.equal((await stats('held')).active,day);
   await choose(day);delay=false;
   const done=page.waitForEvent('requestfinished',r=>r.url().endsWith(modelFile));
   hold.resolve();await done;
   await until(()=>window.info.settled===1);
   await forward(40,7);
   assert.deepEqual((await stats('superseded')).changes,[day]);
   await choose(night);await see(night);
   assert.deepEqual((await stats('late parse')).changes,[day,night]);
  }else if(mode==='failure'||mode==='corrupt'||mode==='cold'){
   fail=mode!=='corrupt';corrupt=mode==='corrupt';
   if(mode!=='cold')await choose(night);
   for(const ms of [800,3200]){
    await until(ms=>{window.step(0);return window.info.next.includes(ms);},ms);
    assert.equal((await stats('held until '+ms)).active,day);
    await forward(ms);
   }
   await until(()=>window.info.settled===3);
   await forward(1000,8);
   assert.equal(latest(),3);
   assert.equal((await stats('retries exhausted')).active,day);
   fail=corrupt=false;
   await choose(day);await see(day);await choose(night);await see(night);
   assert.equal(latest(),4);
   assert.deepEqual((await stats('manual recovery')).changes,[day,night]);
  }else if(mode.startsWith('masks')){
   const quiet=mode.endsWith('quiet');
   await wall(23,10);
   await emit('pet-activity','idle');
   await forward(1000,194);
   // Enter the quiet pose only 50 ms after an awake mask. A skipped
   // transition could leave the entire night using the previous silhouette.
   await forward(50,37);await forward(100);
   const prior=await stats('before sleep');assert.ok(prior.depth<1);
   await forward(50);
   assert.equal((await stats('asleep')).depth,1);
   for(const key of [witch,berry,tea,day]){
    await choose(key);await see(key);
    const {samples,misses,covered,back,frames}=await page.evaluate(()=>{
     // Compare actual visible pixels from the Retina canvas against the
     // last published mask, including frames with no render target read.
     const c=document.createElement('canvas'),w=c.width=180,h=c.height=240;
     const ctx=c.getContext('2d',{willReadFrequently:true}),canvas=document.querySelector('#pet');
     const {frames:start,readbacks:reads}=window.info;
     let samples=0,misses=0,covered=0;
     for(let i=0;i<=120;i++){
      if(i)window.step(100);
      ctx.clearRect(0,0,w,h);ctx.drawImage(canvas,0,0,w,h);
      const pixels=ctx.getImageData(0,0,w,h).data,bits=atob(window.info.mask);
      samples++;
      for(let j=0;j<w*h;j++){
       if(pixels[4*j+3]<=16)continue;
       const index=(h-1-Math.floor(j/w))*w+j%w;
       if(!(bits.charCodeAt(index>>3)&1<<(index&7)))misses++;
       covered++;
      }
     }
     return {samples,misses,covered,frames:window.info.frames-start,back:window.info.readbacks-reads};
    });
    events.push({label:'visible coverage',key,samples,misses,covered,back,frames});
    console.log(key,{samples,misses,covered,back,frames});
    assert.equal(samples,121);assert.ok(covered>samples*8000);
    assert.equal(misses,0);assert.equal(frames,quiet?0:120);
    assert.equal(back,quiet?0:60);
   }
  }else if(mode==='rest'||mode==='quiet'){
   await wall(23,15,'pageshow');
   await forward(1000,181);
   assert.equal((await stats('180s')).depth,0);
   await forward(500,15);
   assert.equal((await stats('187.5s')).depth,mode==='rest'?.5:0);
   await shot('drowsy');
   await forward(500,15);await forward(100,14);
   const asleep=await stats('asleep');
   assert.equal(asleep.depth,1);await shot('asleep');
   await forward(1000/60,120);
   const after=await stats('2s asleep');
   assert.equal(after.frames-asleep.frames,mode==='rest'?20:0);
   assert.equal(after.readbacks-asleep.readbacks,mode==='rest'?10:0);
   assert.equal(after.calls.length,asleep.calls.length);
   assert.ok(!after.calls.includes('LaunchPlane'));
   await emit('pet-activity','waiting');await forward(50,20);
   const wake=await stats('approval');
   assert.equal(wake.depth,0);assert.equal(wake.activity,'waiting');await shot('waiting');
   await emit('pet-activity','working');await forward(1000,202);
   assert.equal((await stats('working 202s')).depth,0);
   await shot('working');await emit('pet-activity','idle');
   await forward(1000,197);assert.equal((await stats('asleep again')).depth,1);
   const context={interaction:{dragging:true},pointer:{x:5,y:20,hovering:false},actor:{x:5,y:30,width:180,height:240},activeWindow:{frame:null},desktop:{workArea:{x:0,width:1440}}};
   await emit('pet-context',context);await forward(50,15);
   assert.equal((await stats('drag')).depth,0);
   await emit('pet-context',null);
   await forward(1000,197);await emit('pet-activity','idle');await forward(50,16);
   assert.equal((await stats('new idle message')).depth,0);
   await forward(1000,197);
   await emit('pet-touch');await emit('pet-touch');await forward(50,6);
   assert.equal((await stats('repeat touch')).depth,0);
   for(const event of ['input','hovering']){
    await forward(1000,199);
    assert.equal((await stats('asleep before '+event)).depth,1);
    await emit('pet-context',{...context,interaction:{input:event==='input'},pointer:{x:20,y:120,hovering:event==='hovering'}});
    await forward(50,8);assert.equal((await stats(event)).depth,0);
    await emit('pet-context',null);
   }
   await emit('pet-visibility',false);
   const hidden=await stats('hidden');await forward(1000,200);
   const still=await stats('hidden 200s');
   assert.equal(still.frames,hidden.frames);assert.equal(still.readbacks,hidden.readbacks);
   await emit('pet-visibility',true);await forward(40,3);assert.equal((await stats('restore')).depth,0);
   await wall(5,55);await forward(1000,202);
   assert.equal((await stats('last night')).depth,1);
   await wall(6,0,'');await forward(1000,60);
   assert.equal((await stats('6am')).depth,0);
   assert.equal((await stats('6am')).active,night);
   await shot('day');
   await checkDreamMarker();
  }
  const result=await stats('final');
  assert.ok(!result.calls.includes('FallbackAppearance')&&!result.calls.includes('SelectAppearance')&&!result.calls.includes('Dream'));
  assert.equal(result.errors,0);
  await page.evaluate(()=>window.retire());await forward(70000,2);
  const final=await stats('retired');assert.equal(final.frames,result.frames);
 }
 assert.deepEqual(errors,[]);
 console.log('PASS',mode,engine);
}finally{
 hold.resolve();const final=await stats().catch(()=>null);
 writeFileSync(dest+'/check.json',JSON.stringify({mode,engine,variant,events,requests,errors,eventLog,final},null,2));
 await browser.close();
}
