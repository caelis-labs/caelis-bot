import { Euler, Quaternion, Vector3, type Object3D } from 'three';
import { gestureScore } from './gesture-score';
import { groundedPose } from './grounded-pose';
import { NearGesturePose } from './near-gesture';
import { HandPoseLayer } from './hand-pose';
import type { PerformanceFrame } from './performance';
import type { Activity } from './animation';
import { interactionBusy, type DesktopContext } from './context';

export const idleBehaviors = ['breathe','observe','weight_shift','plane_care','stretch','plane_play'] as const;
export type IdleBehavior = typeof idleBehaviors[number];
type Behavior = IdleBehavior|'focus'|'inspect'|'waiting'|'dreaming';
const active = (b:Behavior) => b==='stretch'||b==='plane_play';
const ease=(t:number)=>{t=Math.max(0,Math.min(1,t));return t*t*t*(t*(t*6-15)+10);};

/** Local behavior, independent of Agent runs. Time advances only while visible. */
export class BehaviorDirector {
 behavior:Behavior='breathe'; elapsed=0; duration=10;
 private clock=0; private activeAfter=18; private launched=false;
 private work:Activity='idle'; private hover=false;
 private hoverResponse=0;
 constructor(private random= Math.random) {}
 get active(){return active(this.behavior);}
 get phase(){return this.elapsed/this.duration;}
 get envelope(){return ease(this.elapsed/.9)*ease((this.duration-this.elapsed)/.9);}
 get touch(){return Math.max(0,this.hoverResponse);}
 /** Props are brought out for their own performance, never a permanent accessory. */
 get holdsPlane(){return this.behavior==='plane_care'||this.behavior==='plane_play'&&!this.launched;}
 touched(){this.hoverResponse=.8;}
 private select(name:Behavior,duration:number){this.behavior=name;this.elapsed=0;this.duration=duration;this.launched=false;}
 preview(name:IdleBehavior){this.select(name,name==='plane_play'?10:8);}
 reset(){this.select(this.work==='working'?'focus':this.work==='waiting'?'waiting':this.work==='dreaming'?'dreaming':'breathe',10);this.hover=false;this.hoverResponse=0;}
 update(dt:number,work:Activity,context?:DesktopContext,oneShot=false,resting=false):boolean {
  if(resting&&work==='idle'){
   if(this.behavior!=='breathe')this.select('breathe',10);
   this.elapsed=0;
   return false;
  }
  this.clock+=dt;this.elapsed+=dt;this.hoverResponse=Math.max(0,this.hoverResponse-dt);
  const hover=!!context?.pointer.hovering;
  if(hover&&!this.hover)this.hoverResponse=.8;
  this.hover=hover;
  const busy=interactionBusy(context)||hover||oneShot;
  if(work!==this.work){this.work=work;this.select(work==='working'?'focus':work==='waiting'?'waiting':work==='dreaming'?'dreaming':'breathe',12);}
  if((busy||work!=='idle')&&(this.active||this.behavior==='plane_care'))this.select(work==='working'?'focus':work==='waiting'?'waiting':work==='dreaming'?'dreaming':'breathe',10);
  if(this.elapsed>=this.duration){
   if(work==='working')this.select(this.behavior==='focus'?'inspect':'focus',12+this.random()*8);
   else if(work==='waiting')this.select('waiting',12);
   else if(work==='dreaming')this.select('dreaming',12);
   else {
    const candidates=idleBehaviors.filter(b=>b!==this.behavior&&(!active(b)||(!busy&&this.clock>=this.activeAfter)));
    const weights=candidates.map(b=>active(b) ? .30/2 : .70/4);
    let choice=this.random()*weights.reduce((a,b)=>a+b,0),index=0;
    for(;index<weights.length-1&&choice>=weights[index];index++)choice-=weights[index];
    const next=candidates[index];this.select(next,active(next)?(next==='plane_play'?10:7):10+this.random()*8);
    if(active(next))this.activeAfter=this.clock+30+this.random()*30;
   }
  }
  if(this.behavior==='plane_play'&&this.elapsed>=2.2&&!this.launched&&!busy){this.launched=true;return true;}
  return false;
 }
}

/** Critically damped, frame-rate independent; no overshoot or abrupt velocity reset. */
export class Spring {
 value=0; velocity=0;
 step(target:number,dt:number,settle=.3){
  const omega=4/settle,x=this.value-target,e=Math.exp(-omega*dt),v=this.velocity;
  this.value=target+(x+(v+omega*x)*dt)*e;
  this.velocity=(v-omega*(v+omega*x)*dt)*e;return this.value;
 }
 reset(){this.value=this.velocity=0;}
}

