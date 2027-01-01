import {after,test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createServer} from 'vite';
import {parseGLB as parse} from './parse-glb.mjs';
import {AnimationClip,DoubleSide,Vector3,NumberKeyframeTrack,Object3D,OrthographicCamera,Scene} from 'three';
import validator from 'gltf-validator';

const server=await createServer({server:{middlewareMode:true,ws:false},appType:'custom'});
after(()=>server.close());
const {CharacterAnimation}=await server.ssrLoadModule('/src/character/animation.ts');
const {characterSource,defaultCharacterKey,fallbackCharacter,wardrobe,outfits,lookKey,headwearKey,outfitKey,isCostume}=await server.ssrLoadModule('/src/character/assets.ts');
const {prepareCharacter,loadCharacter}=await server.ssrLoadModule('/src/character/load.ts');
const {modelQueue}=await server.ssrLoadModule('/src/character/model-queue.ts');
const {exchangeCostume}=await server.ssrLoadModule('/src/character/costume.ts');
const {CharacterMotion}=await server.ssrLoadModule('/src/character/character-motion.ts');
const {characterProfile}=await server.ssrLoadModule('/src/character/profile.ts');
const {installTransport}=await server.ssrLoadModule('/src/transport.ts');

const fromShipped=async source=>prepareCharacter(await parse('frontend/public'+source.url),source);
const track=(name,duration=1)=>new AnimationClip(name,duration,[new NumberKeyframeTrack('.position[y]',[0,duration],[0,1])]);
const step=(player,seconds)=>{
 for(let i=0;i<Math.ceil(seconds*30);i++)player.update(1/30);
};

test('static v1 community geometry and the recovery model need no animation or approved rig metadata',async()=>{
 for(const [file,source]of [
  ['internal/contentpack/testdata/basic.glb',characterSource('example.pack@1.0.0/character/old/static','/content/static.glb')],
  ['frontend/public'+fallbackCharacter.url,fallbackCharacter],
 ]){
  const bytes=readFileSync(file),report=await validator.validateBytes(new Uint8Array(bytes));
  assert.equal(report.issues.numErrors,0,JSON.stringify(report.issues));
  const model=await parse(file);
  assert.equal(model.animations.length,0);
  model.scene.userData.desktopPetLocomotion='drag-run-v1';
  const character=prepareCharacter(model,source);
  const {player}=character;
  assert.equal(character.presentation.rig,undefined);
  assert.equal(player.animates,false);
  player.setActivity('working');
  assert.equal(player.react('celebrate'),false);
  step(player,.4);
  assert.ok(Number.isFinite(player.progress));
  assert.equal(player.oneShot,false);
  player.rest(true);
  assert.equal(player.animates,false);
  character.dispose();
 }
});

test('idle candidates rotate only at loop boundaries, exclude the last choice, and stay quiet on request',()=>{
 const clips=['idle','look-around','nod'].map(name=>track(name));
 const random=[.9,.2,.4];
 const player=new CharacterAnimation(new Object3D(),clips,{idle:clips.map(c=>c.name)},{random:()=>random.shift()});
 assert.equal(player.clip,'idle');
 step(player,.8);
 assert.equal(player.clip,'idle','a partial cycle must keep its candidate');
 step(player,.25);
 assert.equal(player.clip,'nod','a name from the legacy gesture contract may be mapped as an idle');
 assert.equal(player.oneShot,false);
 step(player,1);assert.equal(player.clip,'idle');
 step(player,1.1);assert.equal(player.clip,'look-around');
 player.rest(true);
 const progress=player.progress;
 step(player,3);
 assert.equal(player.clip,'idle');assert.equal(player.progress,progress);assert.equal(player.animates,false);
 player.dispose();
});

test('feedback uses its explicit mode and finishes back at the latest activity',()=>{
 const clips=[track('stand'),track('ready'),track('read'),track('idle',.7)];
 const player=new CharacterAnimation(new Object3D(),clips,{
  idle:['stand'],activities:{working:'read',waiting:'ready'},feedback:{touch:'idle',waiting:'idle'},
 });
 assert.equal(player.react('touch'),true);assert.equal(player.clip,'idle');assert.equal(player.oneShot,true);
 step(player,.2);
 player.setActivity('working');player.setActivity('waiting');
 assert.equal(player.feedback,'touch','activity facts must leave an existing one-shot intact');
 step(player,.7);
 assert.equal(player.clip,'ready');assert.equal(player.oneShot,false);
 player.setActivity('working');
 assert.equal(player.clip,'read');
 player.setActivity('waiting');assert.equal(player.feedback,'waiting');
 player.setActivity('working');step(player,1);
 assert.equal(player.clip,'read');assert.equal(player.oneShot,false);
 player.react('touch');player.setActivity('dreaming');
 assert.equal(player.oneShot,false);assert.equal(player.clip,'stand');
 player.dispose();
});

test('the original costumes follow the production mapping; Whale Girl leans and resets on sampled drags',async()=>{
 const defaultSource=characterSource(defaultCharacterKey,'');
 const caelis=await fromShipped(defaultSource);
 try{
  assert.equal(caelis.presentation.rig,'desktop-pet-v1');
  assert.equal(caelis.player.react('touch'),false,'the desktop rig supplies its own touch');
  caelis.player.setActivity('working');
  assert.equal(caelis.player.clip,'working');
  caelis.player.setActivity('waiting');
  assert.equal(caelis.player.clip,'attention');
  step(caelis.player,3);
  assert.equal(caelis.player.clip,'idle');
 }finally{caelis.dispose();}
 const source=characterSource('builtin:whale-girl/maid','');
 const gltf=await parse('frontend/public'+source.url);
 const whale=prepareCharacter(gltf,source);
 const motion=await CharacterMotion.load(whale);
 motion.attach(new Scene(),new OrthographicCamera());
 try{
  assert.equal(motion.react('touch'),true);assert.equal(whale.player.clip,'nod');
  motion.setActivity('working',true);
  assert.equal(whale.player.clip,'nod','working updates the base while the touch finishes');
  for(let i=0;i<90;i++)motion.update(1/30,i*33,'working');
  assert.equal(whale.player.clip,'working');
  assert.equal(whale.player.oneShot,false);
  motion.react('celebrate');assert.equal(whale.player.clip,'celebrate');
  for(let i=0;i<30;i++){
   const context={sampledAtUptime:i/30,actor:{x:0,width:180},pointer:{x:120+i*18,y:100},interaction:{dragging:true}};
   motion.contextChanged(context);
   motion.update(1/30,i*33,'working',context);
  }
  assert.equal(whale.player.oneShot,false,'native drag preempts feedback');
  assert.equal(whale.root.rotation.y,0,'stay facing the viewer while held');
  const foot=whale.root.getObjectByName('footL');
  const pose=foot.getWorldPosition(new Vector3());
  motion.setActivity('waiting',false);motion.view();
  assert.equal(whale.player.clip,'idle','no entry cue during drag');
  assert.ok(foot.getWorldPosition(new Vector3()).distanceTo(pose)<.0001,'preserve suspension phase on synchronous redraw');
  assert.equal(motion.react('attention'),false);
  motion.setActivity('working',true);
  motion.rest(true);
  assert.equal(whale.root.rotation.y,0);assert.equal(whale.player.clip,'idle');assert.equal(motion.animates,false);
  motion.rest(false);
  assert.equal(whale.player.clip,'working');
 }finally{motion.dispose();whale.dispose();}
 assert.equal(whale.player.mixer.existingAction(gltf.animations.find(clip=>clip.name==='working')),null);
});

