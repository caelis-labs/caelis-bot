// Exercise the finished model with the same actor, projection, procedural
// layers and prop as the desktop. Export joint matrices for measure-fit.py.
import {
 Box3,BufferGeometry,DoubleSide,Float32BufferAttribute,MeshBasicMaterial,
 OrthographicCamera,Scene,SkinnedMesh,Uint16BufferAttribute,WebGLRenderer,
} from 'three';
import {transitionEpisodes,transitionTake} from './transitions';
import {installTransport} from '../../../frontend/src/transport';
import {characterProfile} from '../../../frontend/src/character/profile';
import {CharacterMotion} from '../../../frontend/src/character/character-motion';
import {characterSource,defaultCharacterKey} from '../../../frontend/src/character/assets';
import {loadCharacter} from '../../../frontend/src/character/load';

const w=315,h=420,half=1.05,bottom=-2.8*44/240,top=bottom+2.8;
// Action, duration, sample time for each contact sheet tile.
const singleEpisodes=[
 ['idle',4,1.1],['working',4,2.65],['attention',1.5,.65],['nod',.9,.40],
 ['celebrate',1.6,.81],['wave',2.4,1.02],['think',4.8,2.2],['ask',2.8,1.46],
 ['stretch',8,4.05],['drag-left',1.6,.94],['drag-right',1.6,1.15],['waiting',4.3,2.9],
 ['dreaming',3,2.4],['reduced',1,.5],['weight_shift',8,4.65],['observe',8,4.6],
 ['plane_care',8,3.1],['plane_play',8,2],['hover-left',3,2],['hover-right',3,2],
 ['drowsy',3,1.9],['asleep',6,2.4],['waking',4,1.52],['still',1,.8],
 ['reverse',3,2.1],['drag-up',2,.8],['look-up',3,1.5],['look-down',3,1.5],
 ['far-up-left',5,4.4],['far-up-right',5,4.4],['far-down-left',5,4.4],['far-down-right',5,4.4],
];
function contextAt(name,frame){
 const y=400+(name==='drag-up'?frame*20:0);
 if(name.startsWith('drag')||name==='reverse'){
  const x=name==='drag-up'?400:400+20*(name==='drag-left'?-frame:name==='reverse'?Math.min(frame,74-frame):frame);
  return {pointer:{x,y,hovering:false},interaction:{dragging:true,pressing:true},
   actor:{x:x-90,y:y-120,width:180,height:240},sampledAtUptime:frame/30};
 }
 if(name.startsWith('far-')){
  const x=name.endsWith('left')?-300:1000,y=name.includes('up')?980:20;
  return {pointer:{x,y,hovering:false},actor:{x:400,y:310,width:180,height:240},
   activeWindow:{frame:{x,y,width:160,height:200}},interaction:{}};
 }
 if(name.startsWith('hover')||name.startsWith('look')){
  return {pointer:{x:name==='hover-left'?400:580,y:name==='look-up'?550:name==='look-down'?310:345,hovering:true},
   actor:{x:400,y:310,width:180,height:240},activeWindow:{frame:null},interaction:{}};
 }
}
const angleList=[0,46,-46,130,-130,180];
// Optional diagnostic for the original open cuffs. A disk covers exactly
// the authored rim, so the same skin marker distinguishes seeing through
// a sleeve opening from seeing through an underarm seam.
function capOpenCuffs(root,material,rings){
 const {skeleton,bindMatrix}=root.getObjectByName('Caelis_hair');
 for(const name of ['forearmL','forearmR']){
  const rim=rings[name],joint=skeleton.bones.findIndex(b=>b.name===name);
  if(joint<0||rim.length!==32)throw Error('Invalid cuff control');
  const geometry=new BufferGeometry();
  geometry.setAttribute('position',new Float32BufferAttribute(rim.flat(),3));
  geometry.setAttribute('skinIndex',new Uint16BufferAttribute(rim.flatMap(()=>[joint,0,0,0]),4));
  geometry.setAttribute('skinWeight',new Float32BufferAttribute(rim.flatMap(()=>[1,0,0,0]),4));
  const indices=[];
  for(let i=2;i<rim.length;i++)indices.push(0,i-1,i);
  geometry.setIndex(indices);
  const cap=new SkinnedMesh(geometry,material);
  cap.bind(skeleton,bindMatrix);cap.frustumCulled=false;
  root.add(cap);
 }
}
function coverageTest(root,renderer,scene,camera,rings,sockHeight){
 // Mark covered skin in bind space. Test the arms (excluding hands) and
 // lower legs separately so that each gets its own positive control.
 const region=sockHeight?'bindPos.y<'+sockHeight:'bindPos.y>.66 && bindPos.y<.985 && x>.092&&x<.398';
 const blocked=new MeshBasicMaterial({color:0x111111,side:DoubleSide});
 const mask=new MeshBasicMaterial({color:0xff0000,side:DoubleSide});
 // At MSAA edges the pixel center can be outside a narrow finger. Sample
 // inside the covered triangle to avoid extrapolating a finger into the
 // arm range. Keep the positive control and zero-pixel requirement.
 mask.onBeforeCompile=shader=>{
  shader.vertexShader='centroid varying vec3 bindPos;\n'+shader.vertexShader.replace('#include <begin_vertex>', '#include <begin_vertex>\n bindPos=position;');
  shader.fragmentShader='centroid varying vec3 bindPos;\n'+shader.fragmentShader.replace('#include <opaque_fragment>',
   '#include <opaque_fragment>\n float x=abs(bindPos.x); gl_FragColor=vec4('+region+' ? vec3(1.,0.,0.):vec3(0.,.2,.35),1.);');
 };
 if(rings)capOpenCuffs(root,blocked,rings);
 const previous=new Map();
 root.traverse(o=>{
  if(!o.isMesh)return;
  previous.set(o,o.material);
  o.material=/skin/i.test(o.material.name)?mask:blocked;
 });
 if(!Array.from(previous.keys()).some(o=>o.material===mask))throw Error('No skin mask');
 const canvas=document.createElement('canvas');canvas.width=w;canvas.height=h;
 const ctx=canvas.getContext('2d',{willReadFrequently:true});
 const rows=[];
 const count=()=>{
  renderer.render(scene,camera);
  ctx.clearRect(0,0,w,h);ctx.drawImage(renderer.domElement,0,0,w,h);
  const {data}=ctx.getImageData(0,0,w,h);
  let exposed=0;
  for(let k=0;k<data.length;k+=4)if(data[k]>110&&data[k+3]>16)exposed++;
  return exposed;
 };
 return {
  rows,
  sample(frame){
   if(!rows.length){
    // Positive control per episode. Without the garment the same pixel
    // test must actually see the skin underneath.
    const hidden=Array.from(previous.keys()).filter(mesh=>mesh.visible&&mesh.material===blocked);
    for(const mesh of hidden)mesh.visible=false;
    const control=count();
    for(const mesh of hidden)mesh.visible=true;
    if(control<100)throw Error('Inconclusive skin mask '+control);
   }
   for(const angle of angleList){
    const a=angle*Math.PI/180;
    camera.position.set(5*Math.sin(a),0,5*Math.cos(a));camera.lookAt(0,0,0);camera.updateMatrixWorld();
    rows.push({frame,angle,exposed:count()});
   }
   camera.position.set(0,0,5);camera.lookAt(0,0,0);camera.updateMatrixWorld();
  },
  dispose(){
   for(const [mesh,material] of previous)mesh.material=material;
   blocked.dispose();mask.dispose();
  },
 };
}

