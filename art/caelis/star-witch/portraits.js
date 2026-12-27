// Offline portrait render. Use the same lighting and corrective endpoints as the pet.
import {Euler, OrthographicCamera, Quaternion, Scene, Vector3, WebGLRenderer} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {characterProfile} from '../../../frontend/src/character/profile';
import {pruneEmptyViewTargets, ViewCorrectives} from '../../../frontend/src/character/view-correctives';
import {ease, envelope, facialTargets, neutralFace} from '../../../frontend/src/character/expression-profile';

const size=128, frames=120, columns=12;
const clips=['companion','think','scan','focus','waiting','listen','delight','dreaming'];

function expression(name,p){
 const fade=envelope(p,0,1,.19),beat=Math.sin(2*Math.PI*p),look=Math.sin(4*Math.PI*p);
 const blink=1-ease(Math.abs(p-.29)*40);
 const pose={pitch:0,yaw:0,roll:0,smile:0,raise:0,closed:blink,focus:0,joy:0,round:0};
 switch(name){
  case 'companion': Object.assign(pose,{yaw:.08*beat,roll:.044*beat,smile:.38});break;
  case 'scan': Object.assign(pose,{pitch:.037,yaw:.19*beat,raise:.51,round:.38});break;
  case 'think': Object.assign(pose,{pitch:.068,yaw:-.085,roll:.082,focus:.59});break;
  case 'focus': Object.assign(pose,{pitch:.085+.015*look,yaw:.043*look,focus:.82});break;
  case 'waiting': Object.assign(pose,{pitch:-.038,roll:-.065,raise:.78,smile:.26});break;
  case 'listen': Object.assign(pose,{pitch:.048*look,yaw:.052,raise:.46,smile:.57});break;
  case 'delight': Object.assign(pose,{pitch:-.04,roll:.05*look,joy:.97,raise:.31});break;
  case 'dreaming': Object.assign(pose,{pitch:.133+.012*look,roll:-.094,closed:1});break;
 }
 const weights=neutralFace();
 weights.mouthSmile=pose.smile*fade;
 weights.mouthRound=pose.round*fade;
 weights.mouthFlat=pose.focus*fade;
 weights.mouthClosed=1-weights.mouthSmile-weights.mouthRound-weights.mouthFlat-.92*pose.joy*fade;
 weights.eyeSmile=pose.joy*fade;
 weights.browRaised=pose.raise*fade;
 weights.browFocused=pose.focus*.48*fade;
 weights.blinkLeft=weights.blinkRight=pose.closed*fade*(1-weights.eyeSmile);
 weights.eyeFocused=pose.focus*fade*(1-weights.blinkLeft);
 const turn=new Euler((pose.pitch+.01*look)*fade,pose.yaw*fade,pose.roll*fade);
 return {weights,turn};
}

export async function render(buffer,preview=false,{outfit}={}){
 const {centerX,centerY,radius}=outfit?.portrait??{centerX:.062,centerY:1.585,radius:.75};
 const {scene:root}=await new GLTFLoader().parseAsync(buffer,'');
 pruneEmptyViewTargets(root);
 const views=new ViewCorrectives(root),scene=new Scene();
 scene.add(root);
 const renderer=new WebGLRenderer({alpha:true,antialias:true,preserveDrawingBuffer:true});
 renderer.setSize(size*2,size*2);
 const camera=new OrthographicCamera(centerX-radius,centerX+radius,centerY+radius,centerY-radius,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 const profile=characterProfile(renderer,scene,root,true);
 const head=root.getObjectByName('head'),bind=head.quaternion.clone();
 const pins=[],morphs=[];
 root.getObjectByName('Caelis_accessories').traverse(m=>{if(m.isMesh)pins.push(m);});
 root.traverse(m=>{if(m.isMesh&&m.morphTargetDictionary)morphs.push(m);});
 if(!pins.length||!views.available||!morphs.length)throw Error('Missing Caelis portrait components');
 // Keep the hair curl inside the tea portrait too, including head rolls.
 const hair=root.getObjectByName('Caelis_hair');
 const curl=[];
 if(outfit?.portrait?.checkCurl){
  const p=hair.geometry.attributes.position;
  for(let i=0;i<p.count;i++)if(p.getY(i)>1.97)curl.push(i);
  if(!curl.length)throw Error('Missing hair curl');
 }
 const sheet=document.createElement('canvas'),poster=document.createElement('canvas');
 sheet.width=size*columns;sheet.height=size*frames/columns;
 poster.width=poster.height=size;
 const ctx=sheet.getContext('2d');
 ctx.imageSmoothingQuality='high';
 const vertex=new Vector3(),q=new Quaternion();
 const crop={};
 for(const name of clips){
  let maxRadius=0;
  ctx.clearRect(0,0,sheet.width,sheet.height);
  for(let i=0;i<frames;i++){
   const {weights,turn}=expression(name,i/(frames-1));
   head.quaternion.copy(bind).multiply(q.setFromEuler(turn));
   for(const m of morphs)for(const target of facialTargets){
    const j=m.morphTargetDictionary[target];
    if(j!==undefined)m.morphTargetInfluences[j]=weights[target];
   }
   views.apply(camera);
   // Check every posed accessory vertex against the actual circular chat mask.
   for(const mesh of pins){
    for(let j=0;j<mesh.geometry.attributes.position.count;j++){
     mesh.getVertexPosition(j,vertex).applyMatrix4(mesh.matrixWorld);
     maxRadius=Math.max(maxRadius,Math.hypot(vertex.x-centerX,vertex.y-centerY));
    }
   }
   for(const j of curl){
    hair.getVertexPosition(j,vertex).applyMatrix4(hair.matrixWorld);
    maxRadius=Math.max(maxRadius,Math.hypot(vertex.x-centerX,vertex.y-centerY));
   }
   if(preview&&i!==0&&i!==60)continue;
   renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
   const x=(i%columns)*size,y=Math.floor(i/columns)*size;
   ctx.drawImage(renderer.domElement,x,y,size,size);
   if((i===0&&name==='companion')||(preview&&i===60)){
    const image=poster.getContext('2d');
    image.clearRect(0,0,size,size);image.drawImage(sheet,x,y,size,size,0,0,size,size);
    await window.save(i===0?'poster.png':name+'.png',poster.toDataURL());
   }
  }
  crop[name]=(1-maxRadius/radius)*size/2;
  if(!preview)await window.save(name+'.webp',sheet.toDataURL('image/webp',.92));
 }
 profile.dispose();renderer.dispose();
 return crop;
}
