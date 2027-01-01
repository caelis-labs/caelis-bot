import { AnimationMixer, LoopOnce, LoopRepeat, type AnimationAction, AnimationClip, type Object3D } from 'three';

export type Activity = 'idle' | 'working' | 'waiting' | 'dreaming';
export const activities:readonly Activity[] = ['idle','working','waiting','dreaming'];
export type Gesture = 'attention' | 'nod' | 'celebrate';
export const gestures:readonly Gesture[] = ['attention','nod','celebrate'];
export type Feedback = Gesture | 'touch' | 'waiting' | 'greet';
export type ClipMapping = {
 rig?:'desktop-pet-v1';
 idle:readonly string[];
 intervals?:Record<string,[number,number]>;
 lift?:string;
 run?:{clip?:string;yaw:number;strideHz:[number,number]};
 activities?:Partial<Record<Exclude<Activity,'idle'>,string>>;
 feedback?:Partial<Record<Feedback,string>>;
};

/** Optional timed accents play once over a neutral loop, independently of feedback. */
export class CharacterAnimation {
 readonly mixer:AnimationMixer;
 private dragClip?:AnimationAction;
 readonly liftDuration?:number;
 private amount=0;private phase=0;
 private actions = new Map<string,AnimationAction>();
 private readonly replays=new Map<AnimationAction,AnimationAction>();
 private idle:AnimationAction[];
 private idleAction:AnimationAction;
 private current:AnimationAction;
 private quietRest:AnimationAction;
 private timers=new Map<AnimationAction,number>();
 private activity:Activity='idle';
 private reduced=false;
 private transition:'idle'|'base'|undefined;
 private fadeElapsed=0;private fadeSeconds=.4;private weights:number[]=[];
 private blend:Map<AnimationAction,number>|undefined;
 feedback:Feedback|undefined;

 constructor(private root:Object3D, clips:AnimationClip[], private mapping:ClipMapping, {
  strict=false, quietIdle=false, random=Math.random,
 }:{strict?:boolean;quietIdle?:boolean;random?:()=>number}={}) {
  this.random=random;
  this.quietIdle=quietIdle;
  const names=new Set([...mapping.idle,...Object.values(mapping.activities??{}),...Object.values(mapping.feedback??{})]);
  const available=new Map(clips.filter(clip=>clip.duration>0).map(clip=>[clip.name,clip]));
  for(const name of names)if(strict&&!available.has(name))throw new Error(`Missing character clip: ${name}`);
  this.mixer=new AnimationMixer(root);
  for(const name of names){
   const clip=available.get(name);
   if(clip)this.actions.set(name,this.mixer.clipAction(clip));

  }
  const name=mapping.lift??mapping.run?.clip;
  if(name){
   const clip=available.get(name);
   if(clip){
    this.dragClip=this.mixer.clipAction(clip);
    if(mapping.lift)this.liftDuration=clip.duration;
   }else if(strict)throw new Error('Missing drag clip: '+name);
  }
  this.idle=mapping.idle.flatMap(name=>this.actions.get(name)??[]);
  if(!this.idle.length)this.idle=[this.mixer.clipAction(new AnimationClip('',1,[]))];
  for(const name of Object.keys(mapping.intervals??{})){
   const action=this.actions.get(name);
   if(action)this.timers.set(action,0);
  }
  this.resetTimers();
  this.idleAction=this.current=this.idle[0];
  this.allActions=[...new Set([...this.actions.values(),...this.idle])];
  this.quietRest=this.mixer.clipAction(this.current.getClip().clone());
  this.play(this.current,undefined,false);
  this.mixer.addEventListener('finished',this.finished);
  this.mixer.addEventListener('loop',this.looped);
 }
 private readonly random:()=>number;
 private readonly quietIdle:boolean;
 private readonly allActions:AnimationAction[];

 get clip(){return this.current.getClip().name;}
 get progress(){return this.current.time/this.current.getClip().duration;}
 get oneShot(){return this.feedback!==undefined;}
 get idleAccent(){return this.activity==='idle'&&this.timers.has(this.current);}
 get animates(){return this.reduced?this.quietIdle&&this.idle[0].getClip().tracks.length>0:this.actions.size>0;}

