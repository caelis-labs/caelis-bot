import { Euler, Mesh, PropertyBinding, Quaternion, type Object3D } from 'three';
import type { PointerBinding } from './assets';
import { Spring } from './behavior';
import type { DesktopContext } from './context';
import type { DragMotion } from './drag-run';

const clamp=(v:number)=>Math.max(-1,Math.min(1,v));
const looks=['LookLeft','LookRight','LookUp','LookDown'] as const;

type Joint={node:Object3D;before:Quaternion};
function axis(){return {x:new Spring(),y:new Spring()};}
function follow(pair:ReturnType<typeof axis>,x:number,y:number,dt:number,settle:number){
 pair.x.step(x,dt,settle);pair.y.step(y,dt,settle);
}

/** A model opts in by mapping its own joints and painted eye mesh. The
 * animation mixer still owns every pose underneath this temporary layer. */
export class PointerPose {
 private eyes=axis();private head=axis();private chest=axis();private tail=axis();private tip=axis();private hair=axis();
 private rotation=new Quaternion();private euler=new Euler();
 private applied=false;
 private joints:Joint[]=[];
 private irises:{weights:number[];keys:Record<string,number>;before:number[]}[]=[];

 static bind(root:Object3D,map:PointerBinding,turn:number){
  const pose=new PointerPose(turn,map);
  const node=(name:string)=>root.getObjectByName(PropertyBinding.sanitizeNodeName(name));
  for(const name of [map.head,map.chest,...map.tail??[],...map.hair??[]]){
   const joint=node(name);
   if(!joint)return;
   pose.joints.push({node:joint,before:new Quaternion()});
  }
  if(!map.eyes)return pose;
  let incomplete=false;
  node(map.eyes)?.traverse(mesh=>{
   if(!(mesh instanceof Mesh))return;
   const keys=mesh.morphTargetDictionary,weights=mesh.morphTargetInfluences;
   if(keys&&weights&&[...looks,'Joy','Blink'].every(name=>Number.isFinite(weights[keys[name]]))){
    pose.irises.push({keys,weights,before:looks.map(()=>0)});
   }else incomplete=true;
  });
  return !incomplete&&pose.irises.length?pose:undefined;
 }
 private constructor(private turn:number,private map:PointerBinding){}

 restore(){
  if(!this.applied)return;
  for(const joint of this.joints)joint.node.quaternion.copy(joint.before);
  for(const eye of this.irises)looks.forEach((name,i)=>eye.weights[eye.keys[name]]=eye.before[i]);
  this.applied=false;
 }
 rest(){
  this.restore();
  for(const pair of [this.eyes,this.head,this.chest,this.tail,this.tip,this.hair]){pair.x.reset();pair.y.reset();}
 }
 private rotate(joint:Joint,x:number,y:number,z:number){
  joint.before.copy(joint.node.quaternion);
  joint.node.quaternion.premultiply(this.rotation.setFromEuler(this.euler.set(x,y,z,'YXZ')));
 }
 update(dt:number,context:DesktopContext|undefined,suppressGaze:boolean,drag:DragMotion){
  const gain=this.map.inertia??1,velocityX=drag.velocityX*gain,velocityY=drag.velocityY*gain;
  let x=0,y=0;
  if(context&&!suppressGaze&&!context.interaction.dragging&&!context.interaction.menu&&!context.interaction.pressing&&context.actor.width>0&&context.actor.height>0){
   // Native Y points up. Hit testing follows the opaque silhouette, whereas
   // gaze starts just outside the window and fades with distance.
   const {pointer,actor}=context;
   const [ox,oy]=this.map.origin??[.5,.66];
   const dx=(pointer.x-actor.x)/actor.width-ox,dy=(pointer.y-actor.y)/actor.height-oy;
   const proximity=Math.min(1,Math.max(0,(1.12-Math.hypot(dx,dy))/.43));
   x=clamp(dx*2.5)*proximity;y=clamp(dy*3.2)*proximity;
  }
  follow(this.eyes,x,y,dt,.105);
  // A focused panel can coexist with the pet. Keep the gaze while the
  // user types, but leave the upper body to its current activity.
  const movingHead=!context?.interaction.input;
  follow(this.head,movingHead?x:0,movingHead?y:0,dt,.41);
  follow(this.chest,velocityX,velocityY,dt,.21);
  follow(this.tail,velocityX,velocityY,dt,.36);
  follow(this.tip,this.tail.x.value,this.tail.y.value,dt,.32);

  follow(this.hair,this.head.x.value,this.head.y.value,dt,.27);
  this.apply();
 }
 // Activity and feedback changes can redraw immediately between two ticks.
 // Reapply the sampled pose without consuming another snapshot or advancing time.
 apply(){
  if(this.applied)return;
  const hx=this.head.x.value,hy=this.head.y.value;
  const cx=this.chest.x.value,cy=this.chest.y.value;
  const tx=this.tail.x.value,ty=this.tail.y.value;
  // The tail root trails the chest in pelvis space. The flukes continue
  // through a change of course before settling back into the authored swish.
  const fx=this.tip.x.value-cx*.45,fy=this.tip.y.value-cy*.45;
  const [head,chest,base,bend,fan]=this.joints;
  this.rotate(head,-.15*hy+.045*cy,this.turn*.62*hx+.085*cx,-.035*hx+.065*cx);
  this.rotate(chest,.115*cy,.028*hx+.13*cx,-.135*cx);
  if(this.map.tail){
   this.rotate(base,-.21*ty,.19*tx,-.085*ty+.075*tx);
   this.rotate(bend,.18*fy,-.14*fx,.24*fx-.13*fy);
   this.rotate(fan,-.24*fy,.13*fx,.29*fx+.11*fy);
  }
  const sway=this.hair.x.value-hx,drop=this.hair.y.value-hy;
  for(let i=this.map.tail?5:2;i<this.joints.length;i++){
   const lock=this.joints[i];
   this.rotate(lock,-.08*drop+.045*cy,.10*sway,.08*sway-.073*cx);
  }
  // Share a single displacement budget diagonally. The eye leads the head
  // and eases partway back once the head has caught up.
  const u=this.eyes.x.value-.30*hx,v=this.eyes.y.value-.30*hy;
  const amount=[-u,u,v,-v];
  for(const {keys,weights,before} of this.irises){
   const closed=Math.min(1,weights[keys.Blink]+weights[keys.Joy]);
   const open=(1-closed)**2*(1-.38*(weights[keys.Focus]??0));
   const gain=open/Math.max(1,Math.abs(u)+Math.abs(v));
   looks.forEach((key,i)=>{
    before[i]=weights[keys[key]];
    weights[keys[key]]+=Math.max(0,amount[i])*gain;
   });
  }
  this.applied=true;
 }
}
