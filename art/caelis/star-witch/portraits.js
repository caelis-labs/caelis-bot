// Offline portrait render. Use the same lighting and corrective endpoints as the pet.
import {OrthographicCamera, Quaternion, Scene, Vector3, WebGLRenderer} from 'three';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {characterProfile} from '../../../frontend/src/character/profile';
import {pruneEmptyViewTargets, ViewCorrectives} from '../../../frontend/src/character/view-correctives';
import {facialTargets} from '../../../frontend/src/character/expression-profile';

const size=128, frames=120;
const clips=['companion','think','scan','focus','waiting','listen','delight','dreaming'];

import {expression} from '../../../frontend/src/character/portrait-pose';

export async function render(buffer,preview=false,{outfit,sage}={}){
 const {centerX,centerY,radius}=sage?{centerX:0,centerY:1.4475,radius:.675}:outfit?.portrait??{centerX:.062,centerY:1.585,radius:.75};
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
 const poster=document.createElement('canvas');
 poster.width=poster.height=size;
 const ctx=poster.getContext('2d');
 ctx.imageSmoothingQuality='high';
 const vertex=new Vector3(),q=new Quaternion();
 const crop={};
 for(const name of clips){
  let maxRadius=0;
  for(let i=0;i<frames;i++){
   const {weights,turn}=expression(name,i/(frames-1),sage);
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
   // Check the full motion envelope, but only draw the shipped poster
   // and one review sample per expression.
   if(i!==60&&!(i===0&&name==='companion'))continue;
   renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
   ctx.clearRect(0,0,size,size);
   ctx.drawImage(renderer.domElement,0,0,size,size);
   await window.save(i===0?'poster.png':name+'.png',poster.toDataURL());
  }
  crop[name]=(1-maxRadius/radius)*size/2;
 }
 profile.dispose();renderer.dispose();
 return crop;
}
