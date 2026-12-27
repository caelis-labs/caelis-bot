import { Mesh, type Object3D } from 'three';
import { irisGaze } from './skin-correctives';
import { Spring } from './behavior';
import { expressionProfiles, facialTargets, neutralFace, envelope, ease, type ExpressionName, type FacialTarget } from './expression-profile';
import type { PerformanceFrame, PerformanceState } from './performance';
export { facialTargets } from './expression-profile';
export type FacePreview='blink'|'happy'|'curious'|'relaxed'|'soft_smile'|'joy'|'focused'|'expectant';
const closure=(t:number)=>t<0?0:t<.09?ease(t/.09):t<.125?1:1-ease((t-.125)/.17);
/** Morphs share the hand/face timeline. Quiet input still permits a brief soft response. */
export class FacialAnimation {
 readonly weights=neutralFace();
 private meshes:Mesh[]=[];private restClosed=.88;private refined=false;
 private springs=Object.fromEntries(facialTargets.map(k=>[k,new Spring()])) as Record<FacialTarget,Spring>;
 private sleep=new Spring();
 private gaze:ReturnType<typeof irisGaze>;
 private lookX=0;private lookY=0;
 private blink=-1;private nextBlink:number;private hover=false;private warmth=0;
 private previewing:{kind:FacePreview;elapsed:number}|undefined;
 constructor(root:Object3D,private random=Math.random){
  this.restClosed=root.userData.desktopPetMouthRest==='closed'?1:.88;this.weights.mouthClosed=this.restClosed;
  this.nextBlink=2+random()*3;this.springs.mouthClosed.value=this.restClosed;
  root.traverse(o=>{if(o instanceof Mesh&&facialTargets.some(k=>o.morphTargetDictionary?.[k]!==undefined))this.meshes.push(o);});
  this.gaze=irisGaze(root);
  this.refined=this.meshes.some(m=>m.morphTargetDictionary?.eyeSmile!==undefined);
  this.write();
 }
 get available(){return this.meshes.length>0;}
 acknowledge(){this.warmth=1.2;}
 preview(kind:FacePreview){this.previewing={kind,elapsed:0};}
 private write(){
  for(const mesh of this.meshes){
   const refined=this.refined;
   for(const name of facialTargets){const index=mesh.morphTargetDictionary![name];if(index!==undefined)mesh.morphTargetInfluences![index]=name==='happy'&&!refined?this.weights.eyeSmile:this.weights[name];}
  }
 }
 update(dt:number,state:PerformanceState,performance?:PerformanceFrame,localSleep=0,look?:{x:number;y:number}){
  if(!this.available)return;
  const {activity,feedback,progress,context}=state;
  const hover=!!context?.pointer.hovering,hardQuiet=!!context&&(context.interaction.dragging||context.interaction.menu||context.interaction.pressing);
  const input=!!context?.interaction.input;
  if(hover&&!this.hover){this.warmth=.9;this.nextBlink=Math.min(this.nextBlink,.22);}
  this.hover=hover;this.warmth=Math.max(0,this.warmth-dt);
  this.nextBlink-=dt;
  if(this.blink<0&&this.nextBlink<=0){this.blink=0;this.nextBlink=3.2+this.random()*3.8;}
  if(this.blink>=0){this.blink+=dt;if(this.blink>.31)this.blink=-1;}
  let expression:ExpressionName=performance?.expression??(feedback==='celebrate'?'joy':feedback==='attention'||feedback==='waiting'?'curious':feedback==='nod'?'soft_smile':activity==='working'?'focused':activity==='waiting'?'expectant':'relaxed');
  let amount=performance?.expressionAmount??(feedback?envelope(progress,.01,.99,.17):1);
  if(this.warmth>0&&activity==='idle'&&!hardQuiet){expression='soft_smile';amount=Math.min(1,this.warmth/.25);}
  if(input){expression=activity==='waiting'?'expectant':this.warmth>0?'soft_smile':'relaxed';amount=activity==='waiting'?.4:1;}
  if(hardQuiet){expression='relaxed';amount=1;this.previewing=undefined;}
  if(this.previewing&&!hardQuiet&&!input){
   const p=this.previewing;p.elapsed+=dt;
   if(p.kind!=='blink'){expression=p.kind==='happy'?'joy':p.kind;amount=envelope(p.elapsed/4,0,1,.09);}
   if(p.elapsed>=4)this.previewing=undefined;
  }else if(input)this.previewing=undefined;
  const target=neutralFace(),preset=expressionProfiles[expression];target.mouthClosed=this.restClosed;
  for(const name of facialTargets){const base=target[name];target[name]=base+((preset[name]??0)*(name==='mouthClosed'?this.restClosed/.88:1)-base)*amount;}
  for(const name of facialTargets)this.weights[name]=Math.max(0,Math.min(1,this.springs[name].step(target[name],dt,name.startsWith('mouth')?.32:name.startsWith('brow')?.25:.18)));
  const previewBlink=this.previewing?.kind==='blink'?envelope(this.previewing.elapsed/4,0,1,.09):0;
  // The blink target retracts the iris into the head midway through a
  // blink. Use the first part for heavy lids, then finish at blink speed
  // so the star highlights never linger alone on a closed lid.
  const lids=.4*localSleep+.6*ease((localSleep-.74)/.012);
  const sleeping=this.sleep.step(hardQuiet?0:activity==='dreaming'?1:lids,dt,localSleep>.74?.14:.5);
  const left=Math.max(closure(this.blink),previewBlink,sleeping),right=Math.max(closure(this.blink-.012),previewBlink,sleeping);
  this.weights.blinkLeft=left*(1-this.weights.eyeSmile);this.weights.blinkRight=right*(1-this.weights.eyeSmile);
  this.weights.eyeFocused*=1-Math.max(left,right,this.weights.eyeSmile);
  // The authored lids retract the glints into the cheek. Stop sliding
  // them before the sclera recedes, including during a slow, sleepy blink.
  const closureAmount=Math.max(this.weights.blinkLeft,this.weights.blinkRight)+this.weights.eyeSmile;
  const gain=(1-ease(closureAmount/.09))*(1-this.weights.eyeFocused);
  this.lookX=(look?.x??0)*gain;this.lookY=(look?.y??0)*gain;
  // Mouth and lid targets are alternative endpoints, not cumulative deformations.
  const mouthKeys=['mouthClosed','mouthRound','mouthSmile','mouthFlat'] as const;
  const mouthSum=mouthKeys.reduce((n,k)=>n+this.weights[k],0);
  if(mouthSum>1)for(const k of mouthKeys)this.weights[k]/=mouthSum;
  this.write();
 }
 // At grazing angles the far eye is almost edge-on. Compose with the
 // same head-relative yaw as the authored three-quarter and profile shapes.
 view(yaw:number){
  const amount=1-ease((Math.abs(yaw)-Math.PI/6)/(Math.PI/9));
  this.gaze?.(this.lookX*amount,this.lookY*amount);
 }
 stillSleep(){
  this.rest();
  this.weights.blinkLeft=this.weights.blinkRight=1;
  this.write();
 }
 rest(){
  this.lookX=this.lookY=0;this.gaze?.(0,0);
  this.sleep.reset();this.blink=-1;this.nextBlink=2+this.random()*3;this.hover=false;this.warmth=0;this.previewing=undefined;
  for(const spring of Object.values(this.springs))spring.reset();this.springs.mouthClosed.value=this.restClosed;
  Object.assign(this.weights,neutralFace(),{mouthClosed:this.restClosed});this.write();
 }
}