/** Restore pre-layer transforms even for constant tracks that PropertyMixer skips. */
export class PoseLayer {
 private bones=new Map<string,{node:Object3D; base:Quaternion; position:Vector3}>();
 private irisX=new Spring();private irisY=new Spring();
 private yaw=new Spring(); private pitch=new Spring(); private body=new Spring();
 private toss=new Spring(); private care=new Spring(); private stretch=new Spring(); private lean=new Spring();
 private sleep=new Spring();
 private standing=new Spring();
 private raise=new Spring();
 private near:NearGesturePose;
 private gestureBlend=new Spring(); private lastPerformance:PerformanceFrame|undefined;
 private hands:HandPoseLayer;
 private euler=new Euler(); private delta=new Quaternion(); private time=0;
 constructor(private root:Object3D){
  this.near=new NearGesturePose(root);
  this.hands=new HandPoseLayer(root);
  for(const name of ['root','leg.L','leg.R','knee.L','knee.R','foot.L','foot.R','head','chest','upper_arm.L','upper_arm.R','forearm.L','forearm.R','forearm_twist.L','forearm_twist.R','hand.L','hand.R','hair.L','hair.R','hair.back']){
   const node=root.getObjectByName(name.replaceAll('.','')); // GLTFLoader sanitizes bone names.
   const found=node??root.getObjectByName(name);
   if(found)this.bones.set(name,{node:found,base:found.quaternion.clone(),position:found.position.clone()});
  }
 }
 capture(){for(const b of this.bones.values()){b.base.copy(b.node.quaternion);b.position.copy(b.node.position);}this.hands.capture();}
 restore(){for(const {node,base,position}of this.bones.values()){node.quaternion.copy(base);node.position.copy(position);}this.hands.restore();this.root.rotation.y=0;}
 private rotate(name:string,x=0,y=0,z=0){const b=this.bones.get(name);if(b)b.node.quaternion.multiply(this.delta.setFromEuler(this.euler.set(x,y,z)));}
 apply(dt:number,director:BehaviorDirector,context?:DesktopContext,oneShot=false,follow?:{x:number;y:number},performance?:PerformanceFrame,localSleep=0){
  this.capture();
  this.fitShoulders();
  this.time+=dt;const t=this.time,b=director.behavior,envelope=director.envelope;
  const quiet=interactionBusy(context),hover=!!context?.pointer.hovering;
  let targetYaw=0,targetPitch=0;
  if(b!=='dreaming'&&context&&(follow||hover||b==='observe'||b==='inspect')){
   const window=context.activeWindow.frame;
   const x=follow?follow.x:hover?context.pointer.x:window?window.x+window.width/2:context.desktop.workArea.x+context.desktop.workArea.width/2;
   const y=follow?follow.y:hover?context.pointer.y:window?window.y+window.height*.6:context.actor.y+context.actor.height*.7;
   targetYaw=Math.max(-.5,Math.min(.5,(x-context.actor.x-context.actor.width/2)/380));
   targetPitch=Math.max(-.15,Math.min(.18,(context.actor.y+context.actor.height*.7-y)/320));
  }else if(b==='observe'){targetYaw=Math.sin(t*.38)*.32;}
  const strength=oneShot||quiet?0:1-localSleep;
  const bell=this.root.userData.desktopPetSoftOutfit?.version===1;
  // The hand comes up beside the temple. Let the torso lead the turn
  // during a greeting so the near curl does not swing through the cuff.
  const gaze=bell&&performance?.gesture==='wave'?1-.88*performance.amount:1;
  // In a downward glance the rear hair fan descends beside the sleeve.
  // Let the body complete wide turns instead of twisting through the cuff.
  const headYaw=bell?Math.max(-.28,Math.min(.28,targetYaw)):targetYaw;
  const yaw=this.yaw.step(headYaw*strength*gaze,dt,hover?.3:1.2),pitch=this.pitch.step(targetPitch*strength*gaze,dt,hover?.3:1.2);
  // The eyes notice a nearby pointer before a hit on the silhouette.
  // During a deliberate look, share the existing window or flight target.
  let x=targetYaw*3,y=-targetPitch*5;
  if(context&&!follow&&(hover||b!=='observe'&&b!=='inspect')){
   const {actor,pointer}=context;
   if(actor.width>0&&actor.height>0&&Number.isFinite(pointer.x)&&Number.isFinite(pointer.y)){
    const dx=(pointer.x-actor.x)/actor.width-.5,dy=(pointer.y-actor.y)/actor.height-.70;
    const near=ease((1.05-Math.hypot(dx,dy))/.4);
    x=dx*2.55*near;y=dy*3.1*near;
   }
  }
  const gain=(b==='dreaming'?0:strength)/Math.max(1,Math.hypot(x,y));
  const ix=this.irisX.step(x*gain,dt,.115),iy=this.irisY.step(y*gain,dt,.115);
  const body=this.body.step(targetYaw*.45*strength,dt,.55);
  const holding=director.holdsPlane&&!quiet&&!oneShot;
  const lift=ease(director.elapsed/1.25)*ease((director.duration-director.elapsed)/1.25);
  const care=this.care.step(holding?lift:0,dt,holding ? .48 : 1.25);
  const toss=this.toss.step(b==='plane_play'&&!quiet&&!oneShot?ease((director.elapsed-1.35)/.6)*(1-ease((director.elapsed-2.4)/.8)):0,dt,.3);
  const stretch=this.stretch.step(b==='stretch'&&!quiet&&!oneShot?Math.sin(Math.PI*director.phase)*envelope:0,dt,.45);
  const lean=this.lean.step(b==='weight_shift'&&!quiet&&!oneShot?.047*envelope*Math.sin(director.phase*Math.PI*2):0,dt,.45);
  const sleep=this.sleep.step(quiet||oneShot?0:b==='dreaming'?1:localSleep,dt,.8);
  // Keep a continuous phase across director changes and mixer wraps.
  // Move the chest (and its shoulder anchors), leaving both feet planted.
  const passive=b==='breathe'||b==='observe'||b==='weight_shift';
  const standing=this.standing.step(passive&&!hover?strength:0,dt,.65);
  const chest=this.bones.get('chest');
  if(chest&&bell){
   const phase=t*Math.PI/2+.23*Math.sin(.61*t);
   const breath=Math.sin(phase)+.08*Math.sin(2*phase);
   const shift=Math.sin(.74*t+.18*Math.sin(.4*t))*(1-.8*Math.min(1,Math.abs(lean)/.047));
   const trail=.024*standing*Math.sin(.74*t-.52);
   this.rotate('hair.L',0,0,trail);this.rotate('hair.R',0,0,trail);
   chest.node.position.y+=.012*standing*breath;
   chest.node.position.x+=.011*standing*shift;
   this.rotate('chest',.014*standing*breath,0,-.016*standing*shift);
   this.rotate('head',-.012*standing*Math.sin(t*Math.PI/2-.45),0,.010*standing*shift);
  }
  let tilt=-sleep*.1;
  this.sleepPose(sleep,Math.sin(t*1.2));
  this.root.rotation.y=body;
  this.rotate('head',pitch+care*.13, yaw-body*.35, strength*(.012*Math.sin(t*1.1)+director.touch*.035));
  this.rotate('chest',care*.025-stretch*.07-toss*.025,body*.14,lean);
  // Offsets remain small on the reused rig; follow-through trails the head/chest.
  this.rotate('upper_arm.L',stretch*.22,care*.07,-stretch*.24-care*.18);
  this.rotate('upper_arm.R',stretch*.17+toss*.15,toss*.08,stretch*.2+care*.26+toss*.18);
  this.rotate('forearm.R',care*.2-toss*.18,0,care*.16+toss*.22);
  this.rotate('forearm.L',care*.1,0,-care*.08);
  this.rotate('hair.L',0,0,strength*.014*Math.sin(t*1.1-.7));
  this.rotate('hair.R',0,0,strength*.012*Math.sin(t*1.1-1));
  this.rotate('hair.back',strength*.012*Math.sin(t*.85-.8));
  // A performance owns the whole posture. Props and one-shot clips keep their
  // own ownership, and direct interaction fades the standing pose away.
  const nearEnabled=b!=='dreaming'&&!oneShot&&b!=='plane_care'&&b!=='plane_play'&&(b!=='stretch'||bell);
  // A work cue exists for a full second before the hand starts moving.
  // Keep the outgoing wave or invitation while its spring is releasing.
  const present=!quiet&&nearEnabled&&b!=='stretch'&&!!performance?.gesture&&performance.amount>0;
  if(present)this.lastPerformance=performance;
  const blend=this.gestureBlend.step(present?performance.amount:0,dt,.36);
  const anatomical=this.root.userData.desktopPetArmMotion?.version===1;
  if(anatomical){
   const score=this.lastPerformance&&blend>.00001?gestureScore({...this.lastPerformance,amount:blend}):undefined;
   // Share one planted stance. The idle weight shift recedes as a hand
   // takes the lead, then returns without switching the whole torso.
   const sway=lean*(1-blend);
   if(score||Math.abs(sway)>.00001){
    groundedPose(this.root,(score?.shift??0)-sway*.32,(score?.drop??0)+Math.abs(sway)*.12,
     (score?.roll??0)-sway*.4,score?.pitch??0);
    this.rotate('head',0,0,-sway*.9);
   }
   if(score){
    this.rotate('chest',...score.chest);this.rotate('head',...score.head);
    tilt+=score.head[2]+score.chest[2];
    this.rotate('hair.back',-score.pitch*.35,0,-score.roll*.3);
   }
  }
  if(bell){
   // Let gravity keep the ends of the long locks out of the widened skirt.
   const turn=yaw-body*.35;
   this.rotate('hair.back',Math.max(0,-pitch)*.92);
   this.rotate('hair.L',.04+Math.max(0,-turn)*.77,0,tilt*.7-.048);
   this.rotate('hair.R',.04+Math.max(0,turn)*.77,0,tilt*.7+.048);
  }
  // Follow the same smoothed nod and release as the cheek, including when
  // a pointer leaves or feedback interrupts the thinking pose.
  const chinPitch=this.lastPerformance?.gesture==='think'?pitch*blend:0;
  // Feedback may cue a palm turn without triggering a second gesture.
  const handFrame=!quiet&&(oneShot||nearEnabled&&b!=='stretch')?performance:undefined;
  // The plane takes over with the same eased weight as the palm. A
  // boolean handoff would expose the wide clip pose at both seams.
  const raise=this.raise.step(oneShot&&handFrame?.expression==='joy'?handFrame.expressionAmount:0,dt,.68);
  this.near.apply(dt,handFrame,nearEnabled||b==='plane_care'||b==='plane_play',undefined,bell?stretch:0,care,chinPitch,raise);
  const gestureWeight=quiet?0:performance?.amount??0;
  if(!anatomical){
   if(performance?.gesture==='think')this.rotate('head',gestureWeight*.065,0,gestureWeight*-.035);
   if(performance?.gesture==='ask')this.rotate('head',0,0,gestureWeight*.07);
   if(performance?.gesture==='wave')this.rotate('head',0,0,gestureWeight*-.025);
  }
  this.hands.apply(dt,{performance:quiet||!nearEnabled?undefined:performance,dragging:context?.interaction.dragging,holding:director.holdsPlane&&!quiet&&!hover&&!oneShot});
  // Ease back as the head catches up, without a reverse glance on exit.
  const settle=1-.32*Math.max(0,Math.min(1,ix*yaw*4-iy*pitch*6));
  return {x:ix*settle,y:iy*settle};
 }
 private sleepPose(depth:number,breath:number){
  this.rotate('head',depth*.12,0,-depth*.1);
  this.rotate('chest',depth*(.018+.008*breath));
 }
 stillSleep(){this.sleepPose(1,0);}
 distributeRoll(dt:number){this.near.distributeRoll(dt);}
 // Set the fitted shoulder sockets at the sleeve seams in chest space.
 // Always start from the captured clip, including a static preview.
 private fitShoulders(){
  if(this.root.userData.desktopPetRelaxedArms?.version!==1)return;
  for(const side of ['L','R']){
   const arm=this.bones.get('upper_arm.'+side);
   if(arm)arm.node.position.x=arm.position.x+(side==='L'?.016:-.016);
  }
 }
 settle(){this.fitShoulders();this.near.reset();this.near.apply(0,undefined,true);this.hands.apply(0);this.distributeRoll(0);}
 rest(){this.near.reset();this.restore();this.hands.reset();this.irisX.reset();this.irisY.reset();this.yaw.reset();this.pitch.reset();this.body.reset();this.care.reset();this.toss.reset();this.stretch.reset();this.lean.reset();this.sleep.reset();this.standing.reset();this.raise.reset();this.gestureBlend.reset();this.lastPerformance=undefined;}
}
