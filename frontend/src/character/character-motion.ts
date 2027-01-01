import type { Group, OrthographicCamera, Scene } from 'three';
import type { Activity, Feedback } from './animation';
import { Ne10Response } from './ne10-response';
import { characterAssets, characterSource } from './assets';
import { exchangeCostume, fitSageSleeves } from './costume';
import { Spring } from './behavior';
import { interactionBusy, type DesktopContext } from './context';
import { DesktopPerformance, type PreviewKind } from './desktop-performance';
import { PointerPose } from './pointer-pose';
import { DragMotion } from './drag-run';
import { loadCharacterModel, releaseModel, type LoadedCharacter } from './load';

// One greeting per visit. A drag or a state change cancels the dwell,
// and a visit during cooldown does not queue a wave for later.
class DwellGreeting {
 private elapsed=0;
 private greeted=false;
 private cooldown=0;
 reset(){this.elapsed=0;this.greeted=false;}
 update(dt:number,hovering:boolean){
  this.cooldown=Math.max(0,this.cooldown-dt);
  if(!hovering){this.reset();return false;}
  if(this.cooldown>0)this.greeted=true;
  this.elapsed+=dt;
  if(this.greeted||this.elapsed<.38)return false;
  this.greeted=true;return true;
 }
 played(){this.cooldown=24;}
}

