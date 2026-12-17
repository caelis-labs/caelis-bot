import { SkinnedMesh, type Object3D } from 'three';

// Both bundled Caelis GLBs share one verified body. A costume owns only
// these two top-level layers, with no expression or camera morphs.
function wardrobe(root:Object3D){
 const hair=root.getObjectByName('Caelis_hair');
 if(!(hair instanceof SkinnedMesh))throw new Error('Missing costume rig');
 const {skeleton}=hair;
 const layers=['Caelis_clothing','Caelis_accessories'].map(name=>{
  const layer=root.getObjectByName(name);
  if(layer?.parent!==root)throw new Error('Missing garment layer');
  const meshes:SkinnedMesh[]=[];
  layer.traverse(mesh=>{
   if(!(mesh instanceof SkinnedMesh))return;
   if(mesh.skeleton!==skeleton||mesh.morphTargetInfluences?.length)throw new Error('Incompatible garment');
   meshes.push(mesh);
  });
  if(!meshes.length)throw new Error('Empty garment');
  return {layer,meshes};
 });
 return {root,skeleton,layers};
}

// Complete both checks before changing the live scene. Returning the retired
// meshes to the spare GLB also gives its disposer the correct ownership.
export function exchangeCostume(live:Object3D,spare:Object3D){
 const a=wardrobe(live),b=wardrobe(spare);
 if(a.skeleton.bones.length!==b.skeleton.bones.length||a.skeleton.bones.some((bone,i)=>
  bone.name!==b.skeleton.bones[i].name||!a.skeleton.boneInverses[i].equals(b.skeleton.boneInverses[i])
 ))throw new Error('Incompatible bind pose');
 for(const [from,to] of [[a,b],[b,a]]){
  for(const {layer,meshes} of from.layers){
   to.root.add(layer);
   // Passing the original bind matrix prevents Three from treating a
   // mid-stride leg or waving arm as the new rest pose.
   for(const mesh of meshes)mesh.bind(to.skeleton,mesh.bindMatrix);
  }
 }
 const old=live.userData;
 live.userData=spare.userData;spare.userData=old;
}