test('local gaze leads the head, respects expressions and releases every additive joint',async()=>{
 const source=characterSource('builtin:whale-girl/maid','');
 // Exercise the optional local layer independently of a drag clip.
 const model=await fromShipped({...source,presentation:{...source.presentation,lift:undefined}});
 const motion=await CharacterMotion.load(model);
 motion.attach(new Scene(),new OrthographicCamera());
 const find=name=>model.root.getObjectByName(name);
 const eye=find('acting_iris').children[0];
 const read=key=>eye.morphTargetInfluences[eye.morphTargetDictionary[key]];
 const gaze=()=>['LookLeft','LookRight','LookUp','LookDown'].reduce((sum,n)=>sum+read(n),0);
 const joints=['head','chest','tailbase','tailflukes','tailfan','hairL','hairR','hairback'];
 const rotations=()=>joints.map(name=>find(name).quaternion.clone());
 const compare=base=>rotations().map((q,i)=>q.angleTo(base[i]));
 const actor={x:100,y:300,width:180,height:240};
 let frame=0;
 const tick=(x,y,interaction={},activity='idle')=>{
  const context={actor,pointer:{x:x+actor.x,y:y+actor.y,hovering:false},interaction,sampledAtUptime:++frame/30};
  motion.contextChanged(context);motion.update(1/30,frame*1000/30,activity,context);
 };
 try{
  // Outside the rectangular window, and thus also outside the native hit mask.
  tick(191,158);
  const early=rotations();
  assert.ok(read('LookRight')>.3);
  motion.rest(false);tick(500,158);
  assert.ok(compare(early)[0]<.025,'the eyes lead the head');
  for(let i=0;i<22;i++)tick(191,158);
  assert.ok(read('LookRight')>.59);
  const right=rotations();
  const checkRedraw=()=>{
   // pet.ts draws synchronously after both calls, before the next animation tick.
   motion.view();
   assert.ok(read('LookRight')>.59&&compare(right)[0]<.002,'preserve gaze on synchronous redraw');
  };
  motion.setActivity('working',true);checkRedraw();
  motion.react('attention');checkRedraw();
  motion.setActivity('idle',true);
  motion.rest(false);
  for(let i=0;i<23;i++)tick(500,158);
  assert.ok(compare(right)[0]>.2,'local head follow');
  assert.equal(model.root.rotation.y,0);
  for(let i=0;i<22;i++)tick(-8,227,{input:true});
  assert.ok(read('LookUp')>.25&&read('LookLeft')>.25,'Y is up even with a panel focused');
  for(let i=0;i<34;i++)tick(40,110,{menu:true});
  assert.ok(gaze()<.001);
  motion.rest(false);
  for(let i=0;i<80;i++)tick(160,115);
  assert.ok(read('Blink')>.99&&gaze()<.001,'idle blink withdraws the entire iris');
  for(const cue of ['nod','celebrate']){
   motion.rest(false);motion.react(cue);
   for(let i=0;i<(cue==='nod'?13:20);i++)tick(130,188);
   assert.ok(read(cue==='nod'?'Blink':'Joy')>.98&&gaze()<.001);
  }
  motion.rest(false);motion.setActivity('working',true);
  for(let i=0;i<24;i++)tick(152,175,{},'working');
  assert.ok(read('Focus')>.85&&read('LookRight')>.18);
  motion.setActivity('dreaming',true);tick(70,120,{},'dreaming');assert.equal(gaze(),0);
  motion.setActivity('idle',true);
  const drag=(vx,vy,count=19)=>{
   motion.rest(false);
   for(let i=0;i<count;i++)tick(88+i*vx,120+i*vy,{dragging:true});
   return rotations();
  };
  const rest=drag(0,0),slow=drag(3,0);
  const fast=drag(21,0);
  assert.ok(compare(rest).every(angle=>angle>.02),'chest, head, locks and all three tail joints respond');
  assert.ok(compare(rest)[1]>slow[1].angleTo(rest[1])*3,'speed affects lean');
  const left=drag(-21,0);assert.ok(left[1].z>rest[1].z&&rest[1].z>fast[1].z);
  const up=drag(0,20),down=drag(0,-20);assert.ok(up[2].x<rest[2].x&&down[2].x>rest[2].x);
  tick(70,180);assert.ok(compare(rest)[4]>.03,'fin retains momentum on release');
  for(let i=0;i<60;i++)tick(500,158);
  const released=rotations();assert.ok(gaze()<.0001);
  motion.rest(false);
  for(let i=0;i<80;i++)tick(500,158);
  assert.ok(compare(released).every(angle=>angle<.002),'returns to the same authored frame without drift');
  motion.rest(true);tick(153,115);assert.equal(gaze(),0);
  motion.rest(false);tick(153,115);assert.ok(gaze()>.2);
  motion.dispose();assert.equal(gaze(),0,'model replacement releases the overlay');
  const replacement=await CharacterMotion.load(model);
  replacement.attach(new Scene(),new OrthographicCamera());
  replacement.update(1/30,0,'idle');
  assert.equal(gaze(),0,'replacement has no stale target');
  replacement.dispose();
  // A model with an incomplete eye map must keep its legacy pointer turn.
  delete eye.morphTargetDictionary.Joy;
  const fallback=await CharacterMotion.load(model);
  fallback.attach(new Scene(),new OrthographicCamera());
  fallback.update(.1,0,'idle',{actor,pointer:{x:255,y:430,hovering:true},interaction:{}});
  assert.ok(model.root.rotation.y>0&&gaze()===0);
  fallback.dispose();
 }finally{motion.dispose();model.dispose();}
});

