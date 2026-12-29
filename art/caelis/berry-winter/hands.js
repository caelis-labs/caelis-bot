// Reuse the motion inputs. Change the inspection camera without asking the
// actor to turn its head or re-evaluate the front view morphs.
import {OrthographicCamera,Scene,Vector3,WebGLRenderer} from 'three';
import {characterAssets,characterSource} from '../../../frontend/src/character/assets';
import {CharacterMotion} from '../../../frontend/src/character/character-motion';
import {loadCharacter} from '../../../frontend/src/character/load';
import {characterProfile} from '../../../frontend/src/character/profile';
import {installTransport} from '../../../frontend/src/transport';
import {singleTake} from '../star-witch/motion';
import {transitionTake} from '../star-witch/transitions';
import proof from './proof.mjs';

export async function hands({model,plane,shots}){
 const blob=data=>URL.createObjectURL(new Blob([Uint8Array.fromBase64(data)]));
 const source={...characterSource(proof.key,''),clothingURL:undefined,headURL:undefined,url:blob(model)};
 characterAssets.paperPlane=blob(plane);
 installTransport(async(_service,method)=>{
  if(method==='LaunchPlane')return false;
  throw Error('Unexpected call '+method);
 });
 const renderer=new WebGLRenderer({alpha:true,antialias:true,preserveDrawingBuffer:true});
 const board=document.createElement('canvas'),ctx=board.getContext('2d');
 board.width=1696;board.height=1032;
 ctx.imageSmoothingQuality='high';
 ctx.fillStyle='#fcf8f3';ctx.fillRect(0,0,board.width,board.height);
 ctx.fillStyle='#4c2c3d';ctx.font='bold 28px Georgia,serif';
 ctx.fillText('Caelis   /   Berry Winter',44,51);
 ctx.font='500 15px system-ui';ctx.textAlign='right';
 ctx.fillText('HANDS   /   FRONT    ·    LOW 67°    ·    180 × 240 px',board.width-44,49);
 ctx.textAlign='left';
 const bottom=-2.8*44/240;
 const front=new OrthographicCamera(-1.05,1.05,bottom+2.8,bottom,.1,20);
 front.position.z=5;front.updateMatrixWorld();
 for(const [index,{name,frame,side,transition,matrices}] of shots.entries()){
  const actor=await loadCharacter(source),{root}=actor,scene=new Scene();
  scene.add(root);
  const motion=await CharacterMotion.load(actor);
  motion.attach(scene,front);motion.rest(false);
  const prop=scene.children.find(child=>child!==root);
  const lights=characterProfile(renderer,scene,root,true);
  const step=(transition?transitionTake:singleTake)(name,motion);
  for(let i=1;i<=frame;i++){step(i);motion.view();}
  root.updateMatrixWorld(true);
  const skin=root.getObjectByName('Caelis_hair').skeleton;
  skin.update();
  if(matrices.length!==skin.bones.length*16||!matrices.every((v,i)=>Math.abs(v-skin.boneMatrices[i])<=1e-6))
   throw Error('Mismatched pose at '+name+' '+frame);
  if(name==='plane_play'&&!prop?.visible)
   throw Error('Paper plane missing');
  const bone=id=>root.getObjectByName(id).getWorldPosition(new Vector3());
  const anchor=bone('hand'+side).lerp(bone('forearm'+side),.135);
  if(transition)anchor.lerp(bone('head'),.26);
  const row=Math.floor(index/2),x=32+832*(index%2),y=84+312*row;
  ctx.fillStyle=row===1?'#281e2d':'#f4eae5';
  ctx.fillRect(x,y,800,294);
  ctx.fillStyle=row===1?'#fce3d1':'#69354a';
  ctx.font='600 16px system-ui';
  ctx.fillText(name.toUpperCase().replace('_',' ')+'   /   '+frame+'   ·   '+side,x+16,y+31);
  const extent=transition ? .48 : .38;
  renderer.setSize(600,480);
  for(const tilt of [false,true]){
   const half=extent/2;
   const camera=new OrthographicCamera(-half*1.25,half*1.25,half,-half,.1,20);
   const angle=tilt?(side==='R'?-1:1)*67*Math.PI/180:0;
   camera.position.copy(anchor).add(new Vector3(5*Math.sin(angle),tilt?-1.05:0,5*Math.cos(angle)));
   camera.lookAt(anchor);camera.updateMatrixWorld();
   renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
   ctx.drawImage(renderer.domElement,x+(tilt?316:12),y+44,300,240);
  }
  renderer.setSize(180,240);
  renderer.shadowMap.needsUpdate=true;renderer.render(scene,front);
  ctx.drawImage(renderer.domElement,x+620,y+44);
  motion.dispose();lights.dispose();actor.dispose();
 }
 renderer.dispose();
 URL.revokeObjectURL(source.url);URL.revokeObjectURL(characterAssets.paperPlane);
 return board.toDataURL();
}
