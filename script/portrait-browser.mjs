import {build} from 'vite';
import {resolve} from 'node:path';
import assert from 'node:assert/strict';
import {mkdirSync,readFileSync,writeFileSync} from 'node:fs';
const {chromium,webkit}=await import(process.env.PLAYWRIGHT_MODULE||'playwright');
const [engine,dest='output/playwright/portraits']=process.argv.slice(2);
assert.ok(['chrome','webkit'].includes(engine));
mkdirSync(dest,{recursive:true});
const bundle=await build({configFile:false,publicDir:false,logLevel:'error',define:{'process.env.NODE_ENV':'"production"'},oxc:{jsx:{runtime:'automatic'}},build:{write:false,lib:{entry:'script/portrait-fixture.jsx',name:'Portrait',formats:['es']}}});

const js=bundle[0].output.find(f=>f.isEntry).code,css=bundle[0].output.find(f=>f.fileName.endsWith('.css')).source;
const browser=engine==='chrome'?await chromium.launch({channel:'chrome'}):await webkit.launch();
try{
const page=await browser.newPage();
page.on('pageerror',e=>console.error(e.message));page.on('console',m=>{console.error(m.text().slice(0,180))});
await page.route('**/*',r=>{
 if(r.request().url().startsWith('blob:'))return r.continue();
 const path=new URL(r.request().url()).pathname;
 if(path==="/wails/runtime.js")return r.fulfill({contentType:"text/javascript",body:"export const Call={ByName:async()=>{throw Error()}}"});
 if(path==='/')return r.fulfill({contentType:'text/html',headers:{'Content-Security-Policy':"default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'"},body:'<!doctype html><meta charset=utf-8><style>'+css+'</style><body><script type=module src="/app.js"></script>'});
 const asset=bundle[0].output.find(f=>'/'+f.fileName===path);
 if(asset)return r.fulfill({contentType:'text/javascript',body:asset.source??asset.code});
 if(path==='/app.js')return r.fulfill({contentType:'text/javascript',body:js});
 if(/^\/(models|portraits)\/[\w./-]+$/.test(path)&&!path.includes('..'))return r.fulfill({body:readFileSync('frontend/public'+path)});
 console.log('abort',path);return r.abort();
});
await page.goto('https://proof.invalid/');
const metrics=await page.evaluate(async()=>{
 let workers=0,reads=0;
 const read=IDBObjectStore.prototype.get;
 IDBObjectStore.prototype.get=function(...args){
  if(this.name==='frames')reads++;
  return read.apply(this,args);
 };
 window.activeWorkers=0;
 window.Worker=class extends Worker{
  constructor(...args){super(...args);workers++;window.activeWorkers++}
  terminate(){if(!this.closed)window.activeWorkers--;this.closed=true;super.terminate()}
 };
 let contexts=0;const get=HTMLCanvasElement.prototype.getContext;
 HTMLCanvasElement.prototype.getContext=function(type,...args){if(type==='webgl2')contexts++;return get.call(this,type,...args)};
 const start=performance.now(),gaps=[],frames=new Set();let last=start,poster,first;
 show();
 do{
  await new Promise(requestAnimationFrame);
  const now=performance.now();if(now-last>40)console.log("gap",Math.round(now-start),Math.round(now-last));gaps.push(now-last);last=now;
  if(document.querySelector('img')?.naturalWidth)poster??=now-start;
  const frame=document.querySelector('canvas')?.dataset.frame;
  if(frame){first??=now-start;frames.add(frame)}
 }while(last-start<3500);
 return {workers,reads,poster,first,frames:frames.size,contexts,max:Math.max(...gaps),p95:gaps.sort((a,b)=>a-b)[Math.floor(gaps.length*.95)],history:document.querySelectorAll('section canvas').length};
});
console.log(browser.version(),metrics);
assert.equal(metrics.history,0);
assert.ok(metrics.poster&&metrics.frames>1);
assert.equal(metrics.workers+metrics.contexts,1);
{
 assert.equal(metrics.reads,1,'A new clip should stop looking up missing poses after its first miss');
 const keys=['builtin:caelis','builtin:caelis/star-witch','builtin:caelis/berry-winter','builtin:caelis/sakura-tea'];
 const names=['companion','think','scan','focus','waiting','listen','delight','dreaming'];
 await page.evaluate(()=>{
  const board=window.board=document.createElement('canvas');board.width=1088;board.height=4*288+100;
  const ctx=board.getContext('2d');ctx.fillStyle='#fafafa';ctx.fillRect(0,0,board.width,board.height);
  ctx.font='14px system-ui';ctx.fillStyle='#333';
  const tick=window.tick=()=>new Promise(requestAnimationFrame);
  window.capture=async(key,clip,col,row,quiet)=>{
   const start=performance.now();show(key,clip,500);
   let prev=start,max=0,first,seen=new Set();
   for(;;){
    await tick();const now=performance.now();max=Math.max(max,now-prev);prev=now;
    if(now-start>6000)throw Error('Timeout '+key+' '+clip);
    const c=document.querySelector('canvas');
    if(!c||c.dataset.clip!==clip||!c.dataset.ready||!document.querySelector('img').src.includes(key==='builtin:caelis'?'sage':key.split('/').pop()))continue;
    first??=now-start;
    const frame=Number(c.dataset.frame);seen.add(frame);
    if(quiet?frame!==60:frame<12)continue;
    if(!quiet&&seen.size<2)throw Error('No moving frames');
    const poster=document.querySelector('img').getAttribute('src');
    const old=new Image();old.src=poster;
    const shot=document.createElement('canvas');shot.width=shot.height=128;shot.getContext('2d').drawImage(c,0,0);
    await old.decode();
    const x=col*136+4,y=row*288+25;
    ctx.fillStyle='#353545';ctx.fillText((col===0?key.split('/').pop():clip),x,y-6);
    const a=document.createElement('canvas');a.width=a.height=128;
    const b=a.getContext('2d');b.drawImage(old,0,0);
    for(const [i,image] of [a,shot].entries()){
     ctx.save();ctx.translate(x,y+i*130);ctx.beginPath();ctx.arc(64,64,64,0,Math.PI*2);ctx.clip();
     ctx.fillStyle=row%2?'#292931':'#ededf2';ctx.fillRect(0,0,128,128);ctx.drawImage(image,0,0);ctx.restore();
    }
    const p=b.getImageData(0,0,128,128).data,q=shot.getContext('2d').getImageData(0,0,128,128).data;
    let delta=0;for(let i=0;i<p.length;i+=4)for(let j=0;j<3;j++)delta+=Math.abs(p[i+j]*p[i+3]-q[i+j]*q[i+3])/255;
    return {key,clip,frame,first:Math.round(first),max:Math.round(max),frames:seen.size,delta:+(delta/(128*128*3)).toFixed(2)};
   }
  };
 });
 for(const [row,key] of keys.entries()){
  for(const [col,clip] of names.entries()){
   console.log(JSON.stringify(await page.evaluate(a=>capture(...a),[key,clip,col,row,false])));
  }
 }
 const save=async label=>{
  const png=await page.evaluate(()=>board.toDataURL());
  writeFileSync(resolve(dest,engine+'-'+label+'.png'),Buffer.from(png.split(',')[1],'base64'));
 };
 await save('motion');
 await page.waitForFunction(()=>window.activeWorkers===1);
 await page.evaluate(()=>document.querySelector('body > div').style.transform='translateY(200vh)');
 await page.waitForFunction(()=>!window.activeWorkers&&!document.querySelector('canvas[data-ready]'));
 await page.evaluate(()=>document.querySelector('body > div').style.transform='');
 await page.waitForSelector('canvas[data-ready]');
 await page.evaluate(async()=>{
  show('builtin:caelis','listen');await tick();await tick();
  show('builtin:caelis/berry-winter','think');await tick();await tick();
  show('builtin:caelis/sakura-tea','waiting');
 });
 await page.waitForFunction(()=>document.querySelector('img').src.includes('sakura-tea')&&document.querySelector('canvas[data-clip="waiting"]')&&window.activeWorkers===1);
 // The body URL is unchanged. A superseded donor may not paint or
 // overwrite the next look's poster or dynamic cache.
 await page.evaluate(async()=>{
  show('builtin:caelis+builtin:caelis/sakura-tea','waiting');await tick();await tick();
  show('builtin:caelis+builtin:caelis/star-witch','think');
 });
 await page.waitForFunction(()=>document.querySelector('img').src.includes('sage-v4/with-caelis-star-witch-v2')&&
  document.querySelector('img').naturalWidth===128&&Number(document.querySelector('canvas[data-clip="think"]')?.dataset.frame)>2&&window.activeWorkers===1);
 await page.emulateMedia({reducedMotion:'reduce'});
 for(const [row,key] of keys.entries()){
  for(const [col,clip] of names.entries()){
   const sample=await page.evaluate(a=>capture(...a),[key,clip,col,row,true]);
   assert.equal(sample.frame,60);
   console.log('quiet',JSON.stringify(sample));
  }
 }
 await page.waitForFunction(()=>document.querySelector('canvas')?.dataset.frame==='60');
 const before=await page.locator('canvas').first().evaluate(c=>c.toDataURL());
 await page.waitForFunction(old=>document.querySelector('canvas').toDataURL()!==old,before);
 await page.evaluate(async()=>{
  show('builtin:whale-girl/maid','think');await tick();await tick();
  const img=document.querySelector('img');await img.decode();
  if(!img.src.includes('whale')||document.querySelector('canvas'))throw Error('Whale behavior');
  const ctx=board.getContext('2d');ctx.drawImage(img,10,1158,80,80);
  ctx.fillStyle='#333';ctx.fillText('Whale Girl    ·    static PNG        /        top: poster PNG        bottom: live GLB        /        reduced motion',106,1204);
 });
 await save('quiet');
 await page.waitForFunction(()=>window.activeWorkers===0);
 await page.emulateMedia({reducedMotion:'no-preference'});
 await page.evaluate(async()=>{
  const old=new Image();show('builtin:caelis','dreaming');await tick();await tick();old.src=document.querySelector('img').src;await old.decode();
  const sheet=window.board=document.createElement('canvas');sheet.width=1360;sheet.height=302;
  const ctx=sheet.getContext('2d');ctx.fillStyle='#ededf2';ctx.fillRect(0,0,sheet.width,sheet.height);
  ctx.font='15px system-ui';ctx.fillStyle='#333';
  const targets=[0,12,18,22,30,60,92,105,110,117];
  show('builtin:caelis','dreaming');
  let last=-1,index=0;
  const start=performance.now();
  for(;;){
   await tick();
   if(performance.now()-start>16000)throw Error('No complete sleep loop');
   const c=document.querySelector('canvas[data-clip="dreaming"]');
   if(!c)continue;
   const f=Number(c.dataset.frame);
   if(last>110&&f<10&&index===targets.length)break;
   last=f;
   if(f<targets[index]||index===targets.length)continue;
   const x=4+136*index++;
   ctx.fillText(String(f),x,21);
   ctx.drawImage(old,x,28);
   ctx.drawImage(c,x,162);
  }
 });
 await save('sleep');
 await page.waitForFunction(()=>!window.activeWorkers);
 await page.evaluate(async()=>{
  hidePortrait();while(document.querySelector('canvas'))await tick();
  const request=indexedDB.open('caelis-model-portraits');
  await new Promise((resolve,reject)=>{request.onsuccess=resolve;request.onerror=reject;});
  const db=request.result;
  const keys=db.transaction('frames').objectStore('frames').getAllKeys();
  await new Promise((resolve,reject)=>{keys.onsuccess=resolve;keys.onerror=reject;});
  db.close();
  const sleep=keys.result.filter(k=>/^portrait-\d+\/builtin:caelis\/[a-f0-9]{64}\/dreaming\/\d+$/.test(k));
  if(keys.result.length>128||sleep.length!==120)throw Error('Cache bounds or missing frames '+keys.result.length+' / '+sleep.length);
  console.log('persisted',keys.result.length,'Sage sleeping',sleep.length);
  show('builtin:caelis','dreaming');
 });
 await page.waitForFunction(()=>Number(document.querySelector('canvas')?.dataset.frame)>10);
 assert.equal(await page.evaluate(()=>window.activeWorkers),0);
 // Reproduce a partial cold loop after a slow WebKit miss. Hold the real
 // request's completion until regeneration starts, independent of host load.
 await page.reload();
 await page.evaluate(async()=>{
  const db=await new Promise((resolve,reject)=>{
   const request=indexedDB.open('caelis-model-portraits');
   request.onsuccess=()=>resolve(request.result);request.onerror=reject;
  });
  const tx=db.transaction('frames','readwrite'),store=tx.objectStore('frames');
  const keys=store.getAllKeys();
  keys.onsuccess=()=>{
   for(const key of keys.result)if(!key.includes('/dreaming/')||Number(key.split('/').pop())>=43)store.delete(key);
  };
  await new Promise((resolve,reject)=>{tx.oncomplete=resolve;tx.onabort=reject});
  db.close();
  const get=IDBObjectStore.prototype.get,put=IDBObjectStore.prototype.put;
  window.readCount=0;window.committed=false;
  let held;
  IDBObjectStore.prototype.get=function(key){
   const request=get.call(this,key);
   if(this.name==='frames'&&++window.readCount===44){
    if(!key.endsWith('/dreaming/43'))throw Error('Unexpected prefix');
    held={};return held;
   }
   return request;
  };
  IDBObjectStore.prototype.put=function(value,key){
   const request=put.call(this,value,key);
   if(key.endsWith('/dreaming/43'))held.onsuccess();
   if(key.endsWith('/dreaming/119'))this.transaction.addEventListener('complete',()=>{window.committed=true});
   return request;
  };
  show('builtin:caelis','dreaming');
 });
 await page.waitForFunction(()=>window.committed);
 assert.equal(await page.evaluate(()=>window.readCount),44);
 await page.reload();
 await page.evaluate(()=>{
  window.producers=0;
  window.Worker=class extends Worker{constructor(...args){super(...args);window.producers++}};
  show('builtin:caelis','dreaming');
 });
 await page.waitForFunction(()=>Number(document.querySelector('canvas')?.dataset.frame)>=118);
 assert.equal(await page.evaluate(()=>window.producers),0);
 console.log('Repaired 43-frame prefix after stalled read and replayed after reload');
 // Lose the first output after worker readiness. A single replacement
 // should recover, repeated invalid replies must leave a stable poster.
 for(const persistent of [false,true]){
  await page.reload();
  await page.evaluate(always=>{
   Object.defineProperty(window,'indexedDB',{value:undefined});
   window.started=window.stopped=0;
   window.Worker=class extends Worker{
    constructor(...args){super(...args);window.started++}
    postMessage(data,...rest){
     if(data.id===1&&(always||window.started===1)){
      this.dispatchEvent(new MessageEvent('message',{data:{id:data.id}}));
      return;
     }
     super.postMessage(data,...rest);
    }
    terminate(){window.stopped++;super.terminate()}
   };
   show();
  },persistent);
  if(persistent){
   await page.waitForFunction(()=>window.stopped===2&&document.querySelector('img').naturalWidth>0);
   assert.equal(await page.locator('canvas[data-ready]').count(),0);
  }else await page.waitForFunction(()=>Number(document.querySelector('canvas')?.dataset.frame)>2);
  assert.equal(await page.evaluate(()=>window.started),2);
 }
 console.log('Worker replacement and terminal poster checked');
 // A fresh document has no existing IDB handle. Force storage denial before
 // the first subscription, then verify both memory-only motion and fallback.
 await page.reload();
 await page.evaluate(()=>{
  Object.defineProperty(window,'indexedDB',{value:undefined});
  show();
 });
 await page.waitForFunction(()=>Number(document.querySelector('canvas')?.dataset.frame)>2);
 await page.reload();
 await page.evaluate(()=>{
  Object.defineProperty(window,'indexedDB',{value:undefined});
  window.denied=0;
  window.Worker=class {constructor(){window.denied++;throw Error('denied')}};
  const original=HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext=function(type,...args){
   if(type.startsWith('webgl')){window.noGL=true;return null;}
   return original.call(this,type,...args);
  };
  show("builtin:caelis","companion");
 });
 await page.waitForFunction(()=>window.denied>=2&&document.querySelector('img').naturalWidth>0);
 assert.equal(await page.locator('canvas[data-ready]').count(),0);
 assert.deepEqual(await page.evaluate(()=>[window.denied,!!window.noGL]),[2,false]);
 console.log('Offscreen teardown, rapid switch, quiet breath, Whale PNG and worker denial fallback checked');
}
}finally{await browser.close()}
