import {OrthographicCamera,Scene,WebGLRenderer} from 'three';
import {characterAssets,characterSource,defaultCharacterKey} from '../../../../frontend/src/character/assets';
import {loadCharacter} from '../../../../frontend/src/character/load';
import {characterProfile} from '../../../../frontend/src/character/profile';
import {CharacterMotion} from '../../../../frontend/src/character/character-motion';
import {NightRest} from '../../../../frontend/src/character/night-rest';
import {installTransport} from '../../../../frontend/src/transport';
import {rearHairSwitch} from '../plates';

const find=id=>document.getElementById(id);
const canvas=find('stage'),status=find('status'),play=find('play'),demo=find('demo');
const controls=document.querySelectorAll('main button');
const instruction=find('explain');
const tip=instruction.textContent;
const less=matchMedia('(prefers-reduced-motion: reduce)');
const wardrobe={
 'star-witch':['builtin:caelis/star-witch','星空小魔女','STAR WITCH'],
 'sage-dress':[defaultCharacterKey,'鼠尾草裙','SAGE DRESS'],
};
const framing={
 // Look height, vertical extent and horizontal extent.
 full:[1.075,2.54,1.89],head:[1.81,.97,1.32],chest:[.912,.58,.9],
 skirt:[.574,.68,1],feet:[.241,.59,.78],
};
function select(group,value){
 for(const button of document.querySelectorAll('[data-'+group+']'))
  button.setAttribute('aria-pressed',String(button.dataset[group]===value));
}
find('credits').onclick=()=>find('license').showModal();
find('light').onclick=()=>{
 const light=document.documentElement.classList.toggle('light');
 find('light').textContent=light?'深色背景':'浅色背景';
};
for(const button of controls)button.disabled=true;

async function loadAssets(){
 const payload=find('assets'),files=JSON.parse(payload.textContent);
 payload.remove();
 async function expand(name){
  const bytes=Uint8Array.from(atob(files[name]),v=>v.charCodeAt(0));
  const stream=new Blob([bytes]).stream().pipeThrough(new DecompressionStream('gzip'));
  return URL.createObjectURL(await new Response(stream).blob());
 }
 const load=async id=>{
  const url=await expand(id);
  try{return await loadCharacter({...characterSource(wardrobe[id][0],''),clothingURL:undefined,headURL:undefined,url});}
  finally{URL.revokeObjectURL(url);}
 };
 // The viewer has no desktop or server. Keep the native plane request local.
 installTransport(async(_service,method)=>{
  if(method==='LaunchPlane')return false;
  throw Error('Unexpected call');
 });
 const [live,spare,plane]=await Promise.all([load('star-witch'),load('sage-dress'),expand('plane')]);
 characterAssets.paperPlane=plane;
 try{return {live,spare,motion:await CharacterMotion.load(live)};}
 finally{URL.revokeObjectURL(plane);}
}

