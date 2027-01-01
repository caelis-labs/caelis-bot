import {Euler, Quaternion, Vector3, type Object3D, type Mesh} from 'three';
import {Spring} from './behavior';
import type {DesktopContext} from './context';
import type {DragMotion} from './drag-run';

const rad=Math.PI/180;
const up=new Vector3(0,1,0);
// Rig metres and seconds. At stock scale 3 mm is about 0.3 pt.
const contact=.003,transfer=.24,settled=.48;
const stepThrough=.55,gathered=.71;
const clamp=(u:number)=>Math.max(-1,Math.min(1,u));
const smooth=(a:number,b:number,t:number)=>{
 const u=Math.min(1,Math.max(0,(t-a)/(b-a)));
 return u*u*(3-2*u);
};
// Exact underdamped spring for a fixed target over one mixer step.
// A turn can reverse before the previous swing has settled.
class Swing {
 value=0;
 private velocity=0;
 private readonly omega:number;
 private readonly decay:number;
 private readonly rate:number;
 constructor(hz:number,damping:number){
  this.omega=2*Math.PI*hz;
  this.decay=this.omega*damping;
  this.rate=this.omega*Math.sqrt(1-damping*damping);
 }
 step(target:number,dt:number){
  const x=this.value-target,v=this.velocity;
  const e=Math.exp(-this.decay*dt),c=Math.cos(this.rate*dt),s=Math.sin(this.rate*dt)/this.rate;
  this.value=target+e*(x*c+(v+this.decay*x)*s);
  this.velocity=e*(v*c-(this.omega*this.omega*x+this.decay*v)*s);
 }
 reset(){this.value=this.velocity=0;}
}

type Entry={bone:Object3D;rotation:Quaternion;position:Vector3};
type Face={values:number[];before:number[];keys:Record<string,number>};