/** Ordinary replacements own fresh state. Outfits for one base share one performance. */
export class CharacterMotion {
 private rig:DesktopPerformance|undefined;
 private pointer:PointerPose|undefined;
 private drag:DragMotion;
 private response?:Ne10Response;
 private yaw=new Spring();
 private greeting=new DwellGreeting();
 private dragging=false;
 private sleeping=false;
 private quiet=false;
 private constructor(private character:LoadedCharacter,private plane?:Group){this.drag=new DragMotion(character.presentation.run,character.player.liftDuration);}
 static async load(character:LoadedCharacter){
  let plane:Group|undefined;
  if(character.presentation.rig){try{plane=(await loadCharacterModel(characterAssets.paperPlane)).scene;}catch{/* Optional prop. */}}
  return new CharacterMotion(character,plane);
 }
 attach(scene:Scene,camera:OrthographicCamera){
  const {root,presentation}=this.character;
  if(this.character.base==='ne10-v1'&&presentation.run){
   this.response=new Ne10Response(root,presentation.run.yaw);
  }
  if(presentation.rig){
   fitSageSleeves(root);
   this.rig=new DesktopPerformance(root,scene,camera,this.plane);this.plane=undefined;
  }
  if(presentation.turn&&presentation.pointer)this.pointer=PointerPose.bind(root,presentation.pointer,presentation.turn);
 }
 changeOutfit(next:LoadedCharacter){
  if(!this.character.base||this.character.base!==next.base)throw new Error('Incompatible costume rig');
  fitSageSleeves(next.root);
  exchangeCostume(this.character.root,next.root);
 }
 get gentleIdle(){return this.rig?.breathing&&!this.character.player.oneShot&&!this.drag.amount;}
 get animates(){return this.character.player.animates||!!this.rig||!this.quiet&&!!(this.character.presentation.turn||this.character.presentation.run||this.character.presentation.lift);}
 private restore(){this.response?.restore();this.pointer?.restore();this.rig?.restore();}
 get responsiveInput(){return !!this.response;}
 get settlingDrag(){return !!this.response&&(this.dragging||this.drag.amount>.00001||this.response.landing);}
 setActivity(activity:Activity,animate:boolean){
  // A press can cancel the wave before lift has any weight. Keep its
  // outgoing pose under the lift without playing an entry cue.
  if(animate&&this.dragging&&this.whaleGirl&&!this.quiet&&!this.sleeping&&activity!=='dreaming'){
   this.restore();
   this.character.player.fadeToBase(activity,true);
   return;
  }
  this.sleeping=activity==='dreaming';
  const {player}=this.character;
  if(this.rig&&!this.quiet&&(this.sleeping||this.dragging)){
   this.greeting.reset();
   this.rig.resample(()=>player.setActivity(activity,false));
  }else{
   // Ordinary rig fades already start on the next tick. In reduced
   // motion the base clip needs its relaxed arms immediately.
   const fade=this.rig&&animate&&!this.quiet;
   if(!fade)this.restore();
   if(this.sleeping)this.resetMotion();
   player.setActivity(activity,animate&&!this.dragging);
   if(!fade)this.rig?.capture(this.quiet);
  }
  if(activity!=='idle')this.rig?.interrupt();
 }
 react(feedback:Feedback){
  if(this.dragging||this.sleeping||this.quiet)return false;
  if(!this.rig)this.pointer?.restore();
  if(feedback==='touch')this.rig?.touch();
  const played=this.character.player.react(feedback,this.response&&feedback==='touch'?.145:.4);
  this.rig?.interrupt();
  return played;
 }
 contextChanged(context?:DesktopContext){
  if(interactionBusy(context)||context?.pointer.hovering)this.rig?.interrupt();
  const starting=!this.dragging&&!!context?.interaction.dragging;
  this.dragging=!!context?.interaction.dragging;
  if(this.response&&!this.quiet&&!this.sleeping){
   this.response.context(context);
   if(starting)this.drag.update(0,context);
  }
  const interrupt=this.response&&(this.dragging||context?.interaction.pressing);
  if(this.character.player.oneShot&&(this.dragging||interrupt||this.character.player.feedback==='greet'&&interactionBusy(context))){
   if(this.rig)this.rig.resample(()=>this.character.player.rest());
   else {
    this.restore();
    if(interrupt){
     if(this.character.player.feedback==='greet')this.response?.releaseWave();
     this.character.player.fadeToBase(undefined,false,.293);
    }
    else if(this.whaleGirl)this.character.player.fadeToBase();
    else this.character.player.rest();
   }
  }
 }
 preview(kind:PreviewKind,name:string,activity:Activity){this.rig?.preview(kind,name,activity);}
 update(dt:number,now:number,activity:Activity,context?:DesktopContext,localSleep=0){
  const {player,root,presentation}=this.character;
  const awake=!this.quiet&&!this.sleeping;
  // A running pet settles into sleep with its ordinary release curve.
  if(this.rig&&this.sleeping&&this.drag.amount>0){
   this.drag.update(dt);
   if(this.drag.amount<.00001)this.drag.reset();
  }
  if(awake){
   const drag=this.drag.update(dt,context,this.response?.stridePoints);
   // Releasing a nearly stopped drag changes the spring constant.
   // Keep its tiny negative undershoot out of the turn and IK weights.
   const amount=this.response?Math.max(0,Math.min(1,drag.amount)):drag.amount;
   // On release sample the last visible contact before undoing the pose.
   const entry=this.response?.step(dt,drag,amount,context,!!player.oneShot);
   this.restore();
   if(entry!==undefined)player.enterIdleAt(entry);
   player.setDrag(drag.phase,amount);
   const hovering=!!context?.pointer.hovering&&!interactionBusy(context);
   const greets=this.rig||presentation.feedback?.greet;
   if(greets&&this.greeting.update(dt,hovering&&!this.response?.handlingVisit&&activity==='idle'&&!player.oneShot)){
    if(this.rig){this.rig.greet();this.greeting.played();}
    else if(player.react('greet'))this.greeting.played();
   }
   if(!this.rig){
    let turn=0;
    if(hovering&&!this.pointer&&presentation.turn&&context){
     const offset=(context.pointer.x-context.actor.x)/Math.max(context.actor.width,1)-.5;
     turn=Math.max(-1,Math.min(1,offset*2))*presentation.turn;
    }
    const yaw=this.yaw.step(turn,dt,.28);
    const facing=presentation.run?drag.yaw:(this.pointer?0:drag.yaw*(presentation.turn??0)/1.15);
    const weight=this.response&&this.dragging?Math.sqrt(amount):amount;
    const target=yaw+(facing-yaw)*weight;
    root.rotation.y=this.response?.settleFacing(target)??target;
   }
  }else if(!this.quiet)this.restore();
  const settling=this.sleeping&&player.enteringDream;
  player.update(dt,interactionBusy(context)||!!context?.pointer.hovering);
  this.rig?.update(dt,now,activity,context,player,this.quiet,this.drag,localSleep);
  if(awake)this.pointer?.update(dt,context,player.oneShot||player.idleAccent,this.drag);
  else if(settling){
   // Settle the head spring inside the 400 ms blend without following new input.
   if(player.enteringDream)this.pointer?.update(dt*1.8,undefined,true,this.drag);
   else this.pointer?.rest();
  }
 }
 get whaleGirl(){return this.character.presentation===characterSource('builtin:whale-girl/maid','').presentation;}
 settleToSleep(){
  if(this.sleeping)return;
  this.sleeping=true;
  this.restore();
  this.greeting.reset();this.drag.reset();
  this.character.player.setDrag(0,0);
  this.character.player.fadeToBase('dreaming');
 }
 private resetMotion(){
  this.response?.reset();
  this.greeting.reset();this.drag.reset();this.yaw.reset();this.pointer?.rest();
  this.character.player.setDrag(0,0);
  if(!this.rig)this.character.root.rotation.y=0;
 }
 rest(quiet:boolean){
  this.quiet=quiet;
  this.rig?.resetPose();this.resetMotion();
  this.character.player.rest(quiet);
  this.rig?.settle();
 }
 view(){this.rig?.view();if(!this.quiet){this.response?.apply();this.pointer?.apply();}}
 dispose(){
  this.resetMotion();this.rig?.dispose();
  if(this.plane)releaseModel(this.plane);
 }
}