async function mount(){
 const renderer=new WebGLRenderer({canvas,alpha:true,antialias:true});
 renderer.setClearColor(0,0);
 const scene=new Scene(),camera=new OrthographicCamera(-1,1,1,-1,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 const {live,spare,motion}=await loadAssets();
 const root=live.root,hideHair=rearHairSwitch(root);
 scene.add(root);motion.attach(scene,camera);
 let profile=characterProfile(renderer,scene,root,true);
 let outfit='star-witch',view='full',yaw=0,desired=0;
 let activity='idle',pose='idle',depth=0,time=0,playing=!less.matches;
 let playback,dirty=true,frame=0,last=0;

 function wear(id){
  if(id===outfit)return;
  motion.changeOutfit(spare);
  profile.dispose();profile=characterProfile(renderer,scene,root,true);
  outfit=id;
  find('name').textContent=wardrobe[id][1];
  find('edition').textContent=wardrobe[id][2];
  select('outfit',id);
 }
 function animate(dt){
  time+=dt;
  motion.update(dt,time*1000,activity,undefined,depth);
 }
 function perform(id){
  if(id==='wake'&&depth===0){
   motion.rest(false);motion.setActivity('idle',false);
   activity='idle';depth=1;
   for(let i=0;i<36;i++)animate(1/30);
  }
  if(live.player.oneShot||pose==='wave')motion.rest(false);
  pose=id;
  activity=['working','waiting'].includes(id)?id:'idle';
  depth=id==='sleep'?1:id==='drowsy'?.7:0;
  motion.setActivity(activity,true);
  if(id==='wave')motion.preview('near','wave',activity);
  if(id==='celebrate')motion.react('celebrate');
  select('pose',id);
 }
 function angle(value){
  hideHair(value==='back');
  desired=value==='back'?180:Number(value);
  desired+=360*Math.round((yaw-desired)/360);
  if(less.matches||!playing)yaw=desired;
  select('angle',value);
 }
 function focus(value){
  view=value;
  find('space').toggleAttribute('data-close',view!=='full');
  select('focus',view);
 }
 function draw(){
  const ratio=canvas.clientWidth/canvas.clientHeight;
  const [center,h,w]=framing[view],half=Math.max(h,w/ratio)/2;
  const a=yaw*Math.PI/180;
  camera.position.set(5*Math.sin(a),center,5*Math.cos(a));
  camera.lookAt(0,center,0);
  camera.top=half;camera.bottom=-half;camera.left=-half*ratio;camera.right=half*ratio;
  camera.updateProjectionMatrix();camera.updateMatrixWorld();
  motion.view();renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
  dirty=false;
 }

 // Use the normal 15-second onset. Only the idle wait and wall-clock
 // changes are condensed for this offline demonstration.
 const sequence=[
  [0,'sage-dress','idle','白天，鼠尾草裙'],
  [2,'star-witch','idle','晚上 8 点，自动换装'],
  [5,'star-witch','drowsy','深夜，连续空闲三分钟后渐困'],
  [20,'star-witch','sleep','浅睡，保持轻缓呼吸'],
  [23,'star-witch','wake','收到消息，醒来'],
  [25,'star-witch','working','夜间工作'],
  [30,'sage-dress','idle','早上 6 点，恢复鼠尾草裙'],
 ];
 function timeline(dt){
  playback.t+=dt;
  const [at,id,next,label]=sequence.findLast(([start])=>start<=playback.t);
  if(playback.at!==at){
   playback.at=at;wear(id);perform(next);
   instruction.textContent=label;
  }
  if(next==='drowsy')depth=playback.rest.update(180000+1000*(playback.t-at),23,true,false);
  if(playback.t>=32)cancel();
 }
 function cancel(){
  playback=undefined;instruction.textContent=tip;
  demo.querySelector('span').textContent='演示日夜变化';
 }
 function request(){
  if(!document.hidden&&!frame)frame=requestAnimationFrame(tick);
 }
 function refresh(){dirty=true;request();}
 function tick(now){
  frame=0;
  const dt=last?Math.min(.1,(now-last)/1000):0;
  if(!dirty&&dt<.031){request();return;}
  last=now;
  if(playing){
   if(playback)timeline(dt);
   animate(dt);
   yaw+=(desired-yaw)*(1-Math.exp(-12*dt));
   if(Math.abs(desired-yaw)<.01)yaw=desired;
  }
  draw();
  if(playing)request();
 }
 function run(enabled){
  playing=enabled;last=0;play.textContent=playing?'暂停':'播放';
  refresh();
 }
 play.onclick=()=>run(!playing);
 demo.onclick=()=>{
  if(playback){
   cancel();perform('idle');
   if(!playing)for(let i=0;i<42;i++)animate(1/30);
   refresh();
   return;
  }
  demo.querySelector('span').textContent='停止演示';
  const rest=new NightRest();
  for(let i=0;i<=180;i++)rest.update(1000*i,23,true,false);
  motion.rest(false);
  playback={t:0,rest};angle('0');focus('full');timeline(0);run(true);
 };
 for(const button of controls){
  const data=button.dataset;
  if(data.outfit)button.onclick=()=>{cancel();wear(data.outfit);refresh();};
  if(data.angle)button.onclick=()=>{angle(data.angle);refresh();};
  if(data.focus)button.onclick=()=>{focus(data.focus);refresh();};
  if(data.pose)button.onclick=()=>{
   cancel();perform(data.pose);
   if(!playing){
    const target={working:84,waiting:70,wave:30,celebrate:24}[data.pose]||42;
    for(let i=0;i<target;i++)animate(1/30);
   }
   refresh();
  };
  button.disabled=false;
 }

 let drag;
 function orbit(value){
  desired=yaw=value;select('angle','');
  hideHair(false);refresh();
 }
 canvas.onpointerdown=e=>{
  if(!e.isPrimary)return;
  canvas.setPointerCapture(e.pointerId);
  drag={x:e.clientX,yaw};
 };
 canvas.onpointermove=e=>{
  if(drag&&e.isPrimary)orbit(drag.yaw-(e.clientX-drag.x)*320/canvas.clientWidth);
 };
 canvas.onlostpointercapture=()=>{drag=undefined;};
 canvas.ondblclick=()=>{angle('0');focus('full');refresh();};
 canvas.onkeydown=e=>{
  if(e.key==='ArrowLeft'||e.key==='ArrowRight')orbit(yaw+(e.key==='ArrowLeft'?15:-15));
  else if(e.key==='Home')canvas.ondblclick();
  else if(e.key===' ')play.click();
  else return;
  e.preventDefault();
 };
 const size=()=>{
  const w=canvas.clientWidth,h=canvas.clientHeight,dpr=Math.min(2,devicePixelRatio||1);
  if(!w||!h||canvas.width===Math.floor(w*dpr)&&canvas.height===Math.floor(h*dpr))return;
  // Resizing clears the framebuffer. Repaint before yielding, even on pause.
  renderer.setDrawingBufferSize(w,h,dpr);
  draw();
 };
 new ResizeObserver(size).observe(canvas);
 window.addEventListener('resize',size);
 document.addEventListener('visibilitychange',()=>{
  cancelAnimationFrame(frame);frame=0;last=0;refresh();
 });
 less.addEventListener('change',()=>run(!less.matches));
 motion.rest(false);perform('idle');
 size();animate(1/30);draw();run(playing);
 status.hidden=true;canvas.dataset.ready='true';
}
mount().catch(()=>{
 status.textContent='无法显示模型。请用支持 WebGL 2 的浏览器打开完整的 HTML 文件。';
});
