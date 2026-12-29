import {after,test} from 'node:test';
import assert from 'node:assert/strict';
import {createServer} from 'vite';
import {readFileSync} from 'node:fs';
import {OrthographicCamera,Quaternion,Scene,Vector3} from 'three';
import {parseGLB} from './parse-glb.mjs';

const server=await createServer({server:{middlewareMode:true,ws:false},appType:'custom'});
after(()=>server.close());
const load=name=>server.ssrLoadModule('/src/character/'+name+'.ts');
const {characterSource,defaultCharacterKey:sage,isCostume}=await load('assets');
const witch=sage+'/star-witch',berry=sage+'/berry-winter',tea=sage+'/sakura-tea';
const {lateNight}=await load('local-time');
const {exchangeCostume,fitSageSleeves}=await load('costume');
const {NightRest}=await load('night-rest');
const {FacialAnimation}=await load('face');
const {CharacterMotion}=await load('character-motion');
const {installTransport}=await server.ssrLoadModule('/src/transport.ts');
const {prepareCharacter,releaseModel}=await load('load');
const preference=key=>({revision:6,key,selection:{character:key,avatar:'follow'},model:'',avatar:''});
const model=async key=>{
 const source=characterSource(key,'');
 return prepareCharacter(await parseGLB('frontend/public'+source.url),source);
};

test('late-night sleep window still follows local civil time',()=>{
 for(const [hour,expected] of [[19,false],[20,false],[22,false],[23,true],[0,true],[5,true],[6,false],[12,false]]){
  assert.equal(lateNight(hour),expected,`hour ${hour}`);
 }
});

test('visible quiet time gates drowsiness, waking resets it, reduced motion goes straight to a still pose',()=>{
 const nap=new NightRest();
 const tick=(second,hour=23,idle=true,quiet=false)=>nap.update(second*1000,hour,idle,quiet);
 for(let i=0;i<300;i++)assert.equal(tick(i,22),0);
 for(let i=300;i<=480;i++)assert.equal(tick(i),0);
 for(let i=481;i<488;i++)tick(i,0);
 assert.equal(tick(487.5,0),.5);
 for(let i=488;i<=495;i++)tick(i,0);
 assert.ok(nap.sleeping);
 assert.equal(tick(496,0,false),0);
 for(let i=497;i<760;i++)assert.equal(tick(i,0,false),0);
 for(let i=760;i<955;i++)assert.equal(tick(i,1,true,true),0);
 assert.equal(tick(955,1,true,true),1);
 assert.equal(tick(956,6),0);
 for(let i=957;i<1157;i++)tick(i,5);
 assert.ok(nap.sleeping);
 assert.ok(nap.wake());
 assert.equal(nap.wake(),false);
 for(let i=1157;i<1347;i++)tick(i);
 assert.ok(nap.depth>0);
 assert.equal(tick(3700),0,'a suspended window does not age into sleep');
 assert.equal(tick(1),0);
});

test('the raised-arm fit affects only the original cotton underarms and never accumulates',async()=>{
 for(const key of [sage,witch,berry,tea]){
  const actor=await model(key);
  try{
   const surfaces=[];
   actor.root.traverse(mesh=>{
    if(mesh.isSkinnedMesh){
     const p=mesh.geometry.attributes.position;
     surfaces.push({material:mesh.material.name,p,stock:p.array.slice()});
    }
   });
   fitSageSleeves(actor.root);
   let shifts=0;
   for(const {material,p,stock} of surfaces){
    if(Buffer.from(p.array.buffer,p.array.byteOffset,p.array.byteLength).equals(Buffer.from(stock.buffer)))continue;
    assert.equal(key,sage);
    assert.equal(material,'Caelis / garden cream cotton');
    for(let i=0;i<p.count;i++){
     const [x,y,z]=stock.subarray(3*i,3*i+3);
     const delta=Math.hypot(x-p.getX(i),y-p.getY(i),z-p.getZ(i));
     if(!delta)continue;
     assert.ok(delta<=.012001);
     assert.ok(Math.abs(Math.abs(x)-.162)<.11&&Math.abs(y-.905)<.115&&Math.abs(z+.016)<.155);
     shifts++;
    }
    const once=p.array.slice();
    fitSageSleeves(actor.root);
    assert.deepEqual(p.array,once);
   }
   assert.equal(shifts>0,key===sage);
  }finally{actor.dispose();}
 }
});

test('only registered Caelis rig variants can exchange layers in place',()=>{
 for(const key of [sage,witch,berry,tea])assert.ok(isCostume(key),key);
 for(const key of ['builtin:caelis/local-time','builtin:caelis/unknown','builtin:whale-girl/maid','other/caelis/berry-winter'])
  assert.equal(isCostume(key),false,key);
});