export function singleTake(name,motion){
 const activity=['working','waiting','dreaming'].includes(name)?name:'idle';
 motion.setActivity(activity,true);
 if(['nod','celebrate','attention'].includes(name))motion.react(name);
 if(['wave','think','ask'].includes(name))motion.preview('near',name,activity);
 if(['stretch','weight_shift','plane_care','plane_play','observe'].includes(name))motion.preview('idle',name,activity);
 if(name.startsWith('far-'))motion.preview('idle','observe',activity);
 return i=>{
  const context=contextAt(name,i);
  if(context)motion.contextChanged(context);
  const sleep=name==='asleep'||name==='still'||name==='waking'&&i<=38?1:name==='drowsy'?.7:0;
  // A reduced nap is one static frame. Repeat its readback, never the
  // overlay itself, until the first wake event.
  if(name!=='still'||i===1)motion.update(1/30,i*1000/30,activity,context,sleep);
 };
}

// These two offsets live in the renderer, outside the shipping GLB.
// Record their bind coordinates too, since Blender can split seams differently.
function wristSampler(root,log,name){
 const mesh=root.getObjectByName('Caelis_body')?.children.find(m=>m.material?.name==='Caelis / soft hand skin');
 const indices=['L','R'].map(side=>mesh?.morphTargetDictionary?.['wristVolume'+side]);
 if(indices.some(i=>i===undefined))throw Error('Missing Caelis wrist correction');
 log.targets??=indices.map(index=>{
  const rest=mesh.geometry.attributes.position,delta=mesh.geometry.morphAttributes.position[index];
  const points=[];
  for(let i=0;i<delta.count;i++){
   const x=delta.getX(i),y=delta.getY(i),z=delta.getZ(i);
   if(x||y||z)points.push([i,rest.getX(i),rest.getY(i),rest.getZ(i),x,y,z]);
  }
  if(!points.length)throw Error('Empty Caelis wrist correction');
  return points;
 });
 const values=log.weights[name]={};
 return frame=>{values[frame]=indices.map(i=>mesh.morphTargetInfluences[i]);};
}

