import { SkinnedMesh, type Skeleton, type BufferGeometry, type Object3D } from 'three';

// Only the animated, original blouse needs extra room for the shared
// raised-arm pose. The authored source, static previews and body stay
// untouched. An offline viewer can put the same garment back on repeatedly.
const fitted=new WeakSet<BufferGeometry>();
export function fitSageSleeves(root:Object3D){
 const outfit=root.userData.desktopPetSoftOutfit;
 if(outfit?.version!==1||outfit.longBell)return;
 root.getObjectByName('Caelis_clothing')?.traverse(mesh=>{
  if(!(mesh instanceof SkinnedMesh)||Array.isArray(mesh.material)||mesh.material.name!=='Caelis / garden cream cotton')return;
  const {geometry}=mesh;
  if(fitted.has(geometry))return;
  const p=geometry.getAttribute('position'),normal=geometry.getAttribute('normal');
  // Keep the full allowance across the fold as either arm swings past
  // the torso. A quartic falloff tapers it inside the same seam boundary.
  // Maximum displacement is about one point on the 180 × 240 canvas.
  for(let i=0;i<p.count;i++){
   const x=p.getX(i),y=p.getY(i),z=p.getZ(i);
   const r2=((Math.abs(x)-.162)/.049)**2+((y-.905)/.052)**2+((z+.016)/.07)**2;
   if(r2>4.6)continue;
   const d=.012*Math.exp(-r2*r2);
   p.setXYZ(i,x+normal.getX(i)*d,y+normal.getY(i)*d,z+normal.getZ(i)*d);
  }
  p.needsUpdate=true;
  fitted.add(geometry);
 });
}

export function actorSkeleton(root:Object3D){
 // A Ne10 change only loads the garments. Their bind skeleton stands in
 // for the live bones until the whole set has passed validation.
 const mesh=root.getObjectByName('Caelis_hair')??root.getObjectByName('Ne10_hair')
  ??root.getObjectByName('Caelis_clothing')?.getObjectByProperty('isSkinnedMesh',true);
 if(!(mesh instanceof SkinnedMesh))throw new Error('Missing costume rig');
 return mesh.skeleton;
}

// The imported rig can sit inside a centering pivot. Keep both replaceable
// layers on the original scene so the pivot and mixer survive a change.
function wardrobe(actor:Object3D){
 const skeleton=actorSkeleton(actor);
 const root=actor.getObjectByName('Caelis_clothing')?.parent;
 if(!root)throw new Error('Missing actor scene');
 const layers=['Caelis_clothing','Caelis_accessories'].map(name=>{
  const layer=root.getObjectByName(name);
  const rigid=name==='Caelis_accessories'&&layer?.parent===skeleton.getBoneByName('head');
  if(!layer||(!rigid&&layer.parent!==root))throw new Error('Missing garment layer');
  const meshes:SkinnedMesh[]=[];
  layer.traverse(mesh=>{
   if(!(mesh instanceof SkinnedMesh))return;
   if(mesh.skeleton!==skeleton||mesh.morphTargetInfluences?.length)throw new Error('Incompatible garment');
   meshes.push(mesh);
  });
  if(!rigid&&!meshes.length)throw new Error('Empty garment');
  return {layer,meshes,rigid};
 });
 return {root,skeleton,layers};
}

// Complete both checks before changing the live scene. Returning the retired
// meshes to the spare GLB also gives its disposer the correct ownership.
export function exchangeCostume(live:Object3D,spare:Object3D){
 const a=wardrobe(live),b=wardrobe(spare);
 checkBindPose(a.skeleton,b.skeleton);
 for(const [from,to] of [[a,b],[b,a]]){
  for(const {layer,meshes,rigid} of from.layers){
   const parent=rigid?to.skeleton.getBoneByName('head')!:to.root;
   parent.add(layer);
   // Passing the original bind matrix prevents Three from treating a
   // mid-stride leg or waving arm as the new rest pose.
   for(const mesh of meshes)mesh.bind(to.skeleton,mesh.bindMatrix);
  }
 }
 const old=a.root.userData;
 a.root.userData=b.root.userData;b.root.userData=old;
}

export function checkBindPose(a:Skeleton,b:Skeleton){
 if(a.bones.length!==b.bones.length||a.bones.some((bone,i)=>
  bone.name!==b.bones[i].name||!a.boneInverses[i].equals(b.boneInverses[i])
 ))throw new Error('Incompatible bind pose');
}