for(const outfit of [witch,berry,tea])test(`${outfit} keeps the face, hair, body, joints, morphs and original clips`,async()=>{
 const a=await model(sage),b=await model(outfit);
 try{
  const meshes=(root,part)=>{
   const result=[];
   root.getObjectByName(part).traverse(o=>{if(o.isSkinnedMesh)result.push(o);});
   assert.ok(result.length);
   return result;
  };
  for(const part of ['Caelis_face','Caelis_hair','Caelis_body']){
   const before=meshes(a.root,part),after=meshes(b.root,part);
   assert.equal(before.length,after.length);
   for(const [i,one] of before.entries()){
    const two=after[i];
    assert.equal(one.skeleton.bones.length,61);
    assert.deepEqual(one.skeleton.bones.map(b=>b.name),two.skeleton.bones.map(b=>b.name));
    assert.deepEqual(one.skeleton.boneInverses,two.skeleton.boneInverses);
    assert.ok(equalBuffer(one.geometry.index.array,two.geometry.index.array));
    for(const key of Object.keys(one.geometry.attributes)){
     assert.ok(equalBuffer(one.geometry.attributes[key].array,two.geometry.attributes[key].array),part+' '+key);
    }
    assert.deepEqual(one.morphTargetDictionary,two.morphTargetDictionary);
    for(const [key,targets] of Object.entries(one.geometry.morphAttributes)){
     targets.forEach((target,index)=>assert.ok(equalBuffer(target.array,two.geometry.morphAttributes[key][index].array),part+' morph '+index));
    }
   }
  }
  function equalBuffer(a,b){
   return Buffer.from(a.buffer,a.byteOffset,a.byteLength).equals(Buffer.from(b.buffer,b.byteOffset,b.byteLength));
  }
  const original=await parseGLB('frontend/public'+characterSource(sage,'').url);
  const dressed=await parseGLB('frontend/public'+characterSource(outfit,'').url);
  try{
   assert.equal(dressed.animations.length,5);
   for(const clip of original.animations){
    const copy=dressed.animations.find(c=>c.name===clip.name);
    assert.equal(copy.duration,clip.duration);
    assert.equal(copy.tracks.length,clip.tracks.length);
    for(const [i,track] of clip.tracks.entries()){
     assert.equal(track.name,copy.tracks[i].name);
     assert.ok(equalBuffer(track.times,copy.tracks[i].times));
     assert.ok(equalBuffer(track.values,copy.tracks[i].values));
    }
   }
   const fabrics=Array.from(dressed.parser.associations.keys()).filter(m=>m.map);
   assert.equal(new Set(fabrics.map(m=>m.map)).size,outfit===berry?3:2);
   for(const fabric of fabrics){
    const originalMap=fabric.map;
    fabric.map=null;
    assert.throws(()=>prepareCharacter(dressed,characterSource(outfit,'')),/Missing character fabric/);
    fabric.map=originalMap;
   }
  }finally{releaseModel(original.scene);releaseModel(dressed.scene);}
 }finally{a.dispose();b.dispose();}
});

test('an incompatible replacement never detaches a live layer or changes its rig',async()=>{
 const a=await model(sage),b=await model(witch);
 try{
  const skeleton=b.root.getObjectByName('Caelis_hair').skeleton;
  const saved=a.root.userData;
  const layers=[...a.root.children],other=[...b.root.children];
  skeleton.boneInverses.at(-1).elements[12]+=.001;
  assert.throws(()=>exchangeCostume(a.root,b.root),/Incompatible bind pose/);
  assert.equal(a.root.userData,saved);
  for(const [root,original] of [[a.root,layers],[b.root,other]]){
   assert.equal(root.children.length,original.length);
   original.forEach((child,i)=>assert.equal(root.children[i],child));
  }
 }finally{a.dispose();b.dispose();}
});

function face(root,name){
 let weight=0;
 root.traverse(mesh=>{
  const index=mesh.morphTargetDictionary?.[name];
  if(index!==undefined)weight=Math.max(weight,mesh.morphTargetInfluences[index]);
 });
 return weight;
}
test('the star pupils stay visible through the slow part of falling asleep',async()=>{
 const character=await model(witch);
 try{
  const face=new FacialAnimation(character.root,()=>.86);
  const state={activity:'idle',progress:0},rest=new NightRest();
  let longest=0,partial=0;
  for(let k=0;k<=195*30;k++){
   const depth=rest.update(k*1000/30,23,true,false);
   if(k<180*30)continue;
   face.update(1/30,state,undefined,depth);
   const amount=face.weights.blinkLeft;
   // In the middle of the stock blink the iris recedes behind the face.
   // Pass through this interval at blink speed, never hold a partial iris.
   partial=amount>.36&&amount<.65?partial+1:0;
   longest=Math.max(longest,partial);
   if(k===187*30)assert.ok(amount>.1&&amount<.3);
  }
  assert.ok(longest<=3);
  assert.ok(face.weights.blinkLeft>.99);
  for(let i=0;i<18;i++)face.update(1/30,state);
  assert.ok(face.weights.blinkLeft<.1);
 }finally{character.dispose();}
});

function propFixture(t){
 const plane=readFileSync('frontend/public/models/xiaoai-paper-plane.glb');
 const original={window:globalThis.window,fetch:globalThis.fetch,Request:globalThis.Request,ProgressEvent:globalThis.ProgressEvent};
 const calls=[];
 globalThis.window=new EventTarget();
 globalThis.Request=class extends original.Request{
  constructor(input,options){super(typeof input==='string'&&input.startsWith('/')?'http://fixture.test'+input:input,options);}
 };
 globalThis.fetch=async(request,...args)=>{
  const url=typeof request==='string'?request:request.url;
  if(url.startsWith('blob:'))return original.fetch(request,...args);
  assert.equal(url,'http://fixture.test/models/xiaoai-paper-plane.glb');
  return new Response(plane);
 };
 globalThis.ProgressEvent??=class {constructor(type,init){Object.assign(this,{type},init);}};
 const launch=Promise.withResolvers();
 installTransport(async(_service,method,args)=>{
  calls.push([method,...args]);
  if(method==='LaunchPlane')return launch.promise;
 });
 t.after(()=>{
  for(const [key,value] of Object.entries(original)){
   if(value===undefined)delete globalThis[key];else globalThis[key]=value;
  }
  installTransport(undefined);
 });
 return {calls,launch};
}

function seedMotion(t){
 // Constant random numbers also give different bones the same Three UUID.
 let seed=42;
 t.mock.method(Math,'random',()=>((seed=(Math.imul(seed,1664525)+1013904223)>>>0)/0x100000000));
}

