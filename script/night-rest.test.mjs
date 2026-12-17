import {after,test} from 'node:test';
import assert from 'node:assert/strict';
import {createServer} from 'vite';
import {readFileSync} from 'node:fs';
import {OrthographicCamera,Scene} from 'three';
import {parseGLB} from './parse-glb.mjs';

const server=await createServer({server:{middlewareMode:true,ws:false},appType:'custom'});
after(()=>server.close());
const load=name=>server.ssrLoadModule('/src/character/'+name+'.ts');
const {characterSource,defaultCharacterKey:sage,localTimeKey:auto,starWitchKey:witch}=await load('assets');
const {outfitAt}=await load('local-time');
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

test('local costume changes across midnight, travel and dawn never replace a stored choice',()=>{
 const selected=preference(auto);
 for(const [hour,key] of [[19,sage],[20,witch],[23,witch],[0,witch],[5,witch],[6,sage],[1,witch],[12,sage]]){
  const shown=outfitAt(selected,hour);
  assert.equal(shown.key,key);
  assert.equal(shown.model,key===witch?'/models/caelis-star-witch-v1.glb':'');
  assert.equal(shown.selection,selected.selection);
  assert.equal(shown.revision,selected.revision);
  for(const manual of [sage,witch,'builtin:whale-girl/maid','example@1/character/id/outfit'].map(preference)){
   assert.equal(outfitAt(manual,hour),manual);
  }
 }
 assert.deepEqual(selected,preference(auto));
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
 for(const key of [sage,witch]){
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

test('the finished GLB keeps the face, hair, body, joints, morphs and original clips',async()=>{
 const a=await model(sage),b=await model(witch);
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
    for(const key of ['position','normal','skinIndex','skinWeight']){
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
  const dressed=await parseGLB('frontend/public'+characterSource(witch,'').url);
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
   const fabric=Array.from(dressed.parser.associations.keys()).find(m=>m.map);
   fabric.map=null;
   assert.throws(()=>prepareCharacter(dressed,characterSource(witch,'')),/Missing character fabric/);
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

test('outfits continue the live clip, face, gesture, gaze and stride at the same phase',async t=>{
 const {calls}=propFixture(t);
 // Keep the spontaneous blink outside the explicit wake observation.
 t.mock.method(Math,'random',()=>.75);
 for(const state of ['idle','working','waiting','wave','drag','sleep','feedback','quiet','drowsy','dreaming']){
  const a=await model(sage),b=await model(witch),motion=await CharacterMotion.load(a);
  try{
   const scene=new Scene();
   motion.attach(scene,new OrthographicCamera());
   assert.equal(scene.children.length,1);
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
   if(depth===1)assert.ok(face(a.root,'blinkLeft')>.99,state);
   const day=await model(sage);
   try{assertLayers(a,day);}finally{day.dispose();}
   if(state==='quiet')motion.rest(true);
   for(let i=0;i<30;i++)motion.update(1/30,4000+i*1000/30,activity,context,0);
   if(depth)assert.ok(face(a.root,'blinkLeft')<.1,'natural wake');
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
  assert.equal(scene.children.length,1);assert.equal(scene.children[0],plane);
  launch.resolve(true);
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(calls,[request]);
  motion.setActivity('working',true);
  assert.deepEqual(calls,[request,['FinishPlane',request[1],false]]);
 }finally{motion.dispose();a.dispose();b.dispose();}
 assert.equal(scene.children.length,0);assert.equal(calls.length,2);
});
