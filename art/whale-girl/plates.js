import {MeshStandardMaterial,OrthographicCamera,Scene,WebGLRenderer} from 'three';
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
 const desktop=()=>shot(petWidth,petHeight,2.8,0,2.8*(.5-44/petHeight));
 const pet=desktop();
 // Use Blender's one-based frame numbers, including the last partial
 // blink before the hold. Keep the host fit for each desktop sample.
 const poses={idle:[1,78,79,80,84],nap:[108],dream:[35],celebrate:[21],ask:[19],rice:[80]};
 function sample(name,frame){
  player.mixer.stopAllAction();
  player.mixer.clipAction(gltf.animations.find(clip=>clip.name===name)).reset().play();
  player.mixer.setTime((frame-1)/30);
 }
 const motion={};
 for(const [name,frames] of Object.entries(poses))for(const frame of frames){
  sample(name,frame);
  motion['pet-'+name+'-'+frame]=desktop();
 }
 sample('idle',1);
 // Keep a fixed world scale and origin for comparisons across revisions.
 root.add(gltf.scene);
 root.scale.setScalar(1);
 gltf.scene.position.set(0,0,0);
 const images={...motion,pet,poster:shot(256,256,1.028,0,1.348,0,4),
  preview:shot(700,720,2,.06,.91),back:shot(700,720,2,-.06,.91,180),
  left:shot(700,720,2,.23,.91,-90),right:shot(700,720,2,-.23,.91,90)};
 for(const [name,frames] of Object.entries(poses))for(const frame of frames){
  sample(name,frame);
  const id=name+'-'+frame;
  images[id]=shot(432,320,.60,0,1.225);
  if((name==='idle'&&frame===1)||name==='ask')images['cuff-'+id]=shot(644,390,.60,0,.749);
 }
 // Inspect the same moving wrists without the lace or contour shell.
 const clay=new MeshStandardMaterial({color:0xbababa,roughness:.97});
 const body=gltf.scene.getObjectByName('body');
 const original=body.material;
 gltf.scene.traverse(mesh=>{if(mesh.isMesh)mesh.visible=mesh===body;});
 body.material=clay;
 for(const [name,frame] of [['idle',1],['ask',19]]){
  sample(name,frame);
  images['clay-'+name+'-'+frame]=shot(876,495,.565,.07*Math.sin(48*Math.PI/180),.771,48);
 }
 body.material=original;
 clay.dispose();
 lights.dispose();character.dispose();renderer.dispose();
 return images;
}