test('outfits continue the live clip, face, gesture, gaze and stride at the same phase',async t=>{
 const {calls}=propFixture(t);
 seedMotion(t);
 for(const state of ['idle','working','waiting','wave','drag','sleep','feedback','quiet','drowsy','dreaming']){
  const a=await model(sage),b=await model(witch),motion=await CharacterMotion.load(a);
  try{
   const scene=new Scene();
   motion.attach(scene,new OrthographicCamera());
   assert.equal(scene.children.length,1);
   // Mesh UUIDs also consume Math.random. Schedule the spontaneous blink
   // on the face itself, after the 63 sleep and 30 wake samples (3.1 s).
   t.mock.method(motion.rig.face,'random',()=>.8);
   motion.rest(state==='quiet');
   const activity=['working','waiting','dreaming'].includes(state)?state:'idle';
   motion.setActivity(activity,true);
   if(state==='wave')motion.preview('near','wave',activity);
   if(state==='feedback')motion.react('celebrate');
   const depth=state==='sleep'||state==='quiet'?1:state==='drowsy'?.5:0;
   let context;
   for(let frame=1;frame<=(state==='feedback'?18:state==='working'?94:state==='wave'?28:state==='quiet'?1:63);frame++){
    if(state==='drag')context={actor:{width:180},pointer:{x:frame*20,y:0},sampledAtUptime:frame/30,interaction:{dragging:true}};
    motion.contextChanged(context);
    motion.update(1/30,frame*1000/30,activity,context,depth);motion.view();
   }
   const skeleton=a.root.getObjectByName('Caelis_hair').skeleton;
   const pose=()=>{
    a.root.updateMatrixWorld(true);skeleton.update();
    return {clip:a.player.clip,feedback:a.player.feedback,progress:a.player.progress,
     matrices:[...skeleton.boneMatrices],face:['blinkLeft','mouthSmile','mouthRound','eyeSmile','browRaised','eyeFocused'].map(n=>face(a.root,n))};
   };
   const before=pose();
   const assertLayers=(current,incoming)=>{
    const clothing=incoming.root.getObjectByName('Caelis_clothing');
    const accessories=incoming.root.getObjectByName('Caelis_accessories');
    motion.changeOutfit(incoming);motion.view();
    for(const piece of [clothing,accessories]){
     assert.equal(piece.parent,current.root);
     piece.traverse(mesh=>{if(mesh.isSkinnedMesh)assert.equal(mesh.skeleton,skeleton);});
    }
    assert.deepEqual(pose(),before,state);
   };
   assertLayers(a,b);
   for(const key of [berry,tea,sage]){
    const next=await model(key);
    try{assertLayers(a,next);}finally{next.dispose();}
    if(depth===1)assert.ok(face(a.root,'blinkLeft')>.99,state);
   }
   if(state==='quiet')motion.rest(true);
   for(let i=0;i<30;i++)motion.update(1/30,4000+i*1000/30,activity,context,0);
   if(depth)assert.ok(face(a.root,'blinkLeft')<.1,`natural wake from ${state}`);
  }finally{motion.dispose();a.dispose();b.dispose();}
 }
 assert.deepEqual(calls,[]);
});

test('switching outfits preserves an in-flight prop request and its original receipt',async t=>{
 const {calls,launch}=propFixture(t);
 const a=await model(sage),b=await model(witch),motion=await CharacterMotion.load(a);
 const scene=new Scene(),camera=new OrthographicCamera(-1.05,1.05,2.29,-.51,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 try{
  motion.attach(scene,camera);
  const plane=scene.children[0];
  motion.preview('idle','plane_play','idle');
  for(let i=0;i<70;i++)motion.update(1/30,i*33,'idle');
  assert.equal(calls.length,1);
  const [request]=calls;assert.equal(request[0],'LaunchPlane');
  motion.changeOutfit(b);
  for(const key of [berry,tea]){
   const next=await model(key);
   try{motion.changeOutfit(next);}finally{next.dispose();}
  }
  assert.equal(scene.children.length,1);assert.equal(scene.children[0],plane);
  launch.resolve(true);
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[request]);
  motion.setActivity('working',true);
  assert.deepEqual(calls,[request,['FinishPlane',request[1],false]]);
 }finally{motion.dispose();a.dispose();b.dispose();}
 assert.equal(scene.children.length,0);assert.equal(calls.length,2);
});

test('a standing feedback crossfade keeps the drawn thinking pose until the next tick',async t=>{
 propFixture(t);
 seedMotion(t);
 for(const key of [sage,witch,berry,tea]){
  const actor=await model(key),motion=await CharacterMotion.load(actor);
  try{
   const camera=new OrthographicCamera(-1.05,1.05,2.8*196/240,-2.8*44/240,.1,20);
   camera.position.z=5;camera.updateMatrixWorld();
   motion.attach(new Scene(),camera);motion.rest(false);motion.setActivity('working',true);
   let frame=0,activity='working';
   const tick=()=>{motion.update(1/30,++frame*1000/30,activity);motion.view();};
   const point=name=>actor.root.getObjectByName(name).getWorldPosition(new Vector3());
   const wrist=()=>point('handR').project(camera).multiply(new Vector3(90,120,0));
   const axis=()=>actor.root.getObjectByName('handR').localToWorld(new Vector3(0,1,0)).sub(point('handR'));
   const changed=action=>{
    const before=['head','upper_armR','forearmR','handR'].map(point);
    action();motion.view();
    assert.deepEqual(['head','upper_armR','forearmR','handR'].map(point),before,'no bind pose flash between ticks');
   };
   while(frame<122)tick();
   assert.ok(point('handR').y>1,'hand has reached cheek');
   changed(()=>motion.setActivity(activity='idle',true));
   while(frame<126)tick();
   changed(()=>assert.equal(motion.react('celebrate'),true));
   assert.equal(actor.player.feedback,'celebrate');
   const initial=wrist();
   let previous=initial,direction=axis();
   for(let i=0;i<24;i++){
    tick();
    const current=wrist();
    assert.ok(previous.distanceTo(current)<7,`wrist moved ${previous.distanceTo(current)} px on frame ${frame}`);
    assert.ok(direction.angleTo(axis())<Math.PI/6,`palm snapped on frame ${frame}`);
    previous=current;direction=axis();
   }
   assert.ok(initial.distanceTo(previous)>20,'the authored celebration takes over');
  }finally{motion.dispose();actor.dispose();}
 }
});

