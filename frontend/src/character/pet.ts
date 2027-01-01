import { observeCharacterCanvas, petWidth as width, petHeight as height } from './canvas-resolution';
import { characterSource, defaultCharacterKey, fallbackCharacter, isCostume } from './assets';
import { observeAppearance, builtinAppearance, type Appearance } from '../appearance';
import { MeshBasicMaterial, OrthographicCamera, Scene, WebGLRenderer, WebGLRenderTarget } from 'three';
import { modelQueue } from './model-queue';
import { loadCharacter, type LoadedCharacter } from './load';
import { desktop, type Placement } from '../desktop';
import { activities, gestures, type Activity, type Gesture } from './animation';
import { characterProfile } from './profile';
import { CharacterMotion } from './character-motion';
import { interactionBusy, type DesktopContext } from './context';
import { NightRest } from './night-rest';
import { lateNight } from './local-time';
import { createHitMaskEncoder } from './hit-mask';

// Preserve the native 44-point foot anchor and the entire authored motion envelope.
const viewHeight=2.8,bottom=-viewHeight*44/height;
export function nextFrameDeadline(previous:number,now:number,period:number){
 return previous>0&&Math.abs(previous-now)<period/2?previous+period:now+period;
}

export function mountPet(canvas:HTMLCanvasElement,onError:()=>void):()=>void {
 const renderer=new WebGLRenderer({canvas,alpha:true,antialias:true});renderer.setClearColor(0,0);
 const scene=new Scene(),camera=new OrthographicCamera(-viewHeight*width/height/2,viewHeight*width/height/2,bottom+viewHeight,bottom,.1,20);
 camera.position.set(0,0,5);camera.updateMatrixWorld();
 const target=new WebGLRenderTarget(width,height),rgba=new Uint8Array(width*height*4),maskMaterial=new MeshBasicMaterial();
 const encodeMask=createHitMaskEncoder(width,height);
 const rest=new NightRest();
 const reduced=matchMedia('(prefers-reduced-motion: reduce)');
 let disposed=false,visible=true,contextLost=false,frame=0,timer=0,lastFrame=0,lastMask=0;
 let current:{key:string;character:LoadedCharacter;motion:CharacterMotion;profile:ReturnType<typeof characterProfile>}|undefined;
 let activity:Activity='idle',context:DesktopContext|undefined;
 let activityEvents=0,contextEvents=0,visibilityEvents=0;
 let pendingMask:string|null=null,maskBusy=false,lastSent='';
 const canDraw=()=>!disposed&&visible&&!!current&&!contextLost&&!document.hidden;
 const animates=()=>canDraw()&&current!.motion.animates;
 const acceptsFeedback=()=>canDraw()&&!reduced.matches&&activity!=='dreaming'&&!context?.interaction.dragging;

 async function uploadMask() {
  if(maskBusy)return;maskBusy=true;
  try{
   while(pendingMask!==null&&!disposed){
    const value=pendingMask;pendingMask=null;
    if(value!==lastSent){await desktop('SetPackedHitMask',value);lastSent=value;}
   }
  }catch{if(!disposed)onError();}finally{maskBusy=false;}
 }
 function publishMask(bytes:Uint8Array){
  const encoded=encodeMask(bytes);
  if(maskBusy||encoded!==lastSent){pendingMask=encoded;void uploadMask();}
 }
 // Only one deferred read. A forced redraw, newer pose or lifecycle
 // change supersedes it even if the GPU finishes out of order.
 const deferred=new Uint8Array(rgba.length);
 let maskRevision=0,reading=false,asyncSupported=true;
 function updateMask(background:boolean) {
  if(background&&reading)return;
  const revision=++maskRevision;
  const shadows=renderer.shadowMap.enabled;renderer.shadowMap.enabled=false;scene.overrideMaterial=maskMaterial;
  try{
   renderer.setRenderTarget(target);renderer.render(scene,camera);
   if(background&&asyncSupported){
    reading=true;
    void renderer.readRenderTargetPixelsAsync(target,0,0,width,height,deferred).then(()=>{
     if(canDraw()&&revision===maskRevision)publishMask(deferred);
    }).catch(()=>{asyncSupported=false;}).finally(()=>{reading=false;});
    return;
   }
   renderer.readRenderTargetPixels(target,0,0,width,height,rgba);
  }
  finally{renderer.setRenderTarget(null);scene.overrideMaterial=null;renderer.shadowMap.enabled=shadows;}
  publishMask(rgba);
 }
 function draw(now=performance.now(),forceMask=false) {
  if(!canDraw())return;
  current!.motion.view();renderer.shadowMap.needsUpdate=true;renderer.render(scene,camera);
  // With only gentle breathing, the two-pixel hit tolerance covers the
  // intervening frame. Keep full precision on interaction and pose changes.
  const {motion,character}=current!;
  const idle=rest.depth===0&&activity==='idle'&&!!character.presentation.rig&&!character.player.oneShot
   &&!interactionBusy(context)&&!context?.pointer.hovering;
  const maskInterval=rest.sleeping?180:idle&&motion.gentleIdle?125:1000/15;
  if(forceMask||now-lastMask>=maskInterval){
   lastMask=now;
   updateMask(!forceMask&&idle);
  }
 }
 function tick(now:number) {
  frame=0;if(!animates())return;
  now=Math.max(lastFrame,now);
  const dt=Math.min((now-lastFrame)/1000,.1);lastFrame=now;
  const {character,motion}=current!;
  const eligible=!!character.presentation.rig&&activity==='idle'&&!character.player.oneShot&&!interactionBusy(context)&&!context?.pointer.hovering;
  const asleep=rest.sleeping;
  const depth=rest.update(now,new Date().getHours(),eligible,reduced.matches);
  motion.update(dt,now,activity,context,depth);
  // The still pose may be the last frame for hours. Always publish its mask.
  draw(now,asleep!==rest.sleeping);schedule();
 }
 let deadline=0;
 function schedule() {
  // A reduced-motion nap is one still frame. The next local minute or
  // an interaction can wake it without animation or mask readbacks.
  if(reduced.matches&&rest.sleeping){
   timer=window.setTimeout(()=>{
    timer=0;
    if(!lateNight(new Date().getHours()))wake();
    else if(animates())schedule();
   },60000-Date.now()%60000);
   return;
  }
  // Charge drawing time against the budget. Keep the phase through
  // vsync rounding, but never queue catch-up frames after a stall.
  const period=1000/(rest.sleeping?10:reduced.matches?20:30);
  deadline=nextFrameDeadline(deadline,lastFrame,period);
  timer=window.setTimeout(()=>{timer=0;if(animates())frame=requestAnimationFrame(tick);},Math.max(0,deadline-performance.now()-6));
 }
 function stopFrames() {
  maskRevision++;deadline=0;
  clearTimeout(timer);cancelAnimationFrame(frame);timer=0;frame=0;
 }
 function redraw() {
  stopFrames();lastFrame=performance.now();
  draw(lastFrame,true);if(animates())schedule();
 }
 function wake(){
  if(!rest.wake())return;
  if(reduced.matches)current?.motion.rest(true);
  redraw();
 }
 function lifecycleChanged() {
  rest.wake();
  current?.motion.rest(reduced.matches);redraw();
 }
 const visibility=(e:Event)=>{
  visibilityEvents++;
  const next=(e as CustomEvent<boolean>).detail;
  // A move commits placement with another visible=true. That receipt can
  // arrive between mouseUp and the next draw of the final stride.
  if(visible&&next&&current?.motion.settlingDrag)return;
  visible=next;lifecycleChanged();
 };
 const activityChanged=(e:Event)=>{
  const value=(e as CustomEvent<Activity>).detail;if(!activities.includes(value))return;
  activityEvents++;wake();activity=value;
  // A live drag can blend an activity change even when gestures are blocked.
  const live=canDraw()&&!reduced.matches;
  if(activity==='dreaming'&&current?.motion.whaleGirl&&live&&!context?.interaction.dragging){
   current.motion.settleToSleep();
  }else current?.motion.setActivity(activity,live&&activity!=='dreaming');
  redraw();
 };
 const contextChanged=(e:Event)=>{
  contextEvents++;context=(e as CustomEvent<DesktopContext>).detail;
  if(interactionBusy(context)||context?.pointer.hovering)wake();
  current?.motion.contextChanged(context);
 };
 const gesture=(e:Event)=>{
  const value=(e as CustomEvent<Gesture>).detail;
  if(!gestures.includes(value))return;
  wake();
  if(acceptsFeedback()&&current?.motion.react(value))redraw();
 };
 const touch=()=>{wake();if(acceptsFeedback()&&current?.motion.react('touch'))redraw();};
 const lost=(e:Event)=>{e.preventDefault();contextLost=true;lifecycleChanged();};
 const restored=()=>{contextLost=false;lastSent='';redraw();};
 const events:Record<string,EventListener>={
  'pageshow':wake,'pet-context':contextChanged,'pet-touch':touch,'pet-visibility':visibility,
  'pet-activity':activityChanged,'pet-gesture':gesture,
  'pet-face-preview':e=>{if(acceptsFeedback())current?.motion.preview('face',(e as CustomEvent<string>).detail,activity);},
  'pet-near-preview':e=>{if(acceptsFeedback())current?.motion.preview('near',(e as CustomEvent<string>).detail,activity);},
  'pet-preview':e=>{if(acceptsFeedback())current?.motion.preview('idle',(e as CustomEvent<string>).detail,activity);},
 };
 for(const [name,listener]of Object.entries(events))window.addEventListener(name,listener);
 const stopSizing=observeCharacterCanvas(renderer,draw);
 document.addEventListener('visibilitychange',lifecycleChanged);reduced.addEventListener('change',lifecycleChanged);
 canvas.addEventListener('webglcontextlost',lost);canvas.addEventListener('webglcontextrestored',restored);

 function releaseCurrent(){
  if(!current)return;
  const {character,motion,profile}=current;current=undefined;
  motion.dispose();profile.dispose();scene.remove(character.root);character.dispose();
 }
 const models=modelQueue<LoadedCharacter>();
 let generation=0,requested='',retry=0,latestAppearance=builtinAppearance;
 // Selection can precede the model swap by several frames. Acknowledge the
 // mounted surface, not the start of a fetch. DesktopContext has already
 // waited for native startup. The host resolves the key from this revision.
 let inputActive=false;
 async function acknowledgeInput(){
  if(!current||current.key!==latestAppearance.key)return;
  const active=current.motion.responsiveInput;
  if(!active&&!inputActive)return;
  inputActive=true;
  const {revision}=latestAppearance;
  try{
   await desktop('SurfaceReady','pet',revision);
   if(revision===latestAppearance.revision)inputActive=active;
  }catch{
   // Input can safely continue with the original host cadence.
  }
 }
 const selected=(value:Appearance)=>{
  if(disposed||value.revision<latestAppearance.revision)return;
  const newer=value.revision>latestAppearance.revision;
  latestAppearance=value;
  const selection=JSON.stringify([value.key,value.model,value.clothing?.model,value.headwear?.model]);
  if(selection===requested&&!(newer&&isCostume(value.key)&&current?.key!==value.key)){
   if(newer&&current?.key===value.key)void acknowledgeInput();
   return;
  }
  requested=selection;
  clearTimeout(retry);
  if(isCostume(value.key)&&current?.key===value.key&&!value.key.includes("@")){generation++;models.cancel();void acknowledgeInput();return;}
  void load(value);
 };
 async function load(value:Appearance,attempt=0) {
  const mine=++generation,stale=()=>disposed||mine!==generation;
  let key=value.key;
  let character:LoadedCharacter|undefined,motion:CharacterMotion|undefined,profile:ReturnType<typeof characterProfile>|undefined;
  const retryCostume=()=>{
   const delay=[800,3200][attempt];
   if(!stale()&&delay)retry=window.setTimeout(()=>{if(!stale())void load(value,attempt+1);},delay);
  };
  try {
   try{
    const source=characterSource(value.key,value.model,value);
    const swap=current?.character.base&&current.character.base===source.base;
    character=await models.run(signal=>loadCharacter(source,signal,swap?'costume':'actor'),!!current&&attempt===0);
   }
   catch(error){
    if(stale())return;
    if(!isCostume(key)||current)throw error;
    // A cold launch has no old model to keep. Show the default
    // outfit (or recovery model) temporarily without changing selection.
    if(key!==defaultCharacterKey){
     key=defaultCharacterKey;
     try{character=await models.run(signal=>loadCharacter(characterSource(key,''),signal));}catch{/* Fall through to the recovery model. */}
    }
    if(stale())return;
    if(!character){key='';character=await models.run(signal=>loadCharacter(fallbackCharacter,signal));}
   }
   if(stale())return;
   if(current?.character.base&&current.character.base===character.base){
    // Retain the entire live actor. Only the two garment layers change.
    current.motion.changeOutfit(character);
    current.profile.refresh();
    current.key=key;
    void acknowledgeInput();
    pendingMask=null;lastSent='';redraw();
    return;
   }
   motion=await CharacterMotion.load(character);
   if(stale())return;
   const a=activityEvents,c=contextEvents,v=visibilityEvents;
   const [placement,initialActivity,initialContext]=await Promise.all([desktop<Placement>('Placement'),desktop<Activity>('CharacterActivity'),desktop<DesktopContext|null>('DesktopContext')]);
   if(stale())return;
   if(visibilityEvents===v)visible=placement.visible;
   if(activityEvents===a)activity=initialActivity;
   if(contextEvents===c)context=initialContext??undefined;

   // Keep drawing the previous model while loading. Replace all layers together.
   motion.attach(scene,camera);
   motion.rest(reduced.matches);
   motion.contextChanged(context);
   motion.setActivity(activity,visible&&!contextLost&&!document.hidden&&!reduced.matches&&!context?.interaction.dragging);
   profile=characterProfile(renderer,scene,character.root,character.referenceLighting,character.presentation.rig?512:1024);
   rest.wake();stopFrames();releaseCurrent();pendingMask=null;lastSent='';
   scene.add(character.root);
   const mounted=current={key,character,motion,profile};character=motion=profile=undefined;
   if(inputActive||mounted.motion.responsiveInput)await acknowledgeInput();
   if(disposed||current!==mounted)return;
   redraw();
   if(key!==value.key)retryCostume();
  }catch{
   if(stale())return;
   if(isCostume(value.key)){
    if(current||attempt<2)retryCostume();
    else onError();
    return;
   }
   const revision=latestAppearance.revision;
   try{
    const fallback=await desktop<Appearance>('FallbackAppearance',revision);
    if(!stale())selected(fallback);
   }catch{if(!stale())selected({...builtinAppearance,revision});}
  }finally{
   motion?.dispose();profile?.dispose();character?.dispose();
  }
 }
 const stopAppearance=observeAppearance(selected);
 return()=>{
  disposed=true;generation++;models.cancel();clearTimeout(retry);stopAppearance();stopFrames();pendingMask=null;releaseCurrent();
  for(const [name,listener]of Object.entries(events))window.removeEventListener(name,listener);
  stopSizing();document.removeEventListener('visibilitychange',lifecycleChanged);reduced.removeEventListener('change',lifecycleChanged);
  canvas.removeEventListener('webglcontextlost',lost);canvas.removeEventListener('webglcontextrestored',restored);
  target.dispose();maskMaterial.dispose();renderer.dispose();renderer.forceContextLoss();
 };
}
