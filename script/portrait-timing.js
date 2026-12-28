const report=s=>{
 const handler=window.webkit?.messageHandlers?.measure;
 if(handler)handler.postMessage(s);else console.log(s);
};
const tick=()=>new Promise(resolve=>requestAnimationFrame(()=>resolve(performance.now())));
const input=document.createElement('input');document.body.prepend(input);
window.pulse=()=>{input.value=String(performance.now());input.dispatchEvent(new Event('input'));return 'active';};

let workers=0,live=0;
window.Worker=class extends Worker{
 terminate(){if(!this.closed)live--;this.closed=true;super.terminate()}
 constructor(...args){
  super(...args);workers++;live++;
  this.addEventListener('message',({data})=>{
   if(!marks.firstReply&&data.image)marks.firstReply=performance.now()-start;
   if(data.failed)marks.fail=true;
   if(data.ready)marks.ready=performance.now()-start;
  });
 }
};
let start,marks;
const keys=['builtin:caelis','builtin:caelis/star-witch','builtin:caelis/berry-winter','builtin:caelis/sakura-tea'];
const run=async()=>{
 await tick();await tick();
 const params=new URLSearchParams(location.search);
 const probe=document.createElement('canvas');
 probe.width=probe.height=40;
 const context=probe.getContext('2d',{willReadFrequently:true});
 let previous;
 if(params.has('nocache'))Object.defineProperty(window,'indexedDB',{value:undefined});
 const duration=Number(params.get('ms')||1400);
 for(const n of (params.get('order')||'01230').split('')){
  const key=keys[n],gaps=[],visible=[],pulses=[];
  if(previous===n){
   hidePortrait();
   do{await tick()}while(document.querySelector('canvas')||live);
  }
  previous=n;
  let pixels,scroll=0;
  marks={};start=performance.now();let last=start,frame,paint,first,poster,changed;
  const id=setInterval(()=>{pulse();pulses.push(performance.now())},16);
  show(key,'scan',500);
  do{
   const now=await tick();gaps.push([now-last,now-start]);last=now;
   const img=document.querySelector('img');
   if(img?.naturalWidth&&img.src.includes(n==='0'?'sage':key.split('/')[1]))poster??=now-start;
   if(document.hidden)marks.hidden=true;
   const canvas=document.querySelector('canvas');
   const next=canvas?.dataset.frame;
   if(next!==undefined&&next!==frame&&poster!==undefined){
    frame=next;
    context.clearRect(0,0,40,40);context.drawImage(canvas,0,0,40,40);
    const sample=new Uint32Array(context.getImageData(0,0,40,40).data.buffer);
    if(pixels&&!sample.some((v,i)=>v!==pixels[i]))continue;
    pixels=sample;
    first??=now-start;
    if(paint){visible.push(now-paint);changed??=now-start;}
    paint=now;
   }
   const section=document.querySelector('section');
   if(section){section.scrollTop=(now-start)*2;scroll=Math.max(scroll,section.scrollTop);}
  }while(last-start<duration);
  clearInterval(id);
  const max=gaps.sort((a,b)=>b[0]-a[0])[0];
  const sorted=visible.sort((a,b)=>a-b);
  report(JSON.stringify({n,poster,first,changed,scroll,workers,live,marks,max,input:Math.max(...pulses.map((t,i)=>t-(pulses[i-1]??start))),tail:Math.round(last-(paint??start)),lastFrame:frame,frames:visible.length,p95:sorted[Math.floor(sorted.length*.95)],worst:sorted.at(-1)},(_,v)=>typeof v==='number'?Math.round(v):v));
 }
 if(params.has('memory')){
  hidePortrait();
  report('unmount');
  if(!params.has('nocache')){
   const db=await new Promise((resolve,reject)=>{
    const request=indexedDB.open('caelis-model-portraits');
    request.onsuccess=()=>resolve(request.result);request.onerror=reject;
   });
   if(db.objectStoreNames.contains('frames')){
    const count=db.transaction('frames').objectStore('frames').count();
    count.onsuccess=()=>report('cache '+count.result);
   }
   db.close();
  }
  await new Promise(resolve=>setTimeout(resolve,5000));
  report('idle '+live);
 }
 report('done');
};
run().catch(e=>report('error '+e.message));