test('disposing the desktop rig removes its prop and cancels a late native launch once',async t=>{
 const window=new EventTarget();
 const originalFetch=globalThis.fetch, originalProgress=globalThis.ProgressEvent;
 const plane=readFileSync('frontend/public/models/xiaoai-paper-plane.glb');
 globalThis.window=window;
 globalThis.fetch=async request=>{
  assert.match(request.url,/\/models\/xiaoai-paper-plane\.glb$/);
  return new Response(plane);
 };
 globalThis.ProgressEvent??=class {constructor(type,init){Object.assign(this,{type},init);}};
 t.after(()=>{
  delete globalThis.window;globalThis.fetch=originalFetch;
  if(originalProgress)globalThis.ProgressEvent=originalProgress;else delete globalThis.ProgressEvent;
  installTransport(undefined);
 });
 let complete;
 const calls=[];
 installTransport(async(_service,method,args)=>{
  calls.push([method,...args]);
  if(method==='LaunchPlane')return new Promise(resolve=>{complete=resolve;});
 });
 const caelis=await fromShipped(characterSource(defaultCharacterKey,''));
 // Node's Request requires absolute URLs; only the plane fetch is substituted.
 const Request=globalThis.Request;
 globalThis.Request=class extends Request{
  constructor(input,options){super(typeof input==='string'&&input.startsWith('/')?'http://fixture.test'+input:input,options);}
 };
 t.after(()=>{globalThis.Request=Request;});
 const motion=await CharacterMotion.load(caelis);
 const scene=new Scene(),camera=new OrthographicCamera(-1.05,1.05,2.29,-.51,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 motion.attach(scene,camera);
 assert.equal(scene.children.length,1);
 for(let i=0;i<30;i++){
  const context={sampledAtUptime:i/30,actor:{x:0,y:0,width:180,height:240},pointer:{x:100-14*i,y:140},interaction:{dragging:true}};
  motion.contextChanged(context);motion.update(1/30,i*33,'idle',context);
 }
 const facing=caelis.root.quaternion.clone(),shoe=caelis.root.getObjectByName('footL').quaternion.clone();
 assert.ok(facing.y<-.4);
 motion.setActivity('waiting',false);motion.view();
 assert.equal(caelis.player.oneShot,false);
 assert.ok(facing.angleTo(caelis.root.quaternion)<.002&&shoe.angleTo(caelis.root.getObjectByName('footL').quaternion)<.002);
 motion.contextChanged();motion.setActivity('idle',true);motion.rest(false);
 motion.preview('idle','plane_play','idle');
 for(let i=0;i<70;i++)motion.update(1/30,i*33,'idle');
 const [launch]=calls;
 assert.equal(launch[0],'LaunchPlane');assert.ok(launch[2]>1&&launch[2]<180&&launch[3]>1&&launch[3]<240);
 motion.dispose();caelis.dispose();
 assert.equal(scene.children.length,0);
 assert.equal(calls.length,1);
 complete(true);
 await new Promise(resolve=>setImmediate(resolve));
 assert.deepEqual(calls,[launch,['FinishPlane',launch[1],false]]);
});

test('lift holds without movement, survives reversal and eases down before sleep',async()=>{
 const source=characterSource('builtin:whale-girl/maid','');
 const m=await fromShipped(source),scene=new Scene(),camera=new OrthographicCamera();
 const motion=await CharacterMotion.load(m);
 motion.attach(scene,camera);
 const point=name=>m.root.worldToLocal(m.root.getObjectByName(name).getWorldPosition(new Vector3()));
 let context,x=240,time=0;
 const sample=(velocity,dragging=true)=>{
  context={sampledAtUptime:time,actor:{x:x-90,y:0,width:180,height:240},pointer:{x,y:98,hovering:false},interaction:{dragging}};
  motion.contextChanged(context);
  x+=velocity/8;
 };
 const tick=(activity='idle')=>{
  motion.update(1/32,time*1000,activity,context);motion.view();time+=1/32;
  m.root.updateMatrixWorld(true);
 };
 try{
  const height=()=>point('root').y;
  tick();
  const start=height();
  sample(0);
  for(let i=0;i<24;i++)tick();
  const swing=[];
  for(let i=0;i<80;i++){
   tick();
   assert.ok(height()>start+.07,'still held after velocity expires');
   swing.push(point('footL').z-point('footR').z);
  }
  assert.ok(Math.min(...swing)<-.04&&Math.max(...swing)>.04,'feet keep swinging');
  for(const sign of [1,-1]){
   for(let i=0;i<42;i++){
    if(i%4===0)sample(580*sign);
    tick();
    assert.equal(m.root.rotation.y,0);
    assert.ok(height()>start+.07);
    for(const side of ['L','R']){
     assert.ok(point('hand'+side).y<point('upper_arm'+side).y-.18,'relaxed arms');
    }
   }
  }
  sample(0,false);tick();
  assert.ok(height()>start+.05,'avoid snapping to the floor');
  for(let i=0;i<42;i++)tick();
  assert.ok(Math.abs(height()-start)<.002,'return to the standing pose');
  sample(0);
  for(let i=0;i<24;i++)tick();
  assert.ok(height()>start+.07);
  motion.setActivity('dreaming',true);motion.view();
  assert.equal(m.player.clip,'dream');assert.equal(m.root.rotation.y,0);
  assert.ok(Math.abs(height()-start)<.002,'sleep cancels suspension');
  assert.equal(motion.react('nod'),false);
  for(let i=0;i<18;i++){if(i%4===0)sample(450);tick('dreaming');}
  assert.equal(m.root.rotation.y,0);
  const eye=m.root.getObjectByName('acting_iris').children[0];
  assert.ok(eye.morphTargetInfluences[eye.morphTargetDictionary.Blink]>.99);
  sample(0,false);motion.setActivity('waiting',true);
  assert.equal(m.player.clip,'ask');
  for(let i=0;i<75;i++)tick('waiting');
  assert.equal(m.player.clip,'idle');assert.equal(m.player.oneShot,false);
 }finally{motion.dispose();m.dispose();}
});

test('Whale Girl eases out of a greeting and into sleep without a one-frame reset',async()=>{
 const model=await fromShipped(characterSource('builtin:whale-girl/maid',''));
 const motion=await CharacterMotion.load(model);
 motion.attach(new Scene(),new OrthographicCamera());
 const head=model.root.getObjectByName('head'),hand=model.root.getObjectByName('handR');
 const iris=model.root.getObjectByName('acting_iris').children[0];
 const weight=name=>iris.morphTargetInfluences[iris.morphTargetDictionary[name]];
 const pose=()=>({
  wrist:hand.getWorldPosition(new Vector3()),head:head.getWorldQuaternion(head.quaternion.clone()),
  closed:weight('Joy')+weight('Blink'),
 });
 let time=0;
 const tick=(activity,interaction={})=>{
  const context={actor:{x:0,y:0,width:180,height:240},pointer:{x:152,y:214,hovering:false},interaction};
  motion.contextChanged(context);
  motion.update(1/60,time+=1000/60,activity,context);motion.view();
  return pose();
 };
 try{
  motion.rest(false);
  assert.ok(motion.whaleGirl);
  motion.react('greet');
  for(let i=0;i<46;i++)tick('idle');
  const wave=pose();
  assert.ok(wave.closed>.99);
  motion.contextChanged({interaction:{pressing:true}});motion.view();
  assert.equal(model.player.oneShot,false);
  assert.ok(pose().wrist.distanceTo(wave.wrist)<1e-5);
  let last=wave;
  for(let i=0;i<30;i++){
   const next=tick('idle',{pressing:true});
   assert.ok(last.wrist.distanceTo(next.wrist)<.07&&Math.abs(last.closed-next.closed)<.14);
   last=next;
  }
  assert.ok(last.closed<.01&&last.wrist.y<wave.wrist.y-.25);
  motion.setActivity('working',true);
  for(let i=0;i<96;i++)tick('working');
  last=pose();
  assert.ok(last.closed<.01&&weight('LookRight')>.15);
  motion.settleToSleep();motion.view();
  assert.equal(motion.react('touch'),false);
  assert.ok(pose().head.angleTo(last.head)<.002&&pose().closed<.01);
  for(let i=0;i<36;i++){
   const next=tick('dreaming');
   assert.ok(next.head.angleTo(last.head)<.045&&Math.abs(next.closed-last.closed)<.09);
   last=next;
  }
  assert.ok(last.closed>.999&&weight('LookRight')===0&&weight('LookUp')===0);
  motion.setActivity('waiting',true);
  for(let i=0;i<38;i++)last=tick('waiting');
  assert.ok(last.closed<.01);
  motion.rest(true);
  const still=pose();
  for(let i=0;i<60;i++)last=tick('waiting');
  assert.ok(!motion.animates&&last.wrist.distanceTo(still.wrist)<1e-6&&last.closed===still.closed);
 }finally{motion.dispose();model.dispose();}
});

for(const delay of [0,1,3])test(`Whale Girl keeps the wave and lift on activity changes ${delay} frames into pickup`,async()=>{
 const model=await fromShipped(characterSource('builtin:whale-girl/maid',''));
 const motion=await CharacterMotion.load(model);
 motion.attach(new Scene(),new OrthographicCamera());
 const head=model.root.getObjectByName('head'),hand=model.root.getObjectByName('handR');
 const eye=model.root.getObjectByName('acting_iris').children[0];
 const weight=name=>eye.morphTargetInfluences[eye.morphTargetDictionary[name]];
 const pose=()=>({
  wrist:hand.getWorldPosition(new Vector3()),head:head.getWorldQuaternion(head.quaternion.clone()).normalize(),
  closed:weight('Joy')+weight('Blink'),
 });
 try{
  motion.rest(false);
  const context={actor:{x:430,y:332,width:180,height:240},pointer:{x:530,y:476,hovering:true},interaction:{}};
  let activity='idle',time=0;
  const tick=()=>{motion.update(1/30,time+=1000/30,activity,context);motion.view();};
  const change=value=>{
   const before=pose();
   activity=value;motion.setActivity(activity,true);motion.view();
   const after=pose();
   assert.ok(before.wrist.distanceTo(after.wrist)<1e-5,'wrist jumped on '+value+' at +'+delay);
   assert.ok(before.head.angleTo(after.head)<1e-5);
   assert.ok(Math.abs(before.closed-after.closed)<1e-6);
   assert.equal(model.player.oneShot,false,'no entry cue during drag');
  };
  motion.contextChanged(context);
  for(let i=0;i<34;i++)tick();
  assert.equal(model.player.feedback,'greet');
  context.interaction={pressing:true};motion.contextChanged(context);tick();
  context.pointer.hovering=false;context.interaction={pressing:true,dragging:true};motion.contextChanged(context);
  for(let i=0;i<delay;i++)tick();
  assert.ok(pose().closed>.25,'wave still visible');
  change('working');
  for(const value of ['waiting','idle','working']){tick();change(value);}
  for(let i=0;i<14;i++)tick();
  context.interaction={};motion.contextChanged(context);
  for(let i=0;i<90;i++)tick();
  assert.equal(model.player.clip,'working','work should start once the lift settles');
  assert.equal(model.player.oneShot,false);
 }finally{motion.dispose();model.dispose();}
});

test('Whale Girl preserves visible feedback on aliases, interruptions and repeated re-entry',async()=>{
 const model=await fromShipped(characterSource('builtin:whale-girl/maid',''));
 const motion=await CharacterMotion.load(model);
 motion.attach(new Scene(),new OrthographicCamera());
 const {root,player}=model;
 const head=root.getObjectByName('head'),hand=root.getObjectByName('handR');
 const eye=root.getObjectByName('acting_iris').children[0];
 const pose=()=>({
  head:head.getWorldQuaternion(head.quaternion.clone()),wrist:hand.getWorldPosition(new Vector3()),
  closed:eye.morphTargetInfluences[eye.morphTargetDictionary.Blink]+eye.morphTargetInfluences[eye.morphTargetDictionary.Joy],
 });
 let time=0;
 const tick=(frames,dragging=false)=>{
  const context={actor:{x:0,y:0,width:180,height:240},pointer:{x:96,y:124,hovering:false},interaction:{dragging}};
  motion.contextChanged(context);
  for(let i=0;i<frames;i++){motion.update(1/30,time+=1000/30,'idle',context);motion.view();}
 };
 const trigger=cue=>{
  const before=pose();
  assert.equal(motion.react(cue),true);motion.view();
  assert.equal(player.feedback,cue);
  const after=pose();
  assert.ok(before.head.angleTo(after.head)<1e-5,cue+' turned the head on redraw');
  assert.ok(before.wrist.distanceTo(after.wrist)<1e-5,cue+' moved the wrist on redraw');
  assert.ok(Math.abs(before.closed-after.closed)<1e-5,cue+' reset the lids on redraw');
 };
 try{
  motion.rest(false);
  trigger('nod');tick(14);
  const progress=player.progress;
  assert.ok(pose().closed>.99);
  trigger('touch');assert.equal(player.progress,progress);
  tick(1);assert.ok(pose().closed>.99);
  tick(30);assert.equal(player.oneShot,false);
  trigger('celebrate');tick(22);trigger('touch');tick(3);trigger('celebrate');
  assert.equal(player.progress,0);
  const wrist=pose().wrist;tick(1);
  assert.ok(wrist.distanceTo(pose().wrist)<.04,'first replay frame should keep the raised hand');
  tick(19);assert.ok(pose().closed>.95,'the second celebration must reach its smile');
  tick(45);assert.equal(player.clip,'idle');
  trigger('touch');tick(11);tick(2,true);tick(2);
  assert.equal(player.oneShot,false);
  trigger('nod');assert.equal(player.progress,0);
  const released=pose().head;tick(1);
  assert.ok(released.angleTo(pose().head)<.05,'first replay frame should preserve the release');
  tick(13);assert.ok(pose().closed>.99);
  for(let i=0;i<24;i++){trigger(i%2?'touch':'celebrate');tick(3);}
  motion.setActivity('working',true);
  step(player,3);assert.equal(player.clip,'working');assert.equal(player.oneShot,false);
  motion.rest(true);const still=pose();
  assert.equal(motion.react('nod'),false);step(player,2);
  assert.ok(still.wrist.distanceTo(pose().wrist)<1e-5);
 }finally{motion.dispose();model.dispose();}
});

test('short feedback can replay while both previous end poses are still fading',()=>{
 const root=new Object3D();
 const player=new CharacterAnimation(root,[track('rest',10),track('cue',.12)],{
  idle:['rest'],feedback:{attention:'cue',waiting:'cue'},
 });
 try{
  for(let i=0;i<12;i++){
   const y=root.position.y;
   if(i)assert.ok(y>.1);
   assert.ok(player.react(i%2?'waiting':'attention'));
   assert.equal(player.progress,0);
   assert.ok(Math.abs(root.position.y-y)<1e-5);
   step(player,.14);
   assert.equal(player.oneShot,false);
  }
  step(player,.5);
  assert.equal(player.clip,'rest');
  assert.ok(Math.abs(root.position.y-player.progress)<1e-5);
 }finally{player.dispose();}
});

test('hover greets once, respects interruptions and cooldown, and an unmapped figure stays quiet',async()=>{
 const source=characterSource('builtin:whale-girl/maid','');
 for(const mapped of [true,false]){
  const presentation=structuredClone(source.presentation);
  if(!mapped)delete presentation.feedback.greet;
  const model=await fromShipped({...source,presentation});
  const motion=await CharacterMotion.load(model);
  motion.attach(new Scene(),new OrthographicCamera());
  let time=0;
  const step=(frames,hovering=true,interaction={})=>{
   const context={actor:{x:0,y:0,width:180,height:240},pointer:{x:98,y:123,hovering},interaction};
   motion.contextChanged(context);
   for(let i=0;i<frames;i++)motion.update(.05,time+=50,'idle',context);
  };
  try{
   step(6);assert.equal(model.player.oneShot,false);
   step(2,false);step(6);assert.equal(model.player.oneShot,false);
   step(4);assert.equal(model.player.feedback,mapped?'greet':undefined);
   step(2,true,{menu:true});assert.equal(model.player.oneShot,false);
   step(20);assert.equal(model.player.oneShot,false);
   step(480);assert.equal(model.player.oneShot,false,'no replay while lingering');
   step(2,false);step(10);assert.equal(model.player.oneShot,mapped);
   motion.setActivity('working',true);assert.equal(model.player.clip,'working');
   motion.rest(true);step(20);assert.equal(model.player.oneShot,false);
  }finally{motion.dispose();model.dispose();}
 }
});

test('a different skeleton and renamed actions use a clip stride with no tail or eyes',async()=>{
 const source=characterSource('builtin:whale-girl/maid','');
 const gltf=await parse('frontend/public'+source.url);
 const presentation={idle:['rest'],run:{clip:'skip',yaw:.73,strideHz:[1,1.5]},pointer:{head:'cap',chest:'stem'},turn:.3};
 for(const [name,newName] of [['head','cap'],['chest','stem'],['footL','shoe']]){
  gltf.scene.getObjectByName(name).name=newName;
  for(const clip of gltf.animations)for(const track of clip.tracks)if(track.name.startsWith(name+'.'))track.name=newName+track.name.slice(name.length);
 }
 gltf.animations.find(a=>a.name==='idle').name='rest';
 gltf.animations.find(a=>a.name==='lift').name='skip';
 const model=prepareCharacter(gltf,{presentation,bundled:true,url:'renamed.glb'});
 const motion=await CharacterMotion.load(model);
 motion.attach(new Scene(),new OrthographicCamera());
 try{
  const shoe=model.root.getObjectByName('shoe'),cap=model.root.getObjectByName('cap');
  const angles=[],head=cap.quaternion.clone();
  for(let i=0;i<70;i++){
   const context={sampledAtUptime:i/30,actor:{x:0,y:0,width:180,height:240},pointer:{x:i<20?176:90+16*i,y:158},interaction:{dragging:i>=20}};
   motion.contextChanged(context);motion.update(1/30,i*33,'idle',context);
   if(i===18)assert.ok(head.angleTo(cap.quaternion)>.10);
   if(i>36)angles.push(shoe.quaternion.clone());
  }
  assert.ok(angles.some(q=>angles[0].angleTo(q)>.25));
  assert.ok(Math.abs(model.root.rotation.y-.73)<.001);
 }finally{motion.dispose();model.dispose();}
});

test('scheduled clips leave quiet gaps, yield to input and never replay during waiting',()=>{
 const player=new CharacterAnimation(new Object3D(),['rest','look','stretch','type','ask'].map(name=>track(name)),{
  idle:['rest','look','stretch'],activities:{working:'type'},feedback:{waiting:'ask'},
  intervals:{look:[15,30],stretch:[45,90],type:[12,20]},
 },{random:()=>0});
 try{
  step(player,14);assert.equal(player.clip,'rest');
  step(player,1.5);assert.equal(player.clip,'look');
  step(player,1);assert.equal(player.clip,'rest');
  const changes=[];
  for(let i=0;i<35*30&&player.clip!=='stretch';i++){
   const before=player.clip;player.update(1/30);
   if(before!==player.clip)changes.push(player.clip);
  }
  assert.deepEqual(changes,['look','rest','stretch']);
  player.update(.05,true);assert.equal(player.clip,'rest');
  player.setActivity('waiting');assert.equal(player.clip,'ask');
  step(player,2);assert.equal(player.clip,'rest');
  step(player,60);assert.equal(player.clip,'rest');
  player.setActivity('working');assert.equal(player.clip,'type');
  step(player,3);assert.equal(player.clip,'rest');
  player.react('waiting');step(player,2);assert.equal(player.clip,'rest','feedback must not restart work');
  // Only neutral time counts: two 1 s clips and two .4 s fades precede the 12 s gap.
  let elapsed=5;
  while(player.clip==='rest'&&elapsed<16){player.update(1/30);elapsed+=1/30;}
  assert.equal(player.clip,'type');
  assert.ok(elapsed>=14.8&&elapsed<15.1,'work must resume after 12 quiet seconds');
  player.setActivity('idle');assert.equal(player.clip,'rest');
  for(let i=0;i<600;i++)player.update(.05,true);
  player.update(.05);assert.equal(player.clip,'rest');
 }finally{player.dispose();}
});

test('a released lift allows ambient clips to resume after the spring settles',async()=>{
 const {DragMotion}=await server.ssrLoadModule('/src/character/drag-run.ts');
 const player=new CharacterAnimation(new Object3D(),['stand','look','hold'].map(name=>track(name)),{
  idle:['stand','look'],intervals:{look:[15,15]},lift:'hold',
 });
 const drag=new DragMotion(undefined,player.liftDuration);
 const held={pointer:{x:90,y:120},interaction:{dragging:true}};
 const tick=context=>{
  drag.update(1/30,context);
  player.setDrag(drag.phase,drag.amount);
  player.update(1/30,!!context);
 };
 try{
  for(let i=0;i<30;i++)tick(held);
  for(let i=0;i<14*30;i++)tick();
  assert.equal(player.clip,'stand');
  for(let i=0;i<4*30&&player.clip==='stand';i++)tick();
  assert.equal(player.clip,'look');
 }finally{player.dispose();}
});

test('rapid work re-entry preserves the pose still fading out',()=>{
 const root=new Object3D();
 const rest=new AnimationClip('stand',1,[new NumberKeyframeTrack('.position[y]',[0,1],[0,0])]);
 const type=new AnimationClip('type',4,[new NumberKeyframeTrack('.position[y]',[0,2,4],[0,1,0])]);
 const player=new CharacterAnimation(root,[rest,type],{
  idle:['stand'],activities:{working:'type'},intervals:{type:[12,20]},
 });
 try{
  player.setActivity('working');step(player,2);
  player.setActivity('idle');player.update(.1);
  const before=root.position.y;
  assert.ok(before>.8);
  player.setActivity('working');
  assert.ok(Math.abs(root.position.y-before)<1e-5);
  step(player,2);assert.equal(player.clip,'stand');
 }finally{player.dispose();}
});

test('shipped quiet clips yield the held meal to activity, drag and lifecycle resets',async()=>{
 const m=await fromShipped(characterSource('builtin:whale-girl/maid',''));
 const motion=await CharacterMotion.load(m);
 motion.attach(new Scene(),new OrthographicCamera());
 const bowl=m.root.getObjectByName('supper').children;
 const eyes=m.root.getObjectByName('acting_iris').children[0];
 const weight=(part,name)=>part.morphTargetInfluences[part.morphTargetDictionary[name]];
 const served=()=>bowl.every(part=>weight(part,'Serve')>.99);
 const clear=()=>bowl.every(part=>weight(part,'Serve')===0);
 let activity='idle',time=0;
 const context={actor:{x:0,y:0,width:180,height:240},pointer:{x:172,y:167,hovering:false},interaction:{dragging:false}};
 const tick=(frames=1)=>{
  motion.contextChanged(context);
  for(let frame=0;frame<frames;frame++){
   motion.update(.1,time,activity,context);motion.view();time+=100;
  }
 };
 const change=next=>{activity=next;motion.setActivity(next,true);};
 const reach=name=>{
  // Advance the real scheduler, including all competing timers and fades.
  for(let i=0;i<6000;i++){
   tick();
   if(m.player.clip===name)return;
  }
  assert.fail('quiet clip did not arrive: '+name);
 };
 try{
  assert.ok(bowl.length&&clear());
  reach('fluke');tick(15);
  assert.ok(m.player.idleAccent);
  reach('rice');tick(23);
  assert.ok(served());
  // A pointer just outside the silhouette must not pull her off the bowl.
  for(const gaze of ['LookLeft','LookRight','LookUp','LookDown'])assert.ok(weight(eyes,gaze)<.001);
  context.interaction.dragging=true;tick(5);
  assert.ok(clear());assert.equal(m.player.clip,'idle');
  context.interaction.dragging=false;tick(15);
  assert.ok(clear());assert.equal(m.player.clip,'idle');
  reach('nap');tick(45);assert.ok(weight(eyes,'Blink')>.99);
  reach('idle');tick(6);assert.ok(weight(eyes,'Blink')<.01);
  reach('rice');tick(18);assert.ok(served());
  change('working');tick(5);
  assert.equal(m.player.clip,'working');assert.ok(clear());
  change('idle');tick(10);assert.equal(m.player.clip,'idle');assert.ok(clear());
  reach('rice');tick(18);assert.ok(served());
  reach('idle');assert.ok(clear());
  for(const quiet of [false,true]){
   reach('rice');tick(18);assert.ok(served());
   motion.rest(quiet);assert.ok(clear());assert.equal(m.player.clip,'idle');
   motion.rest(false);
  }
  reach('rice');tick(18);assert.ok(served());
 }finally{motion.dispose();m.dispose();}
 assert.ok(clear(),'releasing the model clears the prop');
});

test('Wardrobe posters follow each shipped variant and never replace imported models',()=>{
 for(const [key,folder] of [
  [defaultCharacterKey,'caelis-sage-v4'],
  ['builtin:caelis/star-witch','caelis-star-witch-v2'],
  ['builtin:caelis/berry-winter','caelis-berry-winter-v2'],
  ['builtin:caelis/sakura-tea','caelis-sakura-tea-v2'],
  ['builtin:whale-girl/maid','whale-girl-maid-v1'],
  ['builtin:ne10/prism','ne10-prism-v1'],
  ['builtin:ne10/sailor','ne10-sailor-v1'],
 ]){
  const {poster}=characterSource(key,'');
  assert.equal(poster,'/portraits/'+folder+'/poster.png');
  assert.equal(readFileSync('frontend/public'+poster).toString('ascii',1,4),'PNG');
 }
 assert.equal(characterSource('example.pack@1.0.0/character/old/static','/content/static.glb').poster,undefined);
});


test('pet keeps one decode slot through stale cleanup and only starts the latest selection',async()=>{
 const queue=modelQueue(),gate=Promise.withResolvers(),events=[];
 const first=queue.run(async signal=>{
  events.push('parse');
  await gate.promise;
  try{signal.throwIfAborted();}finally{events.push('dispose');}
 });
 const stale=assert.rejects(first,{name:'AbortError'});
 const skipped=assert.rejects(queue.run(async()=>events.push('skipped')),{name:'AbortError'});
 const last=queue.run(async()=>events.push('last'));
 await skipped;
 assert.deepEqual(events,['parse']);
 gate.resolve();
 await Promise.all([stale,last]);
 assert.deepEqual(events,['parse','dispose','last']);
});

test('wardrobe bursts settle once, cancellation drops timers and recovery takes a free slot',async t=>{
 t.mock.timers.enable({apis:['setTimeout']});
 const queue=modelQueue(),events=[];
 const select=name=>queue.run(async()=>events.push(name),true);
 const a=assert.rejects(select('a'),{name:'AbortError'});
 t.mock.timers.tick(60);
 const b=select('b');
 t.mock.timers.tick(60);
 assert.deepEqual(events,[]);
 t.mock.timers.tick(20);
 await Promise.all([a,b]);
 const c=assert.rejects(select('c'),{name:'AbortError'});
 queue.cancel();
 t.mock.timers.tick(1000);
 await c;
 await assert.rejects(queue.run(async()=>{throw Error('unavailable');}),/unavailable/);
 await queue.run(async()=>events.push('fallback'));
 assert.deepEqual(events,['b','fallback']);
});

test('unmount aborts a private read and discards even a ready waiter',async()=>{
 const queue=modelQueue(),gate=Promise.withResolvers();
 let loading;
 const active=queue.run(async signal=>{loading=signal;await gate.promise;signal.throwIfAborted();});
 const pending=queue.run(async()=>assert.fail('unexpected decode'));
 assert.ok(loading.aborted);
 queue.cancel();
 gate.resolve();
 await Promise.all([active,pending].map(p=>assert.rejects(p,{name:'AbortError'})));
});

test('shipped costume decodes exchange all layers without decoding a second body or face',async t=>{
 const live=await fromShipped(characterSource(defaultCharacterKey,''));
 t.after(()=>live.dispose());
 const body=live.root.getObjectByName('Caelis_body'),face=live.root.getObjectByName('Caelis_face');
 assert.ok(body&&face);
 const original=globalThis.fetch;
 t.mock.method(globalThis,'fetch',(url,options)=>typeof url==='string'&&url.startsWith('/models/')?
  Promise.resolve(new Response(readFileSync('frontend/dist'+url))):original(url,options));
 const actor=await loadCharacter(characterSource(defaultCharacterKey,''),new AbortController().signal);
 t.after(()=>actor.dispose());
 const shapes=root=>{
  const names=[];
  root.traverse(node=>{if(node.morphTargetInfluences?.length)names.push(node.morphTargetDictionary);});
  return names;
 };
 assert.ok(shapes(actor.root).length);
 assert.deepEqual(shapes(actor.root),shapes(live.root));
 assert.equal(actor.player.animates,live.player.animates);
 const signature=layer=>{
  const meshes=[];
  layer.traverse(m=>{if(m.isSkinnedMesh)meshes.push([m.material.name,m.geometry.attributes.position.count]);});
  return JSON.stringify(meshes);
 };
 const expected=new Map();
 assert.equal(wardrobe.size,20);
 const compatible=outfits.filter(k=>characterSource(k,'').base===live.base);
 assert.equal(compatible.length,4);
 assert.equal(isCostume('builtin:whale-girl/maid'),false);
 for(const id of compatible){
  const source=characterSource(id,'');
  const model=await loadCharacter(source,new AbortController().signal,'costume');
  expected.set(id,['Caelis_clothing','Caelis_accessories'].map(name=>signature(model.root.getObjectByName(name))));
  model.dispose();
  for(const slot of ['set','clothing','headwear'])assert.equal(readFileSync('frontend/public'+source.poster.replace('poster.png',slot+'.png')).toString('ascii',1,4),'PNG');
 }
 for(const bodyID of compatible)for(const headID of compatible){
  const key=lookKey(bodyID,headID);
  assert.ok(isCostume(key));
  if(bodyID!==headID){
   const {poster,headURL}=characterSource(key,'');
   assert.equal(headURL,characterSource(headID,'').headURL);
   const png=readFileSync('frontend/public'+poster);
   assert.deepEqual([png.readUInt32BE(16),png.readUInt32BE(20)],[128,128]);
  }
  const spare=await loadCharacter(characterSource(key,''),new AbortController().signal,'costume');
  try{
   for(const name of ['Caelis_body','Caelis_face'])assert.equal(spare.root.getObjectByName(name),undefined);
   const layers=['Caelis_clothing','Caelis_accessories'].map(name=>spare.root.getObjectByName(name));
   assert.deepEqual(layers.map(signature),[expected.get(bodyID)[0],expected.get(headID)[1]]);
   exchangeCostume(live.root,spare.root);
   for(const layer of layers)assert.equal(layer.parent,live.root);
   assert.equal(live.root.getObjectByName('Caelis_body'),body);
   assert.equal(live.root.getObjectByName('Caelis_face'),face);
  }finally{spare.dispose();}
 }
});

test('Ne10 keeps a planted foot near its screen position at different drag speeds and sizes',async()=>{
 for(const [look,speed,scale] of [['prism',120,1],['prism',242,1.4],['sailor',-320,.85]]){
  const actor=await fromShipped(characterSource('builtin:ne10/'+look,''));
  const motion=await CharacterMotion.load(actor);
  try{
   motion.attach(new Scene(),new OrthographicCamera());
   const foot=actor.root.getObjectByName('FootL'),samples=[];
   for(let i=0;i<100;i++){
    const x=speed*i/30*scale;
    const context={sampledAtUptime:1+i/30,interaction:{dragging:true},
     pointer:{x:x+90*scale,y:120,hovering:false},actor:{x,y:0,width:180*scale,height:240*scale}};
    motion.contextChanged(context);motion.update(1/30,i*1000/30,'idle',context);motion.view();
    if(i<30)continue;
    const p=foot.getWorldPosition(new Vector3()).multiplyScalar(240/2.8);
    samples.push({x:p.x+x/scale,y:p.y});
   }
   // Measure adjacent planted samples, excluding toe-off and heel strike.
   const contact=Math.min(...samples.map(p=>p.y))+.3;
   let pairs=0;
   for(let i=1;i<samples.length;i++){
    const a=samples[i-1],b=samples[i];
    if(Math.max(a.y,b.y)>contact)continue;
    pairs++;
    assert.ok(Math.abs(a.x-b.x)<1,look+' support drift at '+speed);
   }
   assert.ok(pairs>=4,look+' needs multiple contact samples');
  }finally{motion.dispose();actor.dispose();}
 }
});

test('a primary-only v8 wardrobe needs no actors table, but foreign sets require their base',async()=>{
 const {base,sets}=JSON.parse(readFileSync('resources/wardrobe.json'));
 const primary=Object.fromEntries(Object.entries(sets).filter(([,s])=>s.clothing.base===base.base));
 async function open(sets){
  const fixture=await createServer({configFile:false,root:'frontend',logLevel:'silent',
   server:{middlewareMode:true,ws:false,watch:null},optimizeDeps:{noDiscovery:true},
   plugins:[{name:'single-actor',enforce:'pre',load(id){
    if(id.endsWith('/resources/wardrobe.json'))return JSON.stringify({schema:1,base,sets});
   }}]});
  try{return await fixture.ssrLoadModule('/src/character/assets.ts');}
  finally{await fixture.close();}
 }
 const legacy=await open(primary);
 assert.equal(legacy.wardrobe.size,Object.keys(primary).length**2);
 for(const key of legacy.wardrobe.keys())assert.equal(legacy.characterSource(key,'').baseURL,base.model);
 await assert.rejects(open(sets),/Missing wardrobe actor/);
});

test('Ne10 brakes on the planted or incoming sole and steps through the turn into idle',async t=>{
 t.mock.method(globalThis,'fetch',async url=>new Response(readFileSync('frontend/dist'+url)));
 const scale=240/2.8;
 for(const look of ['prism','sailor']){
  const actor=await loadCharacter(characterSource('builtin:ne10/'+look,''),new AbortController().signal);
  const motion=await CharacterMotion.load(actor);
  try{
   motion.attach(new Scene(),new OrthographicCamera());
   const soles={L:[],R:[]};
   const position=name=>actor.root.getObjectByName(name).getWorldPosition(new Vector3());
   actor.root.getObjectByName('Caelis_clothing').traverse(mesh=>{
    if(!mesh.isSkinnedMesh)return;
    const {skinIndex,position}=mesh.geometry.attributes;
    for(let j=0;j<position.count;j++){
     if(position.getY(j)>.001)continue;
     const name=mesh.skeleton.bones[skinIndex.getX(j)].name;
     if(name==='FootL'||name==='FootR')soles[name.at(-1)].push({z:position.getZ(j),read:()=>
      mesh.getVertexPosition(j,new Vector3()).applyMatrix4(mesh.matrixWorld).multiplyScalar(scale)});
    }
   });
   // Track the same heel and toe through the turn, even as their screen order changes.
   for(const points of Object.values(soles))points.sort((a,b)=>a.z-b.z);
   const middle=points=>(points[0].read().x+points.at(-1).read().x)/2;
   const gap=points=>Math.min(...points.map(p=>p.read().y));
   const lowest=points=>points.map(({read})=>({read,start:read()})).sort((a,b)=>a.start.y-b.start.y).slice(0,6);
   // Natural 30 Hz samples on either side of toe-off, including a shorter
   // stride one frame before the left toe rolls off. Freeze the window
   // on release. Follow the same six vertices, even when the heel rolls.
   const releases=[[55,'L',false],[63,'R',false],[41,'R',true],[49,'L',true],[54,'L',false]];
   for(const [end,side,air] of releases)for(const speed of [242,-242]){
    motion.rest(false);
    const label=[look,end,speed].join(' '),sole=soles[side],other=soles[side==='L'?'R':'L'];
    let planted,previousHip,previousFeet,across,pivot;
    for(let i=0;i<=end+36;i++){
     const x=speed*Math.min(i,end)/30;
     const context={sampledAtUptime:1+i/30,interaction:{dragging:i<=end},
      pointer:{x:x+90,y:120,hovering:false},actor:{x,y:0,width:180,height:240}};
     motion.contextChanged(context);motion.update(1/30,i*1000/30,'idle',context);motion.view();
     if(i<end)continue;
     actor.root.updateMatrixWorld(true);
     const hip=position('Pelvis').multiplyScalar(scale);
     if(previousHip)assert.ok(hip.distanceTo(previousHip)<4,label+' hip jump');
     previousHip=hip;
     const feet=[middle(sole),middle(other)],j=i-end;
     const supportY=gap(sole),otherY=gap(other);
     if(j>=3)assert.ok(Math.abs(Math.min(supportY,otherY))<.6,label+' lost support at '+j);
     // Let the lifted shoe pass in projection while the body is still turning.
     const opposite=(side==='L'?1:-1)*feet[0]<0;
     if(j===0)across=opposite;
     if(Math.abs(feet[0]-feet[1])<10)assert.ok(Math.max(supportY,otherY)>6,label+' low crossover at '+j);
     if(across&&opposite)assert.ok(Math.abs(actor.root.rotation.y)>.2,label+' early turn at '+j);
     const limit=j>=23 ? .4 : 6.5;
     if(j>=6)assert.ok(feet.every((x,k)=>Math.abs(x-previousFeet[k])<limit),label+' foot snap at '+j);
     previousFeet=feet;
     // The second foot must carry the pivot without sliding under the first.
     if(j===8&&across)pivot=lowest(other)[0];
     if(pivot&&j<=16)assert.ok(pivot.read().distanceTo(pivot.start)<1.5,label+' pivot drift at '+j);
     // The knee must still bend towards the toes as the pelvis turns.
     for(const leg of ['L','R']){
      const knee=position('Shin'+leg),thigh=knee.clone().sub(position('Thigh'+leg));
      const forward=thigh.cross(position('Foot'+leg).sub(knee)).cross(new Vector3(0,1,0));
      const toe=actor.root.getObjectByName('Foot'+leg).getWorldDirection(new Vector3()).setY(0);
      assert.ok(forward.angleTo(toe)<Math.PI/4,label+' twisted knee '+leg+' at '+(i-end));
     }
     if(j===0){
      assert.ok(air?supportY>3:Math.abs(supportY)<.3,label+' release');
      assert.ok(otherY>7,label+' other shoe aloft');
     }else assert.equal(motion.response.support,side==='L'?1:-1,label+' support');
     if(!planted&&supportY<.35){
      planted=lowest(sole);
      assert.equal(planted.length,6);
     }
     if(j===3)assert.ok(planted,label+' touchdown');
     if(planted&&j<=8){
      const dx=Math.max(...planted.map(p=>Math.abs(p.read().x-p.start.x)));
      assert.ok(dx<(j<=7?1:3),label+' contact drift '+dx);
      if(j<=7)assert.ok(Math.abs(supportY)<.6,label+' lost contact');
     }
     if(j===11){
      assert.ok(supportY>1&&Math.abs(otherY)<.35,label+' weight transfer');
     }
     if(j>=23){
      assert.ok(Math.max(Math.abs(supportY),Math.abs(otherY))<.3,label+' both feet down');
      assert.ok(Math.abs(actor.root.rotation.y)<.01,label+' facing forward');
     }
    }
    assert.equal(motion.settlingDrag,false,label+' still settling');
   }
  }finally{motion.dispose();actor.dispose();}
 }
});

test('Ne10 loads four real parts and keeps a single animated actor when clothing changes',async t=>{
 const key='builtin:ne10/prism',source=characterSource(key,'');
 const sailor='builtin:ne10/sailor',uniform=characterSource(sailor,'');
 assert.equal(headwearKey(sailor),key);
 assert.equal(uniform.baseURL,source.baseURL);
 assert.equal(uniform.headURL,source.headURL);
 assert.notEqual(uniform.clothingURL,source.clothingURL);
 assert.notEqual(uniform.accessoriesURL,source.accessoriesURL);
 assert.deepEqual(uniform.presentation,source.presentation);
 for(const body of [key,sailor])for(const head of [key,sailor]){
  assert.equal(outfitKey(body,head),body);
  assert.deepEqual(characterSource(lookKey(body,head),''),characterSource(body,''));
 }
 const cross=lookKey(key,defaultCharacterKey);
 assert.ok(!wardrobe.has(cross));
 assert.throws(()=>characterSource(cross,'',{clothing:{id:key},headwear:{id:defaultCharacterKey}}),/Incompatible/);
 assert.equal(characterSource('example.pack@1.0.0/character/ne10/prism',source.url).base,undefined);
 const requests=[];
 t.mock.method(globalThis,'fetch',async url=>{
  assert.match(url,/^\/models\/ne10-[a-z0-9-]+\.glb$/);
  requests.push(url);
  return new Response(readFileSync('frontend/dist'+url));
 });
 const load=(source,mode)=>loadCharacter(source,new AbortController().signal,mode);
 const actor=await load(source);
 t.after(()=>actor.dispose());
 assert.deepEqual(requests,[source.baseURL,source.clothingURL,source.accessoriesURL,source.headURL]);
 assert.ok(!requests.includes(source.url));
 const motion=await CharacterMotion.load(actor);
 t.after(()=>motion.dispose());
 motion.attach(new Scene(),new OrthographicCamera());
 assert.equal(motion.responsiveInput,true);
 const find=name=>actor.root.getObjectByName(name);
 const hair=find('Ne10_hair'),body=find('Ne10_body'),hat=find('Caelis_accessories'),shirt=find('Caelis_clothing');
 const rig=hair.skeleton;
 assert.equal(rig.bones.length,95);
 const jewelry=shirt.getObjectByName('Accessories');
 assert.ok(body&&jewelry&&hat);
 let plate;
 jewelry.traverse(mesh=>{if(mesh.material?.name==='Acrylic')plate=mesh;});
 assert.ok(plate?.material.transparent&&plate.material.map?.image);
 assert.equal(plate.material.side,DoubleSide);
 const check=()=>{
  actor.root.traverse(mesh=>{if(mesh.isSkinnedMesh)assert.equal(mesh.skeleton,rig);});
  assert.equal(find('Ne10_hair'),hair);
  assert.equal(find('Ne10_body'),body);
 };
 check();
 const lid=find('LidsL').children.find(m=>m.morphTargetDictionary?.Blink!==undefined);
 assert.ok(lid);
 const tick=(n,context)=>{
  for(let i=0;i<n;i++){
   motion.update(1/30,i*1000/30,'idle',context);
   motion.view();
  }
 };
 let blink=0;
 for(let i=0;i<373;i++){
  tick(1);blink=Math.max(blink,lid.morphTargetInfluences[lid.morphTargetDictionary.Blink]);
 }
 assert.ok(blink>.9);
 assert.equal(motion.react('touch'),true);
 tick(10);
 const phase=actor.player.progress;
 requests.length=0;
 const spare=await load({...source,accessoriesURL:undefined},'costume');
 assert.deepEqual(requests,[source.clothingURL,source.headURL]);
 assert.ok(!spare.root.getObjectByName('Ne10_body'));
 motion.changeOutfit(spare);spare.dispose();
 check();
 assert.notEqual(find('Caelis_clothing'),shirt);
 assert.notEqual(find('Caelis_accessories'),hat);
 assert.equal(find('Accessories'),undefined);
 assert.equal(find('LidsL').children.includes(lid),true);
 assert.equal(actor.player.clip,'touch');
 assert.equal(actor.player.progress,phase);
 tick(2);
 assert.ok(actor.player.progress>phase);
 const complete=await load(source,'costume');
 motion.changeOutfit(complete);complete.dispose();
 check();assert.ok(find('Accessories'));

 // Swap the shipped clothing and its accessories in both directions mid-touch.
 const time=actor.player.progress;
 const scene=new Scene(),profile=characterProfile({shadowMap:{}},scene,actor.root,actor.referenceLighting);
 const hairMaterial=hair.material,lights=scene.children[0];
 for(const outfit of [uniform,source]){
  const old=find('Caelis_clothing');
  const cloth=old.getObjectByProperty('isSkinnedMesh',true);
  const depths=[];
  let disposed=0;
  old.traverse(o=>{
   if(!o.castShadow||!o.material?.map)return;
   // Both shipped fabrics are unlit. A shadow sampler shared with a later
   // untextured actor can upload their map again after disposal.
   assert.ok(o.customDepthMaterial?.isMeshDepthMaterial,o.name);
   depths.push(o);
   o.customDepthMaterial.addEventListener('dispose',()=>disposed++);
  });
  assert.ok(depths.length);
  const styled=cloth.material;
  requests.length=0;
  const next=await load(outfit,'costume');
  assert.deepEqual(requests,[outfit.clothingURL,outfit.accessoriesURL,source.headURL]);
  assert.ok(!next.root.getObjectByName('Ne10_body'));
  motion.changeOutfit(next);profile.refresh();
  assert.equal(hair.material,hairMaterial);
  assert.equal(scene.children[0],lights);
  assert.notEqual(cloth.material,styled);
  assert.equal(disposed,depths.length);
  assert.ok(depths.every(o=>!o.customDepthMaterial));
  next.dispose();
  check();
  assert.notEqual(find('Caelis_clothing'),old);
  assert.equal(find('Accessories')?.parent,find('Caelis_clothing'));
  const prints=[],plates=[];
  find('Caelis_clothing').traverse(o=>{
   if(o.material?.name==='Print'){
    const {width,height}=o.material.map.image;
    prints.push([width,height]);
   }
  });
  actor.root.traverse(o=>{if(o.material?.name==='Acrylic')plates.push(o);});
  assert.deepEqual(prints,outfit===uniform?[[1024,512],[2048,512]]:[[2048,2048]]);
  assert.equal(plates.length,outfit===uniform?0:1);
  assert.ok(find('LidsL').children.includes(lid));
  assert.equal(actor.player.clip,'touch');
  assert.equal(actor.player.progress,time);
 }
 profile.dispose();
 assert.equal(scene.children.length,0);
 assert.notEqual(hair.material,hairMaterial);
 assert.equal(hair.customDepthMaterial,undefined);

 // Press during the wave. The button edge must not seek to a different
 // wrist pose before the first rendered frame, even on a quick reversal.
 motion.rest(false);
 assert.ok(motion.react('greet'));
 tick(23);
 const wrist=()=>find('HandL').getWorldPosition(new Vector3());
 const up=wrist();
 const input=(i,x,interaction)=>({sampledAtUptime:2+i/30,interaction,
  pointer:{x,y:114,hovering:false},actor:{x:x-90,y:0,width:180,height:240}});
 const press=input(0,90,{pressing:true});
 motion.contextChanged(press);motion.view();
 assert.equal(actor.player.oneShot,false);
 assert.ok(wrist().distanceTo(up)<1e-5);
 tick(4,press);
 assert.ok(wrist().y>find('Chest').getWorldPosition(new Vector3()).y);
 // Measure the additive roll in each joint's own frame, excluding the
 // baked stride. The longer hem and pendant follow their supports later.
 const swinging=['SkyHemL','OpalHemL','Link','Pass'];
 const joints=[...swinging,'SkyTrainL','OpalTrainL'].map(find);
 const rotations=()=>joints.map(j=>j.quaternion.clone());
 const crosses=new Map();
 for(let i=0;i<60;i++){
  const drag=input(i+4,90+15*Math.min(i,60-i),{dragging:true});
  motion.contextChanged(drag);
  motion.update(1/30,0,'idle',drag);
  const keyed=rotations();
  motion.view();
  const posed=rotations();
  motion.view();
  assert.deepEqual(rotations(),posed);
  posed.forEach((q,k)=>{
   const local=keyed[k].invert().multiply(q);
   const name=joints[k].name;
   if(!swinging.includes(name))assert.ok(Math.abs(local.w-1)<1e-5,name);
   else if(!crosses.has(name)&&local.z>.001)crosses.set(name,i);
  });
  if(i===29)assert.ok(actor.root.rotation.y>0);
 }
 assert.ok(crosses.get('SkyHemL')<crosses.get('OpalHemL'),'upper hem leads the lining');
 assert.ok(crosses.get('Link')<crosses.get('Pass'),'chain leads the badge');
 assert.ok(actor.root.rotation.y<0);
 const released=input(64,90,{});
 motion.contextChanged(released);tick(2,released);
 assert.equal(motion.settlingDrag,true);
 tick(45,released);
 assert.equal(motion.settlingDrag,false);
 assert.ok(Math.abs(actor.root.rotation.y)<.01);
 // Hiding the pet in mid-swing must clear both displacement and velocity.
 for(let i=0;i<8;i++){
  const drag=input(112+i,90+15*i,{dragging:true});
  motion.contextChanged(drag);tick(1,drag);
 }
 assert.ok(motion.settlingDrag);
 motion.rest(true);motion.rest(false);
 motion.contextChanged();motion.update(1/30,0,'idle');
 const idle=rotations();
 motion.view();
 assert.deepEqual(rotations(),idle);
 check();
});