 private delay(action:AnimationAction){
  const [min,max]=this.mapping.intervals![action.getClip().name];
  return min+this.random()*(max-min);
 }
 private resetTimers(){
  for(const action of this.timers.keys()){
   this.timers.set(action,action.getClip().name===this.mapping.activities?.working?0:this.delay(action));
  }
 }
 private schedule(seconds:number,busy:boolean){
  if(this.activity!=='idle'&&this.activity!=='working')return;
  if(busy||this.amount>0){
   if(this.timers.has(this.current))this.play(this.idle[0]);
   return;
  }
  if(this.current!==this.idle[0]||this.blend)return;
  let due:AnimationAction|undefined;
  for(const [action,left] of this.timers){
   const work=action.getClip().name===this.mapping.activities?.working;
   if(work!==(this.activity==='working'))continue;
   this.timers.set(action,left-seconds);
   if(left<=seconds)due=action;
  }
  if(!due)return;
  // Avoid back-to-back accents when two clocks mature together.
  for(const [action,left] of this.timers){
   if(action!==due&&left<5)this.timers.set(action,5);
  }
  this.play(due);
 }
 private finished=({action}:{action:AnimationAction})=>{
  if(action===this.current&&(this.oneShot||this.timers.has(action)))this.transition='base';
 };
 private looped=({action}:{action:AnimationAction})=>{
  if(!this.timers.size&&action===this.current&&!this.oneShot&&this.activity==='idle'&&!this.reduced&&this.idle.length>1)this.transition='idle';
 };
 private base(){
  if(this.reduced)return this.idle[0];
  if(this.activity==='idle')return this.idleAction;
  const action=this.actions.get(this.mapping.activities?.[this.activity]??'');
  return action&&!this.timers.get(action)?action:this.idleAction;
 }
 // A fading clip still contributes to redraws, even when clamped at its end.
 // Give a replay its own clock, sharing the authored tracks and mixer bindings.
 private replay(action:AnimationAction,weights:Map<AnimationAction,number>){
  if(!weights.get(action))return action.reset();
  let other=this.replays.get(action);
  if(!other){
   const clip=action.getClip();
   other=this.mixer.clipAction(new AnimationClip(clip.name,clip.duration,clip.tracks,clip.blendMode));
   this.replays.set(action,other);
   this.allActions.push(other);
   weights.set(other,0);
  }
  if(!weights.get(other))return other.reset();
  // Bound bursts to two actions per clip. Continue the more recent one.
  if(action.isRunning()||other.isRunning())return action.time<other.time?action:other;
  // Both are holding the same final frame. Keep it on one clock.
  other.setEffectiveWeight(weights.get(other)!+weights.get(action)!);
  weights.set(other,other.weight);
  weights.set(action,0);
  return action.reset();
 }
 private play(next:AnimationAction,feedback?:Feedback,fade=true,fadeSeconds=.4){
  if(fade&&this.current.isRunning()){
   if(next===this.current&&feedback===this.feedback)return;
   if(feedback!==undefined&&this.oneShot&&this.clip===next.getClip().name){
    // Aliases such as touch and nod share the in-flight gesture.
    this.feedback=feedback;return;
   }
  }
  const weights=new Map(this.allActions.map(action=>[action,action.isScheduled()&&action.enabled?action.weight:0]));
  if(this.timers.has(next))this.timers.set(next,this.delay(next));
  const once=feedback!==undefined||this.timers.has(next);
  if(feedback!==undefined)next=this.replay(next,weights);
  else if(!next.isRunning()||this.oneShot&&next===this.current)next.reset();
  next.setEffectiveTimeScale(1).setLoop(once?LoopOnce:LoopRepeat,Infinity);
  next.clampWhenFinished=once;
  if(fade){this.blend=weights;this.fadeElapsed=0;this.fadeSeconds=fadeSeconds;next.setEffectiveWeight(weights.get(next)??0);}
  else {this.mixer.stopAllAction();this.blend=undefined;next.reset().setEffectiveWeight(1);}
  this.current=next;this.feedback=feedback;next.play();
  // Start a rigged crossfade alongside the procedural layers on the next
  // tick. Sampling just the mixer here would discard the current gesture.
  if(!fade||!this.mapping.rig)this.sample(0);
 }
 // Scale the whole activity crossfade as a single layer. Preserve the
 // unscaled weights for synchronous feedback, reversal and the next tick.
 setDrag(phase:number,amount:number){
  if(!this.dragClip)return;
  this.amount=amount<.00001?0:amount;
  this.phase=phase;
 }
 private sample(seconds:number){
  const drag=this.dragClip,amount=this.amount;
  if(!drag||amount===0){if(drag?.isScheduled())drag.stop();this.mixer.update(seconds);return;}
  drag.play().paused=true;
  drag.time=this.phase/(Math.PI*2)*drag.getClip().duration;
  drag.setEffectiveWeight(amount);
  for(let i=0;i<this.allActions.length;i++){
   const action=this.allActions[i];
   this.weights[i]=action.weight;action.weight*=1-amount;
  }
  this.mixer.update(seconds);
  for(let i=0;i<this.allActions.length;i++)this.allActions[i].weight=this.weights[i];
 }
 setReducedMotion(value:boolean){
  if(value===this.reduced)return;
  this.rest(value);
 }
 get enteringDream(){return this.activity==='dreaming'&&!!this.blend;}
 fadeToBase(activity=this.activity,held=false,seconds=.4){
  this.activity=activity;
  this.resetTimers();
  // Cancel feedback immediately but keep its current pose in the crossfade.
  // A held timed accent would be cancelled on the next tick, spending
  // its cooldown unseen. Let the scheduler start it after release.
  this.play(held?this.idle[0]:this.base(),undefined,true,seconds);
 }
 setActivity(activity:Activity,animate=true){
  if(activity===this.activity)return;
  this.activity=activity;
  if(!animate||this.reduced||activity==='dreaming'){this.rest();return;}
  this.resetTimers();
  // Completed feedback resolves against the newest activity, even while its
  // previous base is still fading. A waiting cue can start on a quiet entry.
  if(!this.oneShot||this.feedback==='greet'){
   if(activity!=='waiting'||!this.react('waiting'))this.play(this.base());
  }
 }
 // Only seek while the stride hides the idle track. Short drags never seek.
 enterIdleAt(seconds:number){
  if(this.amount<.985||this.activity!=='idle'||this.current!==this.idleAction||this.feedback)return;
  this.idleAction.time=seconds%this.idleAction.getClip().duration;
 }
 react(feedback:Feedback,seconds=.4){
  const next=this.actions.get(this.mapping.feedback?.[feedback]??'');
  if(!next||this.reduced||this.activity==='dreaming')return false;
  this.play(next,feedback,true,seconds);return true;
 }
 rest(reduced=this.reduced){
  if(reduced)this.amount=0;
  this.reduced=reduced;this.transition=undefined;this.resetTimers();this.play(this.base(),undefined,false);
  if(this.reduced)this.update(0);
 }
 update(seconds:number,busy=false){
  if(this.reduced){
   if(this.quietIdle){
    // Blend a slow idle into its authored first frame to also reduce amplitude.
    this.quietRest.reset().setEffectiveWeight(.82).play();this.quietRest.paused=true;
    this.current.setEffectiveWeight(.18);this.mixer.update(seconds*.5);
   }
   return;
  }
  if(this.timers.size)this.schedule(seconds,busy);
  if(this.blend){
   this.fadeElapsed+=seconds;
   const t=Math.min(1,this.fadeElapsed/this.fadeSeconds),weight=t*t*t*(t*(t*6-15)+10);
   for(const [action,from]of this.blend)action.setEffectiveWeight(from+(Number(action===this.current)-from)*weight);
   if(t===1){for(const action of this.allActions)if(action!==this.current)action.stop();this.blend=undefined;}
  }
  this.sample(seconds);
  const transition=this.transition;this.transition=undefined;
  if(transition==='idle'){
   const candidates=this.idle.filter(action=>action!==this.idleAction);
   this.idleAction=candidates[Math.floor(this.random()*candidates.length)];
  }
  if(transition)this.play(this.base());
 }
 dispose(){
  this.mixer.removeEventListener('finished',this.finished);this.mixer.removeEventListener('loop',this.looped);
  this.mixer.stopAllAction();this.mixer.uncacheRoot(this.root);
 }
}