test('Caelis carries a greeting through work and a forced redraw into sleep',async t=>{
 propFixture(t);
 seedMotion(t);
 for(const {id,key} of caelisOutfits())await t.test(id,async()=>{
  const actor=await model(key),motion=await CharacterMotion.load(actor);
  try{
   const camera=new OrthographicCamera(-1.05,1.05,2.8*196/240,-2.8*44/240,.1,20);
   camera.position.z=5;camera.updateMatrixWorld();
   motion.attach(new Scene(),camera);motion.rest(false);
   let frame=0,activity='idle',context;
   const tick=()=>{motion.update(1/30,++frame*1000/30,activity,context);motion.view();};
   const position=bone=>actor.root.getObjectByName(bone).getWorldPosition(new Vector3());
   const rotation=bone=>actor.root.getObjectByName(bone).getWorldQuaternion(new Quaternion()).normalize();
   const pose=()=>['head','handL','handR'].flatMap(bone=>[rotation(bone),position(bone)]);
   const change=next=>{
    const before=pose();
    motion.setActivity(activity=next,next!=='dreaming'&&!context?.interaction.dragging);motion.view();
    assert.deepEqual(pose(),before,'the host redraw must keep the last composed pose');
   };
   const settle=()=>{
    for(let i=0;i<16;i++){
     const head=rotation('head'),wrist=position('handR');
     tick();
     assert.ok(head.angleTo(rotation('head'))<.07,'head should follow the outgoing gesture');
     assert.ok(wrist.distanceTo(position('handR'))*240/2.8<8,'no wrist snap');
    }
   };
   // Exercise a greeting during a weight shift as well as a neutral dwell.
   if(key===berry){
    motion.preview('idle','weight_shift','idle');
    for(let i=0;i<48;i++)tick();
   }
   context={activeWindow:{frame:null},actor:{x:0,y:0,width:180,height:240},pointer:{x:119,y:148,hovering:true},interaction:{}};
   motion.contextChanged(context);
   settle();
   for(let i=0;i<22;i++)tick();
   assert.ok(position('handL').y>1,'dwell raises the greeting hand');
   change('working');settle();
   context=undefined;motion.contextChanged();
   for(let i=0;i<86;i++)tick();
   assert.ok(position('handR').y>1,'reached the thinking pose');
   change('dreaming');
   assert.equal(actor.player.clip,'idle','the mixer has already left work');
   assert.equal(motion.react('nod'),false);
   settle();
   assert.ok(position('handR').y<.8,'hand descends into sleep');
   change('waiting');
   for(let i=0;i<85;i++)tick();
   assert.ok(position('handL').x>.36,'offering the palm after attention');
   change('working');settle();
   // Two host events before a tick must not consume the newer feedback.
   change('dreaming');change('idle');
   assert.ok(motion.react('celebrate'));tick();
   assert.equal(actor.player.feedback,'celebrate');
  }finally{motion.dispose();actor.dispose();}
 });
});

test('Caelis eases a running reversal and a drop even when activity changes on pickup',async t=>{
 propFixture(t);
 seedMotion(t);
 const actor=await model(berry),motion=await CharacterMotion.load(actor);
 try{
  motion.attach(new Scene(),new OrthographicCamera());motion.rest(false);
  assert.ok(motion.react('celebrate'));
  for(let i=0;i<23;i++)motion.update(1/30,i*1000/30,'idle');
  const hand=()=>actor.root.getObjectByName('handR').getWorldQuaternion(new Quaternion()).normalize();
  const raised=hand();
  let previous=actor.root.quaternion.clone(),sample=-1,context;
  for(let i=0;i<90;i++){
   const next=Math.floor(i*8/30);
   if(next!==sample){
    sample=next;
    context={sampledAtUptime:1+sample/8,actor:{x:0,y:0,width:180,height:240},
     pointer:{x:60*Math.min(sample,16-sample),y:112},interaction:{dragging:sample<16}};
    motion.contextChanged(context);
   }
   if(i===0){
    motion.setActivity('working',false);motion.view();
    assert.equal(actor.player.oneShot,false,'the celebration stops immediately');
    assert.equal(actor.player.clip,'working');
    assert.ok(raised.angleTo(hand())<.001,'the activity redraw during pickup retains the hand');
   }
   motion.update(1/30,1000+i*1000/30,'working',context);motion.view();
   const turn=actor.root.quaternion;
   assert.ok(turn.angleTo(previous)<(i<60 ? .32 : .22),'ease through reversal and release');
   previous=turn.clone();
   if(i===26)assert.ok(turn.y>.45,'follow the drag to the right');
   if(i===57)assert.ok(turn.y<-.45,'follow the drag back to the left');
  }
  assert.ok(previous.angleTo(new Quaternion())<.005,'return to the standing pose');
  assert.equal(actor.player.clip,'working');
 }finally{motion.dispose();actor.dispose();}
});

