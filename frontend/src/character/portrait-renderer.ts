import {Mesh,OrthographicCamera,Quaternion,Scene,WebGLRenderer} from 'three';
import {characterProfile} from './profile';
import {loadCharacter} from './load';
import {ViewCorrectives} from './view-correctives';
import {facialTargets} from './expression-profile';
import {expression} from './portrait-pose';
import {wardrobe,characterSource,defaultCharacterKey,berryWinterKey,sakuraTeaKey} from './assets';
import type {PortraitClip} from '../avatar-presentation';

export async function openPortrait(key:string,signal:AbortSignal){
 const actor=await loadCharacter(characterSource(key,''),signal,'portrait');
 const root=actor.root,scene=new Scene();
 const headKey=wardrobe.get(key)?.head??key;
 const [x,y,r]=headKey===defaultCharacterKey?[0,1.445,.665]:headKey===berryWinterKey?[.036,1.543,.657]:headKey===sakuraTeaKey?[.009,1.492,.644]:[.062,1.585,.75];
 const camera=new OrthographicCamera(x-r,x+r,y+r,y-r,.1,20);
 camera.position.z=5;camera.updateMatrixWorld();
 let renderer:WebGLRenderer|undefined,profile:ReturnType<typeof characterProfile>|undefined;
 function dispose(){
  profile?.dispose();actor.dispose();renderer?.dispose();renderer?.forceContextLoss();
 }
 try{
  signal.throwIfAborted();
  const views=new ViewCorrectives(root),head=root.getObjectByName('head')!;
  const bind=head.quaternion.clone(),q=new Quaternion(),morphs:Mesh[]=[];
  root.traverse(m=>{if(m instanceof Mesh&&m.morphTargetDictionary)morphs.push(m);});
  if(!views.available||!morphs.length)throw Error('Missing portrait rig');
  scene.add(root);
  const canvas=typeof document==='undefined'?new OffscreenCanvas(256,256):document.createElement('canvas');
  const gl=renderer=new WebGLRenderer({canvas,alpha:true,antialias:true});
  gl.setSize(256,256,false);
  profile=characterProfile(gl,scene,root,true);
  const image=typeof document==='undefined'?new OffscreenCanvas(128,128):document.createElement('canvas');
  image.width=image.height=128;
  const ctx=image.getContext('2d',{willReadFrequently:true})!;
  return {dispose,render(clip:PortraitClip,frame:number){
   if(gl.getContext().isContextLost())throw Error('Portrait unavailable');
   const {weights,turn}=expression(clip,frame/119,headKey===defaultCharacterKey);
   head.quaternion.copy(bind).multiply(q.setFromEuler(turn));
   for(const m of morphs)for(const target of facialTargets){
    const j=m.morphTargetDictionary![target];
    if(j!==undefined)m.morphTargetInfluences![j]=weights[target];
   }
   views.apply(camera);
   gl.shadowMap.needsUpdate=true;gl.render(scene,camera);
   ctx.clearRect(0,0,128,128);ctx.imageSmoothingQuality='high';ctx.drawImage(gl.domElement,0,0,128,128);
   return ctx.getImageData(0,0,128,128);
  }};
 }catch(error){dispose();throw error;}
}
