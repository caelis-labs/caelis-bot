import {OrthographicCamera,Scene,WebGLRenderer} from 'three';
import {prepareCharacter,loadCharacterModel} from '../../frontend/src/character/load';
import {characterSource} from '../../frontend/src/character/assets';
import {characterProfile} from '../../frontend/src/character/profile';
import {petWidth,petHeight} from '../../frontend/src/character/canvas-resolution';

export async function render(){
 const gltf=await loadCharacterModel('/model.glb');
 const character=prepareCharacter(gltf,characterSource('builtin:whale-girl/maid',''));
 const {root,referenceLighting,player}=character;
 const scene=new Scene(),renderer=new WebGLRenderer({alpha:true,antialias:true});
 scene.add(root);
 const lights=characterProfile(renderer,scene,root,referenceLighting);
 player.mixer.setTime(0);
 function shot(width,height,span,x,y,yaw=0,density=2){
  const half=span*width/height/2;
  const camera=new OrthographicCamera(x-half,x+half,y+span/2,y-span/2,.1,20);
  camera.position.z=5;
  root.rotation.y=yaw*Math.PI/180;
  renderer.setSize(width*density,height*density);
  renderer.shadowMap.needsUpdate=true;
  renderer.render(scene,camera);
  const canvas=document.createElement('canvas');
  canvas.width=width;canvas.height=height;
  const ctx=canvas.getContext('2d');
  ctx.imageSmoothingQuality='high';
  ctx.drawImage(renderer.domElement,0,0,width,height);
  return canvas.toDataURL();
 }
 // Match pet.ts including its 44-point bottom margin and per-model fit.
 const pet=shot(petWidth,petHeight,2.8,0,2.8*(.5-44/petHeight));
 // Keep a fixed world scale and origin for comparisons across revisions.
 root.add(gltf.scene);
 root.scale.setScalar(1);
 gltf.scene.position.set(0,0,0);
 const images={pet,poster:shot(256,256,1.028,0,1.348,0,4),
  preview:shot(700,720,2,.06,.91),back:shot(700,720,2,-.06,.91,180),
  left:shot(700,720,2,.23,.91,-90),right:shot(700,720,2,-.23,.91,90)};
 lights.dispose();character.dispose();renderer.dispose();
 return images;
}