function caelisOutfits(){
 const pack=JSON.parse(readFileSync('resources/character-pack.json','utf8'));
 return pack.characters.find(c=>c.id===pack.defaultCharacter).variants.map(({id})=>({
  id,key:id===pack.defaultVariant?sage:sage+'/'+id,
 }));
}

const digits=['index','middle','ring','pinky'];
function handPose(root,side){
 const at=name=>root.getObjectByName(name+side).getWorldPosition(new Vector3());
 const wrist=at('hand'),axis=at('middle01').sub(wrist).normalize();
 const normal=axis.clone().cross(at('index01').sub(at('pinky01'))).normalize().multiplyScalar(side==='L'?1:-1);
 const arm=wrist.sub(at('forearm')),bend=axis.angleTo(arm);
 const elbow=at('forearm').sub(at('upper_arm')).angleTo(arm);
 const fingers=digits.map(name=>at(name+'03').sub(at(name+'01')).normalize());
 const thumb=at('thumb02').sub(at('middle01')).normalize();
 return {normal,bend,elbow,fingers,thumb};
}

test('the greeting, invitation and celebration turn the palms without flattening the wrist',async t=>{
 propFixture(t);
 seedMotion(t);
 for(const {id,key} of caelisOutfits())await t.test(id,async()=>{
  const actor=await model(key);
  const motion=await CharacterMotion.load(actor);
  try{
   const camera=new OrthographicCamera(-1.05,1.05,2.8*196/240,-2.8*44/240,.1,20);
   camera.position.z=5;camera.updateMatrixWorld();
   motion.attach(new Scene(),camera);
   function play(name,frames){
    motion.rest(false);motion.setActivity('idle',true);
    if(name==='celebrate')assert.equal(motion.react(name),true);
    else if(name!=='idle')motion.preview('near',name,'idle');
    for(let i=1;i<=frames;i++){
     motion.update(1/30,i*1000/30,'idle');motion.view();
     if(name==='ask')assert.ok(hand('L').normal.z>0,'the offered palm turns through the front');
    }
   }
   const hand=side=>handPose(actor.root,side);
   // Independently check the sign against the actual finger curl on each hand.
   const {HandPoseLayer}=await load('hand-pose');
   const fingers=new HandPoseLayer(actor.root);
   fingers.capture();
   for(const side of ['L','R']){
    fingers.preview('open');
    const open=hand(side);
    fingers.preview('softGrip');
    const grip=hand(side);
    for(const [i,finger] of grip.fingers.entries()){
     const curl=finger.sub(open.fingers[i]);
     const minimum=digits[i]==='middle' ? .35 : .2;
     assert.ok(curl.dot(open.normal)>minimum,side+' '+digits[i]+' closes towards the palm');
    }
   }
   fingers.restore();
   play('idle',33);
   for(const side of ['L','R']){
    const {thumb,bend,elbow}=hand(side);
    assert.ok(elbow>.14&&elbow<.27,'a slight bend in the resting arm');
    assert.ok(thumb.y>0&&bend<Math.PI/15,'the resting hand continues the forearm');
   }
   play('wave',31);
   const wave=hand('L');
   assert.ok(wave.normal.z>.75,'the palm faces the viewer through the wave');
   play('ask',44);
   const ask=hand('L');
   const skin=actor.root.getObjectByName('Caelis_body').children.find(m=>m.material.name==='Caelis / soft hand skin');
   const volume=side=>skin.morphTargetInfluences[skin.morphTargetDictionary['wristVolume'+side]];
   assert.ok(volume('L')>.4&&volume('L')<.55&&volume('R')<.2,'support follows the turning wrist');
   assert.ok(ask.normal.y>.8,'the offered hand faces up');
   for(const {bend,fingers,normal} of [wave,ask]){
    assert.ok(bend<Math.PI/10,'the wrist follows the forearm');
    assert.ok(fingers.every(finger=>Math.abs(finger.dot(normal))<.23),'the open fingers follow the palm');
   }
   play('celebrate',25);
   for(const side of ['L','R']){
    const {normal,thumb,bend}=hand(side);
    assert.ok(normal.z>.7&&thumb.y>0,'both thumbs turn up with the open palms');
    assert.ok(bend<Math.PI/12);
   }
  }finally{motion.dispose();actor.dispose();}
 });
});

test('interrupting the paper plane or wave keeps the hand continuous into a drag',async t=>{
 propFixture(t);seedMotion(t);
 const {transitionEpisodes,transitionTake}=await import('../art/caelis/star-witch/transitions.js');
 for(const {id,key} of caelisOutfits())await t.test(id,async()=>{
  for(const [take,side] of [['toss-drag','R'],['wave-drop','L']]){
   const actor=await model(key),motion=await CharacterMotion.load(actor);
   try{
    const scene=new Scene(),camera=new OrthographicCamera(-1.05,1.05,2.8*196/240,-2.8*44/240,.1,20);
    camera.position.z=5;camera.updateMatrixWorld();
    motion.attach(scene,camera);motion.rest(false);
    const plane=scene.children[0],advance=transitionTake(take,motion);
    const wrist=actor.root.getObjectByName('hand'+side);
    let previous,previousLocal;
    const [,duration]=transitionEpisodes.find(([name])=>name===take);
    for(let i=1;i<=duration*30;i++){
     advance(i);motion.view();
     if(take==='toss-drag'&&i===60){
      assert.ok(plane.visible);
      assert.ok(handPose(actor.root,side).normal.y>.75,'the plane hovers over the upturned palm');
     }
     if(take==='toss-drag'&&i===63)assert.equal(plane.visible,false);
     const q=actor.root.getWorldQuaternion(new Quaternion()).invert().multiply(wrist.getWorldQuaternion(new Quaternion()));
     if(previous){
      assert.ok(previous.angleTo(q)<Math.PI/6,`${take} palm flipped on frame ${i}`);
      assert.ok(previousLocal.angleTo(wrist.quaternion)<Math.PI/9,`${take} wrist snapped on frame ${i}`);
     }
     previous=q;previousLocal=wrist.quaternion.clone();
    }
   }finally{motion.dispose();actor.dispose();}
  }
 });
});