export async function render(data,preview,{mode,sage,rings,transitions,outfit}){
 const episodes=transitions?transitionEpisodes:singleEpisodes;
 const sampleEvery=transitions?2:6;
 installTransport(async(_service,method)=>{if(method==='LaunchPlane')return false;throw Error('Unexpected call '+method);});
 const coverage=mode==='sleeves'||mode==='boots',url=URL.createObjectURL(new Blob([data]));
 const source={...characterSource(outfit?.key??(sage?defaultCharacterKey:'builtin:caelis/star-witch'),''),clothingURL:undefined,headURL:undefined,url};
 if(!source.presentation.rig)throw Error('Review requires a registered rig');
 const renderer=new WebGLRenderer({alpha:true,antialias:true,preserveDrawingBuffer:true});
 renderer.setClearColor(0,0);renderer.setSize(w,h);renderer.setPixelRatio(coverage?1:1.6);
 const camera=new OrthographicCamera(-half,half,top,bottom,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 const wrists={weights:{}};
 const report={},samples={},sheet=document.createElement('canvas');
 sheet.width=w*4;sheet.height=(h+8)*3;
 const ctx=sheet.getContext('2d');ctx.fillStyle='#faf8f6';ctx.fillRect(0,0,sheet.width,sheet.height);
 ctx.fillStyle='#463d52';ctx.font='500 16px -apple-system,sans-serif';ctx.textAlign='center';
 const rests=['idle','drowsy','asleep','waking','working'];
 const labels=['夜间空闲','渐困','浅睡','醒来','工作'];
 const night=document.createElement('canvas');
 night.width=rests.length*w;night.height=h+50;
 const ns=night.getContext('2d');
 ns.fillStyle='#242134';ns.fillRect(0,0,night.width,night.height);
 ns.fillStyle='#ede7fa';ns.font='500 19px -apple-system,sans-serif';ns.textAlign='center';
 for(const [index,[name,duration,peak]] of episodes.entries()){
  const character=await loadCharacter(source);
  const {root}=character,scene=new Scene();scene.add(root);
  const motion=await CharacterMotion.load(character);
  // Reproduce the actual in-memory underarm fit in the Blender BVH test.
  let cotton;
  if(!index&&sage&&!coverage)root.traverse(o=>{
   if(o.material?.name==='Caelis / garden cream cotton')cotton=o.geometry.attributes.position.array;
  });
  const original=cotton?.slice();
  motion.attach(scene,camera);motion.rest(name==='reduced'||name==='still');
  const sampleWrist=coverage?undefined:wristSampler(root,wrists,name);
  if(cotton){
   samples.seams=[];
   for(let i=0;i<cotton.length;i+=3){
    const xyz=original.slice(i,i+3);
    if(xyz.some((v,j)=>v!==cotton[i+j]))samples.seams.push([...xyz,...cotton.slice(i,i+3)]);
   }
   if(!samples.seams.length)throw Error('No sleeve fit');
  }
  if(scene.children.length!==2)throw Error('Missing prop');
  const advance=transitions?transitionTake(name,motion):singleTake(name,motion);
  const lights=coverage?undefined:characterProfile(renderer,scene,root,true);
  const test=coverage?coverageTest(root,renderer,scene,camera,rings,mode==='boots'?outfit.sockHeight:0):undefined;
  const frames=Math.round(duration*30),peakFrame=Math.round(peak*30);
  const box=new Box3(),episode=new Box3(),series=samples[name]=[];
  let skin,cheek;
  root.traverse(o=>{
   if(o.isSkinnedMesh)skin=o.skeleton;
   if(o.material?.name==='Peach blush gradient')cheek=o;
  });
  if(outfit?.recordFaceViews)samples.views??=['view3QLeft','view3QRight','viewSideLeft','viewSideRight'];
  samples.bones??=skin.bones.map(b=>b.name);
  if(skin.bones.length!==61)throw Error('Unexpected skeleton');
  for(let i=1;i<=frames;i++){
   advance(i);
   motion.view();
   if(test){
    if(outfit?.checkEveryFrame||i%sampleEvery===1||i===peakFrame||i===frames)test.sample(i);
    continue;
   }
   if(!preview||i%3===1||i===peakFrame||i===frames){
    sampleWrist(i);
    root.updateMatrixWorld(true);skin.update();box.setFromObject(root,true);
    episode.union(box);
    const sample=[i,Array.from(skin.boneMatrices.subarray(0,skin.bones.length*16),x=>Math.round(x*1e7)/1e7)];
    // The tea cuff comes closest to the jaw during a head turn.
    if(outfit?.recordFaceViews)sample.push(samples.views.map(key=>cheek.morphTargetInfluences[cheek.morphTargetDictionary[key]]));
    series.push(sample);
   }
   if(i===peakFrame){
    renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
    await window.save(name+'.png',renderer.domElement.toDataURL());
    const station=rests.indexOf(name);
    if(station>=0){
     ns.drawImage(renderer.domElement,station*w,18,w,h);
     ns.fillText(labels[station],(station+.5)*w,h+6);
    }
    if(index<12){
     const x=(index%4)*w,y=Math.floor(index/4)*(h+8);
     ctx.drawImage(renderer.domElement,x,y,w,h);
     ctx.fillText(name.toUpperCase().replace('-','  /  '),x+w/2,y+h-24);
    }
   }
  }
  if(test){
   report[name]=test.rows;
   console.log(name,test.rows.length,'views, exposed pixels',test.rows.reduce((n,r)=>n+r.exposed,0));
  }else{
   const margins={left:episode.min.x+half,right:half-episode.max.x,top:top-episode.max.y,bottom:episode.min.y-bottom};
   report[name]={bounds:episode,margins};
   console.log(name,series.length,'frames, min margin',Math.min(...Object.values(margins)));
  }
  motion.dispose();test?.dispose();lights?.dispose();character.dispose();
 }
 if(coverage){
  await window.save(rings?'sleeves-capped.json':mode+'.json',JSON.stringify(report));
  if(Object.values(report).flat().some(r=>r.exposed))throw Error('Inspect exposed skin for '+mode);
 }else{
  await window.save('wrists.json',JSON.stringify(wrists));
  await window.save('frames.json',JSON.stringify(samples));
  await window.save('bounds.json',JSON.stringify(report,null,2));
  await window.save('motion.png',sheet.toDataURL());
  if(!transitions)await window.save('night.png',night.toDataURL());
  if(Object.values(report).some(r=>Math.min(...Object.values(r.margins))<=0))throw Error('Clipping');
 }
 renderer.dispose();URL.revokeObjectURL(url);
}