// This is an additive layer for the existing 95-joint Ne10 rig.
// It never moves the host window, advances the mixer or bakes an input into the GLB.
export class Ne10Response {
 // Projected travel per cycle from the planted sole at the stock yaw
 // on a 180 pt panel. DragMotion already normalizes speed for panel size.
 readonly stridePoints=131;
 private joints=new Map<string,Entry>();
 private faces:Face[]=[];
 private press=new Spring();
 private listen=new Spring();
 private sinceUp=1;
 private canTap=false;
 private engaged=false;
 private lead=new Spring();
 private follow=new Spring();
 private tip=new Spring();
 private plant=new Spring();
 private held=0;
 private down=false;
 private sinceLaunch=1;
 private amount=0;
 private heading=0;
 private pushOff=0;
 private pace=0;
 private brake=0;
 private loaded=false;
 private sinceStop=1;
 private stopAngle=0;
 private lastAngle=0;
 private momentum=0;
 private freeFlight=0;
 private support=1;
 private crossing=0;
 private freeDepth=0;
 private readonly origin:Vector3;
 private plantedAt?:number;
 private readonly solePoint=new Vector3();
 private readonly anchor=new Vector3();
 private readonly soleRotation=new Quaternion();
 private catchWeight=0;
 private land=0;
 private reach=0;
 private turnLoad=new Spring();
 private readonly sky=new Swing(3.65,.53);
 private readonly opal=new Swing(2.16,.44);
 private readonly skyLift=new Swing(4.6,.54);
 private readonly opalLift=new Swing(2.48,.5);
 private readonly chain=new Swing(3.15,.54);
 private readonly pass=new Swing(2.05,.40);
 private readonly swings=[this.sky,this.opal,this.skyLift,this.opalLift,this.chain,this.pass];
 private applied=false;
 private wave:{bone:Object3D;previous:Quaternion;lag:number}[]=[];
 private elapsed=0;
 private interval=0;
 private angle=new Euler();
 private q=new Quaternion();
 private axes=[new Vector3(),new Vector3(),new Vector3(),new Vector3(),new Vector3()];
 private rotations=[new Quaternion(),new Quaternion(),new Quaternion(),new Quaternion()];
 constructor(root:Object3D,private yaw:number){
  const names=['Pelvis','Spine','Chest','Neck','Head','Back2','Back3','Link','Pass','Plume03','Plume04','Plume05','Plume06','Plume07'];
  for(const side of ['L','R']){
   for(const n of ['Thigh','Shin','Foot','Clavicle','UpperArm','Forearm','Hand','SkyFront','OpalFront','SkyHem','OpalHem','SkyFlank','OpalFlank','Fall1','Fall2','Fall3','Tail'])names.push(n+side);
  }
  for(const name of names){
   const bone=root.getObjectByName(name);
   if(!bone)throw Error('Ne10 motion / missing joint '+name);
   this.joints.set(name,{bone,position:bone.position.clone(),rotation:bone.quaternion.clone()});
  }
  // The player centers each outfit inside a yaw pivot.
  this.origin=root.worldToLocal(this.joint('Pelvis').parent!.getWorldPosition(new Vector3()));
  root.traverse(obj=>{
   const {morphTargetDictionary:keys,morphTargetInfluences:values}=obj as Mesh;
   if(keys&&values)this.faces.push({keys,values,before:values.slice()});
  });
 }
 restore(){
  if(!this.applied)return;
  for(const {bone,position,rotation} of this.joints.values()){
   bone.position.copy(position);bone.quaternion.copy(rotation);
  }
  for(const f of this.faces)for(let i=0;i<f.values.length;i++)f.values[i]=f.before[i];
  this.applied=false;
 }
 // The idle and run weights change together on a drag. Let the waving
 // hand follow through to the new swing while legs, ears and gaze react now.
 releaseWave(){
  this.elapsed=this.interval=0;
  // Keep the elbow flexed as the shoulder drops. Align the wrist early.
  const lag={ClavicleL:.085,UpperArmL:.145,ForearmL:.24,HandL:.045};
  this.wave=Object.entries(lag).map(([name,lag])=>{
   const bone=this.joint(name);
   return {bone,previous:bone.quaternion.clone(),lag};
  });
 }
 reset(){
  this.restore();
  this.wave=[];
  this.down=this.engaged=this.canTap=false;
  this.sinceUp=1;
  this.listen.reset();
  for(const spring of this.swings)spring.reset();
  this.held=this.amount=this.heading=this.pace=this.pushOff=this.brake=0;
  this.sinceLaunch=1;
  this.loaded=false;
  this.plantedAt=undefined;
  this.crossing=0;
  this.sinceStop=1;
  this.stopAngle=this.lastAngle=this.momentum=this.freeFlight=this.catchWeight=this.land=this.reach=0;
  for(const spring of [this.press,this.lead,this.follow,this.tip,this.plant,this.turnLoad])spring.reset();
 }
 context(c?:DesktopContext){
  const active=!!(c?.interaction.pressing||c?.interaction.dragging);
  if(active&&!this.down)this.held=.093;
  const free=c&&!c.interaction.input&&!c.interaction.menu;
  if(active||!free)this.sinceUp=1;
  else if(this.canTap)this.sinceUp=0;
  this.canTap=!!(free&&c.interaction.pressing&&!c.interaction.dragging);
  // The release still belongs to the current visit. Native click recognition
  // may outlast hover dwell, e.g. on macOS with slow double-click timing.
  if(active)this.engaged=true;
  else if(!c?.pointer.hovering)this.engaged=false;
  this.down=active;
 }
 get handlingVisit(){return this.engaged||this.sinceUp<.68;}
 get landing(){return this.sinceStop<.72;}
 private get stepping(){return this.sinceStop<(this.crossing?gathered:settled);}
 step(dt:number,drag:DragMotion,amount:number,c:DesktopContext|undefined,gesture:boolean){
  if(this.wave.length){
   this.elapsed+=dt;this.interval=dt;
   if(this.elapsed>=.46)this.wave=[];
  }
  const previous=this.amount,a=this.amount=amount,active=!!c?.interaction.dragging;
  // A small look up as the pressure lifts. Full touch still requires
  // pet-touch. Re-press, drag or a real reaction takes over immediately.
  this.sinceUp=Math.min(1,this.sinceUp+dt);
  if(gesture||active)this.sinceUp=1;
  const look=smooth(.015,.118,this.sinceUp)*(1-smooth(.30,.625,this.sinceUp));
  this.listen.step(look,dt,this.sinceUp>=1?.11:.185);
  const grip=this.held>0?1:this.down?.48:0;
  this.held=Math.max(0,this.held-dt);
  this.press.step(grip,dt,grip>.7?.073:.16);
  // A stationary grip remains lightly crouched. The keyed compression
  // takes over from the pressure response while the first foot pushes off.
  const vx=drag.velocityX,vy=drag.velocityY;
  const target=active&&Math.abs(vx)>.22*Math.abs(vy)?Math.sign(vx):0;
  const mismatch=target?target-drag.yaw/this.yaw:0;
  const anticipation=clamp(mismatch*.8)*Math.sqrt(a);
  this.lead.step(anticipation,dt,.082);
  this.follow.step(this.lead.value,dt,.192);
  this.tip.step(this.follow.value,dt,.285);
  // One impulse on leaving rest. A steady jog keeps a clear line of sight.
  if(active&&previous<=.045&&a>.045)this.sinceLaunch=0;
  const age=this.sinceLaunch=Math.min(1,this.sinceLaunch+dt);
  this.pushOff=smooth(0,.094,age)*(1-smooth(.112,.364,age))*Math.sqrt(a);
  this.heading=drag.yaw/this.yaw;
  // Catch a reversal with a short flexion before the facing spring
  // crosses centre. Keep the incoming foot phase and ankle target.
  const turn=smooth(.87,1.51,Math.abs(mismatch))*a;
  this.brake=this.plant.step(turn*1.28,dt,.114);
  this.turnLoad.step(turn,dt,.244);
  // The drag clock has advanced but the feet still belong to the pose
  // on screen. Only predict the incoming (forward) shoe while airborne.
  let entry:number|undefined;
  const travelling=active&&(Math.abs(vx)+Math.abs(vy)>.01||a>=previous);
  if(this.loaded&&!travelling){
   this.loaded=false;
   this.sinceStop=0;
   this.stopAngle=this.lastAngle;
   this.momentum=previous;
   const left=this.ground('L'),right=this.ground('R');
   const ankleL=this.ankle('L'),lz=ankleL.z;
   const lx=ankleL.add(this.origin).applyAxisAngle(up,this.lastAngle).x;
   const ankleR=this.ankle('R'),rz=ankleR.z;
   const rx=ankleR.add(this.origin).applyAxisAngle(up,this.lastAngle).x;
   const height=Math.min(left,right),grounded=height<=contact;
   this.support=(grounded?left<=right:lz>rz)?1:-1;
   // Plan from the last visible stride. The step-through is for a
   // support across centre when the ankles must also exchange sides.
   // Blend up to a half stance, leaving a slow shuffle on the short stop.
   const across=Math.min(this.support>0?-lx:rx,rx-lx);
   this.crossing=smooth(.03,.09,across)*smooth(.18,.28,this.pace);
   this.freeDepth=this.support>0?rz:lz;
   this.freeFlight=smooth(contact,.041,this.support>0?left:right);
   this.plantedAt=undefined;
   if(grounded)this.plantFoot(this.support>0?'L':'R',height);
   entry=(this.support>0?217:66)/30;
  }
  this.pace=drag.pace;
  if(travelling&&a>.23)this.loaded=true;
  this.sinceStop=Math.min(1,this.sinceStop+dt);
  const t=this.sinceStop;
  if(travelling||gesture)this.momentum*=Math.exp(-dt/.082);
  // Already planted? Catch the rising leg now. If both shoes are still
  // aloft, let the contact itself lead the compression by a frame.
  const compression=Math.min(1,t/.167);
  const onFoot=compression*(2-compression);
  const loading=onFoot+(smooth(.021,.176,t)-onFoot)*this.freeFlight;
  this.catchWeight=this.momentum*loading*(1-smooth(.176,.437,t));
  this.land=this.momentum*smooth(.009,.212,t)*(1-smooth(.23,.63,t));
  this.reach=this.momentum*smooth(.052,.287,t)*(1-smooth(.307,.72,t));
  // The short, stiffer upper skirt catches up first. Leave the rear
  // panels on the authored tracks to keep the tail opening aligned.
  const stride=a*(.48+.52*this.pace);
  const sway=-this.lead.value+.65*this.land*this.stopAngle/this.yaw+.36*stride*Math.sin(drag.phase);
  const lift=.49*this.pushOff+.75*this.brake+this.catchWeight+.36*stride*Math.sin(2*drag.phase+.7);
  this.sky.step(sway,dt);
  this.opal.step(sway,dt);
  this.skyLift.step(lift,dt);
  this.opalLift.step(lift,dt);
  this.chain.step(sway,dt);
  this.pass.step(this.chain.value,dt);
  return entry;
 }
 settleFacing(target:number){
  // Maintain the incoming tangent while the feet close. Re-grips cross
  // back to DragMotion without re-starting its oscillator.
  // Let the torso finish turning with the returning leg.
  const t=this.sinceStop/(1+.35*this.crossing);
  const w=this.momentum*(1-smooth(.28,.534,t));
  // Let the knee take the initial load before turning over a fixed sole.
  const exit=this.stopAngle*(1-smooth(.085,settled,t)-.041*smooth(.405,.49,t));
  return this.lastAngle=target+(exit-target)*w;
 }
 private drape(){
  const a=this.amount,upper=clamp(this.sky.value),lower=clamp(this.opal.value);
  const high=clamp(this.skyLift.value),low=clamp(this.opalLift.value);
  // The hands pass closest to the sides partway through the jog blend.
  const gather=4*a*(1-a);
  const fold=.94*gather+1.9*this.pushOff;
  for(const side of ['L','R']){
   const sign=side==='L'?1:-1;
   this.rotate('SkyFlank'+side,-1.2*high,2.6*upper,sign*(-5.85*gather+.94*high-.52*fold)+.8*upper);
   this.rotate('OpalFlank'+side,-2.5*low,4.2*lower,sign*(-3.22*gather+1.6*low-.51*fold)+1.3*lower);
   this.rotate('SkyFront'+side,-2.8*high-.8*a,1.8*upper,1.1*upper-sign*fold);
   this.rotate('OpalFront'+side,-1.3*low-.6*a,1.7*lower,1.4*lower-sign*.54*fold);
   this.rotate('SkyHem'+side,-4.2*high+sign*1.6*upper,3.8*upper,3*upper);
   this.rotate('OpalHem'+side,-5.5*low+sign*2.7*lower,5.7*lower,4.6*lower);
  }
  // The chain is pinned at the clasp. The plate swings around its own eyelet.
  const link=clamp(this.chain.value),weight=clamp(this.pass.value);
  this.rotate('Link',-4.8*this.pushOff-2.6*high,0,6*link);
  this.rotate('Pass',-6.5*this.pushOff-4.9*low-1.6*a,8*weight,13*weight);
 }
 private joint(name:string){return this.joints.get(name)!.bone;}
 private rotate(name:string,x:number,y=0,z=0){
  this.joint(name).quaternion.multiply(this.q.setFromEuler(this.angle.set(x*rad,y*rad,z*rad,'YXZ')));
 }
 // Store the contact after yaw, in unscaled actor units. The body can
 // compress and turn over the shoe without moving the window or the root.
 private plantFoot(side:string,height:number){
  const ankle=this.ankle(side);
  this.anchor.copy(ankle).add(this.origin).applyAxisAngle(up,this.lastAngle);
  this.anchor.y-=height;
  this.soleRotation.setFromAxisAngle(up,this.lastAngle).multiply(this.q);
  this.plantedAt=this.sinceStop;
 }
 // Flex in the current knee plane. Keep foot orientation and sole height.
 private bend(side:string,drop:number,shift:number){
  const pelvis=this.joint('Pelvis'),thigh=this.joint('Thigh'+side),shin=this.joint('Shin'+side),foot=this.joint('Foot'+side);
  const t=this.sinceStop,sign=side==='L'?1:-1,free=sign!==this.support;
  const c=this.crossing,front=sign*this.stopAngle<0;
  const approach=smooth(0,transfer,t),gather=smooth(stepThrough,gathered,t);
  const weight=c*this.momentum,pivot=weight*approach*(1-gather);
  // Take the load on the leading heel or on the trailing forefoot.
  // Set pitch before measuring height so the pivot stays on the floor.
  if(free&&front&&pivot){
   this.ankle(side);
   const pitch=Math.asin(clamp(this.solePoint.set(0,0,1).applyQuaternion(this.q).y));
   foot.rotateX((pitch-4*rad)*pivot);
  }
  const height=this.stepping?this.ground(side):0;
  if(!free&&this.plantedAt===undefined&&t<transfer&&height<=contact)this.plantFoot(side,height);
  const liftOff=transfer+(1-c)*(this.plantedAt??0)/3;
  const release=this.plantedAt===undefined?1:smooth(liftOff,settled+(stepThrough-settled)*c,t);
  const hold=free?0:this.momentum*(1-release);
  const swing=4*hold*release,arc=c*swing;
  // When the forward foot lifts, open its knee and turn the toes with it.
  const leadKnee=front?arc:0;
  const [upper,lower,next,delta]=this.rotations;
  const [femur,calf,target,axis,knee]=this.axes;
  upper.multiplyQuaternions(pelvis.quaternion,thigh.quaternion);
  lower.multiplyQuaternions(upper,shin.quaternion);
  femur.copy(shin.position).applyQuaternion(upper);
  calf.copy(foot.position).applyQuaternion(lower);
  target.addVectors(femur,calf);target.y+=drop;target.x-=shift;
  if(this.stepping){
   const hip=axis.copy(thigh.position).applyQuaternion(pelvis.quaternion).add(pelvis.position);
   hip.x+=shift;hip.y-=drop;
   if(free){
    // Keep more of the running stride until the weight transfer on
    // a crossing step. An ordinary stop closes around the instep.
    const w=this.momentum*(1-smooth(c*transfer,.22+c*transfer,t));
    target.z+=(this.freeDepth-hip.z-target.z)*w;
    const close=this.momentum*(1-c)*(1-smooth(.42,settled,t));
    const turn=this.lastAngle*close*smooth(.04,.22,t);
    target.add(hip).add(this.origin);
    target.z+=.022-sign*.24*Math.sin(turn);
    target.applyAxisAngle(up,-turn);
    target.z-=.022;
    target.sub(this.origin).sub(hip);
    target.y-=height*(close+weight*(1-gather))*smooth(.11,transfer,t);
    if(weight){
     // Turn about a fixed sole point while the first foot passes.
     // The final short step returns this foot to the keyed idle stance.
     const point=knee.set(sign*(front?.12:.04),0,front?.05:-.025);
     // A shorter stride leaves less room for the pivot. Keep the leading
     // heel clear of the planted toe, easing in the spacing on late landings.
     if(this.plantedAt!==undefined){
      const overlap=sign*(point.x-this.anchor.x)+(front?.075:0);
      if(overlap>0)point.x-=sign*Math.min(.055,overlap)*smooth(this.plantedAt,transfer,t);
     }
     point.applyAxisAngle(up,-this.lastAngle).sub(this.origin).sub(hip).sub(this.soleOffset(sign,front));
     point.y=target.y;
     target.lerp(point,pivot);
     target.y+=weight*4*(.031*approach*(1-approach)+(front?.01:.045)*gather*(1-gather));
    }
   }else if(hold){
    const planted=knee.copy(this.anchor).applyAxisAngle(up,-this.lastAngle).sub(this.origin).sub(hip);
    target.lerp(planted,hold);
    // Fold the heel back under the knee as the shoe passes the pivot.
    target.y+=.04*swing+.105*arc;
    target.x+=sign*(.057*swing-.04*arc);
    target.z-=.04*arc;
    // The advancing knee lifts both front panels across their shared seam.
    if(arc)for(const panel of ['L','R']){
     const lift=(front?17:5)*arc*(panel===side?1:.6);
     this.rotate('SkyFront'+panel,-1.2*lift);
     this.rotate('OpalFront'+panel,-lift);
    }
   }
   const limit=femur.length()+calf.length()-.003;
   const room=Math.sqrt(Math.max(0,limit*limit-target.x**2-target.y**2));
   target.z=Math.min(room,Math.max(-room,target.z));
  }
  const l=target.length();axis.copy(target).normalize();
  const along=(l*l+femur.lengthSq()-calf.lengthSq())/(2*l);
  const radius=Math.sqrt(Math.max(0,femur.lengthSq()-along*along));
  // A planted ankle can move across the hip in local space. Carry the
  // authored bend plane slightly into the pivot instead of projecting
  // the thigh alone, which can flip the knee away from the toes.
  if(hold)knee.crossVectors(calf,femur).applyAxisAngle(up,(this.stopAngle-this.lastAngle)*hold*.15).cross(axis);
  else knee.copy(femur).addScaledVector(axis,-axis.dot(femur));
  if(knee.lengthSq()<1e-10)knee.set(0,0,1).addScaledVector(axis,-axis.z);
  // Slightly open the line of support while loading. Without it an
  // inward-pointing free knee can close against the other inner thigh.
  knee.setLength(radius);
  const open=sign*(drop*.44+.019*this.land+.045*leadKnee);
  knee.x+=open;knee.addScaledVector(axis,-axis.x*open);
  knee.setLength(radius).addScaledVector(axis,along);
  target.sub(knee);
  next.setFromUnitVectors(femur.normalize(),knee.normalize()).multiply(upper);
  thigh.quaternion.copy(pelvis.quaternion).invert().multiply(next);
  delta.setFromUnitVectors(calf.normalize(),target.normalize()).multiply(lower);
  shin.quaternion.copy(next).invert().multiply(delta);
  foot.quaternion.premultiply(next.copy(delta).invert().multiply(lower));
  if(hold){
   const local=this.q.setFromAxisAngle(up,-this.lastAngle).multiply(this.soleRotation);
   foot.quaternion.slerp(local.premultiply(delta.invert()),hold*(1-.58*leadKnee));
  }
 }
 // Crossfading two valid FK poses can drive a shoe below the virtual floor.
 // Sample the three extrema of the authored outsole in actor-local metres.
 private ankle(side:string){
  const [p,v]=this.axes;
  const q=this.q.identity();
  p.set(0,0,0);
  for(const name of ['Pelvis','Thigh'+side,'Shin'+side,'Foot'+side]){
   const b=this.joint(name);
   p.add(v.copy(b.position).applyQuaternion(q));q.multiply(b.quaternion);
  }
  return p;
 }
 // Ankle orientation in this.q includes the authored heel roll.
 private soleOffset(sign:number,heel:boolean){
  return this.solePoint.set((heel?sign:-sign)*.0015,-.111,heel?-.06406:.19071).applyQuaternion(this.q);
 }
 private ground(side:string){
  const p=this.ankle(side),s=side==='L'?1:-1;
  return p.y+Math.min(this.soleOffset(s,true).y,this.soleOffset(s,false).y,
   this.solePoint.set(-s*.0015,-.10924,.19352).applyQuaternion(this.q).y);
 }
 apply(){
  if(this.applied)return;
  const a=this.amount,lead=this.lead.value,lag=this.follow.value,tip=this.tip.value;
  const grip=this.press.value*(1-a)*(1-a),plant=this.brake;
  const listen=Math.max(0,this.listen.value)*(1-a);
  const catchFoot=this.catchWeight,land=this.land,reach=this.reach;
  const swivel=Math.min(1,this.turnLoad.value*1.64);
  // A settling hem or pendant can outlast the body response.
  const still=!this.wave.length&&Math.max(a,grip,plant,listen,land,reach,swivel,Math.abs(lead),Math.abs(lag),Math.abs(tip))<1e-5;
  if(still&&this.swings.every(s=>Math.abs(s.value)<1e-5))return;
  for(const {bone,position,rotation} of this.joints.values()){
   position.copy(bone.position);rotation.copy(bone.quaternion);
  }
  for(const f of this.faces)for(let i=0;i<f.values.length;i++)f.before[i]=f.values[i];
  this.applied=true;
  this.drape();
  if(still)return;
  for(const {bone,previous,lag} of this.wave){
   const remain=1-smooth(.215,.46,this.elapsed);
   previous.slerp(bone.quaternion,1-Math.exp(-this.interval/Math.max(.001,lag*remain)));
   bone.quaternion.copy(previous);
  }
  // Follow the second contact, then rise back over the returning foot.
  const transferWeight=this.crossing*this.momentum*smooth(.09,.32,this.sinceStop)*(1-smooth(.40,.67,this.sinceStop));
  const drop=.039*grip+.025*plant+.056*catchFoot+.008*land+.019*transferWeight;
  const shift=this.support*(.019*land+.009*reach-.093*transferWeight);
  const hips=this.joint('Pelvis');
  if(drop>.000005||Math.abs(shift)>.000005||this.stepping){
   const clearance=grip*15.5+plant*8.5;
   for(const side of ['L','R']){
    this.bend(side,drop,shift);
    this.rotate('SkyFront'+side,-clearance-14*catchFoot-3.6*land);
    this.rotate('OpalFront'+side,-clearance-10*catchFoot-2*land);
   }
   hips.position.y-=drop;hips.position.x+=shift;
   this.rotate('Link',-10.2*grip-11.7*plant-14*catchFoot-3*land);
   this.rotate('Pass',-6.3*grip-4.5*plant-5*catchFoot);
  }
  const sprint=(this.pace-.52)*a;
  const drive=Math.min(1.1,this.pushOff+.71*plant);
  const trail=this.stopAngle/this.yaw;
  this.rotate('Spine',3.7*grip+8.6*drive+2.7*sprint+3.2*land+1.9*catchFoot,1.8*lead,-4.15*lead+this.support*3*land);
  this.rotate('Chest',2.6*grip+3.4*drive+.6*sprint+1.8*land+.79*catchFoot,2.3*lead+3*trail*reach,-2.6*lead);
  this.rotate('Neck',-1.1*grip-1.1*sprint-1.34*swivel-4.1*drive-2.84*land,5.8*lead,3.3*lead);
  this.rotate('Head',2.7*grip-5.4*drive-1.65*sprint-6.6*listen-2.6*land-3.9*reach,13.3*lead-4.8*listen+6*reach*trail,-2.8*grip-7.3*listen-4.6*reach*this.support);
  for(const side of ['L','R']){
   const sign=side==='L'?1:-1;
   this.rotate('Clavicle'+side,0,0,-sign*(1.06*swivel+.56*plant));
   this.rotate('UpperArm'+side,1.5*grip+.9*swivel-3.6*catchFoot+sign*this.support*7*land,0,sign*(grip*2.9+swivel*5.41+drive*4.9+catchFoot*4.2));
   const elbow=this.axes[0].copy(this.joint('Forearm'+side).position).applyQuaternion(this.joint('UpperArm'+side).quaternion);
   const forward=smooth(-.111,.026,elbow.z);
   this.rotate('Forearm'+side,-10.3*grip-(side==='L'?8.5:3.8)*listen+(18.4*forward-1.8)*swivel-6.8*land);
   this.rotate('Hand'+side,-2.8*grip+8*land-5.3*reach);
   this.rotate('Fall1'+side,7.3*Math.max(0,sign*lead));
   this.rotate('Fall2'+side,2.3*plant+1.7*sprint+4.6*Math.abs(lag),-6.8*lag,-3.59*lead);
   this.rotate('Fall3'+side,-3.5*plant+3.4*sprint,-22.9*lag,7.9*tip);
   this.rotate('Tail'+side,-3.6*grip+4.4*sprint,-11.6*tip,5.6*tip);
  }
  this.rotate('Back2',.95*grip+1.9*sprint+12.*Math.abs(lag),-4.5*lag);
  this.rotate('Back3',-3.2*grip-3.6*plant+4.4*sprint,-29.3*tip,-4.2*lag);
  this.rotate('Plume03',1.2*plant,-7.3*lag);
  this.rotate('Plume04',2.4*grip,-13.6*lag+3.1*this.heading*a);
  this.rotate('Plume05',-4.7*grip,-13.3*tip);
  this.rotate('Plume06',-6.5*grip,-6.1*tip+2.7*this.heading*a);
  this.rotate('Plume07',-6.3*plant+5.2*tip,-3.8*tip);
  if(a<.9999)hips.position.y-=Math.min(0,this.ground('L'),this.ground('R'));
  const gaze=clamp(lead*.65+.032*this.heading*a);
  for(const {keys,values} of this.faces){
   const push=(key:string,w:number)=>{
    const i=keys[key];if(i!==undefined)values[i]+=(1-values[i])*Math.min(1,Math.max(0,w));
   };
   if(keys.Left!==undefined){
    values[keys.Left]*=1-Math.abs(gaze);
    values[keys.Right]*=1-Math.abs(gaze);
    push(gaze>0?'Right':'Left',Math.abs(gaze));push('Up',grip*.39);
   }
   push('Fold.R',grip*.82+Math.max(0,lead)*.41+drive*.18);
   push('Fold.L',grip*.58+Math.max(0,-lead)*.51+.58*listen);
   if(keys.Smirk!==undefined){
    // The eyebrow keys share the same facial vertices as the smile.
    const add=listen*.187;
    values[keys.Concentrate]*=1-add;
    push('Smirk',add);
   }
   if(keys.Blink!==undefined){
    const t=grip*.39,eye=keys.SmirkEye;
    values[keys.HalfLid]+=(1-values[keys.Blink]-values[keys.HalfLid])*t;
    values[eye]*=1-t;
   }
  }
 }
}