test('working near a moving pointer keeps the right fingers and cuff clear of the jaw',async t=>{
 propFixture(t);
 const {transitionTake}=await import('../art/caelis/star-witch/transitions.js');
 const takes={'wake-work':[122,136,176,203],'work-turn':[84,85,86,87,88,89,145,299]};
 for(const {id,key} of caelisOutfits())for(const [take,frames] of Object.entries(takes))await t.test(id+' '+take,async()=>{
  const actor=await model(key),motion=await CharacterMotion.load(actor);
  try{
   const camera=new OrthographicCamera(-1.05,1.05,2.8*196/240,-2.8*44/240,.1,20);
   camera.position.z=5;camera.updateMatrixWorld();
   motion.attach(new Scene(),camera);motion.rest(false);
   const advance=transitionTake(take,motion);
   // Check separating planes against the skinned vertices, including view
   // morphs. The cuff sits further back under the jaw than the fingertips.
   function extent(part,axis){
    const face=part==='Caelis_face',v=new Vector3();
    let edge=-Infinity;
    actor.root.getObjectByName(part).traverse(mesh=>{
     if(!mesh.isSkinnedMesh||face&&mesh.material.name!=='Peach blush gradient')return;
     const p=mesh.geometry.attributes.position;
     for(let i=0;i<p.count;i++){
      // The shared right forearm, hand and cuff in bind space.
      if(!face&&(p.getX(i)>-.305||p.getY(i)<.6))continue;
      mesh.getVertexPosition(i,v).applyMatrix4(mesh.matrixWorld);
      edge=Math.max(edge,v.dot(axis));
     }
    });
    assert.ok(Number.isFinite(edge),part);
    return edge;
   }
   for(let i=1;i<=frames.at(-1);i++){
    advance(i);motion.view();
    if(!frames.includes(i))continue;
    actor.root.updateMatrixWorld(true);
    for(const [part,axis] of [['Caelis_body',new Vector3(.3,1,-.3)],['Caelis_clothing',new Vector3(.3,1,-.1)]]){
     axis.normalize();
     const gap=-extent('Caelis_face',axis.clone().negate())-extent(part,axis);
     assert.ok(gap>0,`${part} crossed the cheek plane on frame ${i} (gap ${gap})`);
     if(part==='Caelis_body'&&(i===136||i===86))assert.ok(gap<.04,'keep the thinking hand near the cheek');
    }
   }
  }finally{motion.dispose();actor.dispose();}
 });
});

test('Caelis glances before turning, holds gaze through a change and settles without overshoot',async t=>{
 propFixture(t);seedMotion(t);
 const actor=await model(sage),{root}=actor,motion=await CharacterMotion.load(actor);
 const camera=new OrthographicCamera(-1.05,1.05,2.29,-.51,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 try{
  const layers=root.getObjectByName('Caelis_face').children;
  const eye=layers.find(m=>m.material.name==='Amber iris gradient');
  const star=layers.find(m=>m.material.name==='Cream star reflections');
  const read=(m,k)=>m.morphTargetInfluences[m.morphTargetDictionary[k]];
  const head=root.getObjectByName('head'),bind=head.getWorldQuaternion(new Quaternion()).invert();
  const yaw=()=>new Vector3(0,0,1).applyQuaternion(head.getWorldQuaternion(new Quaternion()).multiply(bind)).x;
  motion.attach(new Scene(),camera);motion.rest(false);
  let frame=0;
  function step(x,y=478,hovering=false){
   const c=x===undefined?undefined:{actor:{x:400,y:310,width:180,height:240},pointer:{x,y,hovering},activeWindow:{frame:null},interaction:{}};
   motion.contextChanged(c);motion.update(1/30,++frame*1000/30,'idle',c);motion.view();
   const dx=read(eye,'gazeX'),dy=read(eye,'gazeY');
   assert.equal(dx,read(star,'gazeX'));assert.equal(dy,read(star,'gazeY'));
   assert.ok(Math.hypot(dx,dy)<=1.00001);
   return dx;
  }
  // Beside the silhouette the iris moves while the head stays still.
  for(let i=0;i<12;i++)step(564);
  assert.ok(read(eye,'gazeX')>.95&&Math.abs(yaw())<.005);
  const before=read(eye,'gazeX');
  for(const {key} of caelisOutfits()){
   const next=await model(key);
   try{motion.changeOutfit(next);motion.view();assert.equal(read(eye,'gazeX'),before);}
   finally{next.dispose();}
  }
  let last=before;
  for(let i=0;i<10;i++){
   const x=step(920);
   assert.ok(x>=0&&x<last&&last-x<.4);
   last=x;
  }
  assert.ok(last<.001);
  for(let i=0;i<12;i++)step(422,539);
  assert.ok(read(eye,'gazeX')<-.6&&read(eye,'gazeY')>.4);
  motion.rest(false);
  step(552,478,true);const early=step(552,478,true),turn=yaw();
  for(let i=0;i<4;i++)step(552,478,true);
  assert.ok(early>.5&&turn>0&&turn<.4*yaw(),'iris leads the visible turn');
  for(let i=0;i<3;i++)step(552,478,true);
  assert.ok(read(eye,'blinkLeft')>.99&&read(eye,'gazeX')===0);
  motion.rest(true);
  for(const activity of ['idle','working','dreaming','waiting']){
   motion.setActivity(activity,false);
   for(let i=0;i<10;i++){
    motion.update(.05,++frame*50,activity,{actor:{x:400,y:310,width:180,height:240},pointer:{x:550,y:515,hovering:true},interaction:{}});
    motion.view();
    assert.equal(read(eye,'gazeX'),0);assert.equal(read(eye,'gazeY'),0);
    for(const side of ['L','R'])assert.ok(handPose(root,side).bend<.15,'the quiet clip must keep the wrist relaxed');
   }
  }
 }finally{motion.dispose();actor.dispose();}
});

test('Caelis eye layers stay inside their travel and fade under the lids and in profile',async()=>{
 const actor=await model(berry);
 try{
  const {root}=actor,face=new FacialAnimation(root,()=>.8);
  const eye=root.getObjectByName('Caelis_face').children.find(m=>m.material.name==='Amber iris gradient');
  const gain=()=>eye.morphTargetInfluences[eye.morphTargetDictionary.gazeX];
  const delta=eye.geometry.morphAttributes.position[eye.morphTargetDictionary.gazeX];
  let peak=0;
  for(let i=0;i<delta.count;i++){
   const x=delta.getX(i);
   if(eye.geometry.attributes.position.getY(i)<1.25)assert.ok(Math.abs(x)<.0003);
   peak=Math.max(peak,x);
  }
  assert.ok(peak>.015&&peak<.02);
  const tick=(activity='idle',depth=0)=>{
   for(let i=0;i<30;i++)face.update(1/30,{activity,progress:0},undefined,depth,{x:1,y:0});
   face.view(0);return gain();
  };
  assert.equal(tick(),1);face.view(1.1);assert.equal(gain(),0);
  face.view(0);assert.equal(gain(),1,'view readback is idempotent');
  const focused=tick('working');
  assert.ok(focused>0&&focused<.25);
  face.rest();face.preview('joy');assert.equal(tick(),0);
  face.rest();assert.equal(tick('idle',.7),0);
  face.rest();assert.equal(tick('dreaming'),0);
  face.rest();face.view(0);assert.equal(gain(),0);
 }finally{actor.dispose();}
});

// The skirt flares down and forward. Project the skinned cuff, fingers
// and skirt flank on a separating axis in actor space, on both sides.
function skirtClearance(root){
 root.updateMatrixWorld(true);
 const v=new Vector3(),inverse=root.matrixWorld.clone().invert();
 const edges=[{arm:Infinity,skirt:-Infinity},{arm:Infinity,skirt:-Infinity}];
 for(const part of ['Caelis_body','Caelis_clothing'])root.getObjectByName(part).traverse(mesh=>{
  if(!mesh.isSkinnedMesh)return;
  const {position,skinWeight,skinIndex}=mesh.geometry.attributes;
  const armBones=mesh.skeleton.bones.map(b=>/^(upper_arm|forearm|hand|thumb|index|middle|ring|pinky)/.test(b.name));
  for(let i=0;i<position.count;i++){
   let arm=false;
   for(let j=0;j<4;j++)if(skinWeight.getComponent(i,j)>0&&armBones[skinIndex.getComponent(i,j)])arm=true;
   const x=position.getX(i),y=position.getY(i);
   if(arm?Math.abs(x)<.32:part==='Caelis_body'||y>.76||y<.44)continue;
   mesh.getVertexPosition(i,v).applyMatrix4(mesh.matrixWorld).applyMatrix4(inverse);
   if(v.y>.73||v.y<.48)continue;
   const edge=edges[Number(x>0)],projection=Math.sign(x)*v.x+.39*v.z+.65*v.y;
   if(arm)edge.arm=Math.min(edge.arm,projection);
   else edge.skirt=Math.max(edge.skirt,projection);
  }
 });
 for(const {arm,skirt} of edges)assert.ok(Number.isFinite(arm-skirt)&&arm>skirt,`skirt clearance ${arm-skirt}`);
}

test('wardrobe and pet settle on the same close, soft arm chain',async t=>{
 propFixture(t);
 const {PoseLayer}=await load('behavior');
 for(const {id,key} of caelisOutfits())await t.test(id,async()=>{
  const preview=await model(key),actor=await model(key),motion=await CharacterMotion.load(actor);
  try{
   fitSageSleeves(preview.root);
   new PoseLayer(preview.root).settle();
   motion.attach(new Scene(),new OrthographicCamera());motion.rest(false);
   const at=(root,name)=>root.getObjectByName(name).getWorldPosition(new Vector3());
   for(const side of ['L','R']){
    for(const joint of ['upper_arm','forearm','hand','middle01','middle03']){
     const name=joint+side;
     assert.ok(at(preview.root,name).distanceTo(at(actor.root,name))<1e-5,name);
    }
    const {bend,elbow}=handPose(actor.root,side);
    const wrist=at(actor.root,'hand'+side),shoulder=at(actor.root,'upper_arm'+side);
    const spread=Math.atan2(Math.abs(wrist.x-shoulder.x),shoulder.y-wrist.y);
    assert.ok(Math.atan2(wrist.z-shoulder.z,shoulder.y-wrist.y)<.42,'side reach');
    assert.ok(elbow>.21,'rest target stays inside the solver extension stop');
    assert.ok(spread<Math.PI/6&&elbow>.14&&elbow<.27);
    assert.ok(bend<.02,'middle knuckle continues the forearm');
    assert.ok(Math.abs(wrist.x)>.30&&wrist.z>.10,'stay forward and outside the skirt');
   }
   skirtClearance(preview.root);
   motion.preview('idle','weight_shift','idle');
   for(let i=1;i<=240;i++){
    motion.update(1/30,i*1000/30,'idle');
    if(i%15===0)skirtClearance(actor.root);
   }
  }finally{motion.dispose();actor.dispose();preview.dispose();}
 });
});

test('visible idle survives mixer wraps, weight shifts and both plane handoffs',async t=>{
 propFixture(t);
 const actor=await model(berry),motion=await CharacterMotion.load(actor);
 try{
  motion.attach(new Scene(),new OrthographicCamera());motion.rest(false);
  // Let the first ten-second behavior complete normally, then observe.
  t.mock.method(motion.rig.director,'random',()=>.1);
  const sample=()=>['head','handL','handR','middle01L','middle01R','footL','footR'].map(name=>
   actor.root.getObjectByName(name).getWorldPosition(new Vector3()).multiplyScalar(240/2.8));
  const initial=sample(),heads=[];
  let previous=initial,phase=0,wraps=0;
  for(let i=1;i<=1080;i++){
   if(i===480)motion.preview('idle','weight_shift','idle');
   if(i===720)motion.preview('idle','plane_care','idle');
   motion.update(1/30,i*1000/30,'idle');
   const pose=sample(),progress=actor.player.progress;
   if(progress<phase)wraps++;
   const distance=Math.max(...pose.map((point,j)=>point.distanceTo(previous[j])));
   if(i<=300){
    assert.ok(distance<.15,`breath step at ${i}: ${distance}`);
    for(const side of ['L','R'])for(const bone of ['upper_arm','forearm']){
     const q=actor.root.getObjectByName(bone+side).quaternion;
     assert.ok(Math.abs(q.lengthSq()-1)<1e-10,`non-unit ${bone} at ${i}`);
    }
   }
   const seam=i===720||i===960;
   assert.ok(distance<(seam?.65:i<720?1:2.1),`frame ${i} moved ${distance} px`);
   // Observation turns the whole character about Y. Check planted
   // feet in actor space while measuring screen motion in world space.
   for(const foot of [5,6]){
    const local=pose[foot].clone().applyQuaternion(actor.root.quaternion.clone().invert());
    assert.ok(local.distanceTo(initial[foot])<.001);
   }
   if(i<=240)heads.push(pose[0]);
   previous=pose;phase=progress;
  }
  assert.ok(wraps>=8);
  for(const axis of ['x','y']){
   const values=heads.map(head=>head[axis]),span=Math.max(...values)-Math.min(...values);
   assert.ok(span>1.5&&span<4,`idle ${axis} span ${span} px`);
  }
 }finally{motion.dispose();actor.dispose();}
});

test('pet frame deadlines absorb refresh jitter and rebase after a missed budget',async t=>{
 propFixture(t);
 const {nextFrameDeadline}=await load('pet');
 for(const fps of [10,20,30]){
  const period=1000/fps;
  let deadline=nextFrameDeadline(0,1000,period);
  for(let i=1;i<=300;i++){
   const stamp=deadline+(i%2?4:-3);
   deadline=nextFrameDeadline(deadline,stamp,period);
   assert.ok(Math.abs(deadline-(1000+(i+1)*period))<1e-6);
  }
  const late=deadline+700;
  assert.equal(nextFrameDeadline(deadline,late,period),late+period);
 }
});

test('feedback keeps passive hands down and lifts only through continuous arcs',async t=>{
 propFixture(t);
 seedMotion(t);
 for(const cue of ['nod','attention','waiting','celebrate','interrupt','plane_care','plane_play','stretch']){
  await t.test(cue,async()=>{
   const actor=await model(berry),motion=await CharacterMotion.load(actor),scene=new Scene();
   try{
    motion.attach(scene,new OrthographicCamera());motion.rest(false);
    const interrupted=cue==='interrupt',plane=cue.startsWith('plane_');
    let activity=interrupted?'working':cue==='waiting'?'waiting':'idle';
    const points=()=>['forearm','hand','middle01'].flatMap(name=>['L','R'].map(side=>
     actor.root.getObjectByName(name+side).getWorldPosition(new Vector3())));
    let previous=points(),highest=0;
    const scales=[];
    if(activity!=='idle')motion.setActivity(activity,true);
    else if(plane||cue==='stretch')motion.preview('idle',cue,'idle');
    else assert.ok(motion.react(cue));
    for(let i=1;i<=240;i++){
     if(interrupted&&i===120)motion.setActivity(activity='idle',true);
     if(interrupted&&i===125)assert.ok(motion.react('celebrate'));
     motion.update(1/30,i*1000/30,activity);
     const current=points(),step=Math.max(...current.map((v,j)=>v.distanceTo(previous[j])*240/2.8));
     const passive=cue==='attention'||cue==='nod'||cue==='waiting'&&i<=45;
     const limit=passive ? .35 : plane ? 1.55 : cue==='stretch' ? 1.2 : 3.1;
     assert.ok(step<limit,`frame ${i}: ${step}`);
     const [,,left,right]=current;
     if(passive||plane){
      assert.ok(left.x<.38&&left.y<.72);
      if(passive||cue==='plane_play'&&i>135)assert.ok(-right.x<.38&&right.y<.72);
     }
     highest=Math.max(highest,Math.min(left.y,right.y));
     if(plane&&scene.children[0].visible)scales.push(scene.children[0].scale.x);
     previous=current;
    }
    if(plane){
     assert.ok(scales.length>20&&scales[0]<.08&&Math.max(...scales)>.27);
     if(cue==='plane_care')assert.ok(scales.at(-1)<.08);
     else assert.ok(scales.at(-1)>.27,'keep full size at release');
    }
    if(cue==='stretch'||cue==='celebrate'||interrupted)assert.ok(highest>.87);
   }finally{motion.dispose();actor.dispose();}
  });
 }
});
