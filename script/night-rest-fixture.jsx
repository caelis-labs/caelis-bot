// Imported only by night-rest-browser.mjs. Use the shipped actor and a
// controlled native bridge. No system clock or user profile is modified.
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';
import {createRoot} from 'react-dom/client';
import {installTransport} from '../frontend/src/transport';
import {mountPet} from '../frontend/src/character/pet';
import {CharacterMotion} from '../frontend/src/character/character-motion';
import {AppearanceSettings} from '../frontend/src/AppearanceSettings';
import {I18nProvider} from '../frontend/src/i18n';
import {BotAvatar} from '../frontend/src/BotAvatar';
import {defaultCharacterKey,characterSource,isCostume} from '../frontend/src/character/assets';
import {observeAppearance} from '../frontend/src/appearance';
import '../frontend/src/application.css';

const starWitchKey=defaultCharacterKey+"/star-witch",berryWinterKey=defaultCharacterKey+"/berry-winter",sakuraTeaKey=defaultCharacterKey+"/sakura-tea";
const config=new URL(location.href).searchParams;
const raw=key=>({key,model:key!==defaultCharacterKey&&isCostume(key)?characterSource(key,'').url:'',selection:{character:key,avatar:'follow'},avatar:'',revision:1});
let choice=raw(config.get('key')||defaultCharacterKey);
const state=()=>({appearance:choice,characters:[defaultCharacterKey,starWitchKey,berryWinterKey,sakuraTeaKey,'builtin:whale-girl/maid'].map(id=>({id,name:id==='builtin:whale-girl/maid'?'鲸鱼娘':id,pack:'',group:''})),avatars:[],packs:[],notice:''});
const info=window.info={masks:0,frames:0,attachments:0,changes:[],calls:[],depth:0,errors:0,active:'',presentation:'',snapshots:[],now:0,settled:0};
const emit=window.send=(name,detail)=>window.dispatchEvent(new CustomEvent(name,{detail}));
const choose=window.choose=(key,revision=choice.revision+1)=>{
 choice={...raw(key),revision};
 emit('appearance-changed',choice);
};
const optionsReady=new Promise(resolve=>{window.releaseOptions=resolve;});
const bridge=async(service,method,args)=>{
 if(method==='SetPackedHitMask'){
  info.masks++;info.mask=args[0];return;
 }
 info.calls.push(method);
 switch(method){
  case 'LanguagePreferences':return {revision:1,locale:'zh-CN',preference:'zh-CN'};
  case 'Appearance':return choice;
  case 'ContentState':if(config.has('settings'))await optionsReady;return state();
  case 'Placement':return {visible:true,scale:1,x:400,y:310,positioned:true};
  case 'CharacterActivity':return 'idle';
  case 'DesktopContext':return null;
  case 'SelectAppearance':
   if(window.loseReply){
    window.loseReply=false;choice={...raw(args[0]),revision:choice.revision+1};
    throw Error('fixture-lost-reply');
   }
   choose(args[0]);return state();
  case 'LaunchPlane':return false;
  default:throw Error('Unexpected '+method);
 }
};
// The settings case uses the desktop bridge and its real preview lifecycle.
if(config.has('settings'))window.fixtureCall=(name,...args)=>bridge('desktop',name.split('.').at(-1),args);
else installTransport(bridge);
// Real-time samples use a late-night browser time zone. Deterministic
// boundary cases drive civil and monotonic clocks separately.
const measured=config.has('measured');
let civil;
if(!measured){
 const DateClass=Date;
 civil=new DateClass(2026,11,17,Number(config.get('hour')||19),59,58).getTime();
 window.Date=class extends DateClass{
  constructor(...args){super(...(args.length?args:[civil]));}
  static now(){return civil;}
 };
 window.wall=(hour,minute=0,event='focus')=>{
  civil=new DateClass(2026,11,17,hour,minute).getTime();
  if(event)emit(event);
 };
}
if(config.has('settings')){
 createRoot(document.getElementById('settings')).render(<I18nProvider><div style={{display:'flex',justifyContent:'flex-end'}}><BotAvatar /></div><AppearanceSettings/></I18nProvider>);
}else{
 if(measured){
  const raf=window.requestAnimationFrame.bind(window);
  const calls=[];
  window.requestAnimationFrame=fn=>raf(now=>{
   const started=performance.now(),before=info.frames;
   fn(now);
   if(info.frames!==before)calls.push({frames:info.frames,phase:info.phase,dt:info.dt,action:info.action,
    at:now,cost:performance.now()-started,depth:info.depth,reads:info.readbacks,uploads:info.masks});
  });
  window.timing=calls;
 }else{
  const callbacks=new Map(),frames=new Map();
  let id=0;
  window.setTimeout=(fn,delay=0,...args)=>{callbacks.set(++id,[info.now+Number(delay),()=>fn(...args)]);return id;};
  window.clearTimeout=k=>callbacks.delete(k);
  window.requestAnimationFrame=fn=>{frames.set(++id,fn);return id;};
  window.cancelAnimationFrame=k=>frames.delete(k);
  performance.now=()=>info.now;
  window.step=(ms,count=1,paint=true)=>{
   for(let i=0;i<count;i++){
    info.now+=ms;civil+=ms;
    for(const [id,[until,fn]] of [...callbacks]){
     if(until<=info.now&&callbacks.delete(id))fn();
    }
    if(paint)for(const [id,fn] of [...frames]){if(frames.delete(id))fn(info.now);}
   }
   info.next=[...callbacks.values()].map(([when])=>when-info.now);
  };
 }
 const key=character=>{
  const outfit=character.root.userData.desktopPetSoftOutfit;
  if(outfit?.skirt==='orchard')return sakuraTeaKey;
  return outfit?.skirt==='tartan'?berryWinterKey:outfit?.longBell?starWitchKey:defaultCharacterKey;
 };
 const load=GLTFLoader.prototype.loadAsync;
 GLTFLoader.prototype.loadAsync=async function(url,...args){
  try{return await load.call(this,url,...args);}
  finally{if([starWitchKey,berryWinterKey,sakuraTeaKey].some(key=>url.endsWith(characterSource(key,'').clothingURL)))info.settled++;}
 };
 const oldUpdate=CharacterMotion.prototype.update;
 for(const method of ['attach','changeOutfit']){
  const perform=CharacterMotion.prototype[method];
  CharacterMotion.prototype[method]=function(...args){
   perform.apply(this,args);
   if(method==='attach')info.attachments++;
   info.active=key(this.character);info.changes.push(info.active);
  };
 }
 CharacterMotion.prototype.update=function(...args){
  oldUpdate.apply(this,args);
  if(measured){
   info.phase=this.character.player.progress;info.dt=args[0];info.action=this.rig?.director.behavior;
  }
  info.frames++;info.depth=args[4];info.activity=args[2];
 };
 const canvas=document.querySelector('#pet');
 const gl=canvas.getContext('webgl2',{alpha:true,antialias:true,preserveDrawingBuffer:!measured});
 // Count outstanding GPU objects across repeated swaps. Never infer
 // durations or hardware resource use from the synthetic clock.
 for(const kind of ['Texture','Buffer']){
  const create=gl['create'+kind],release=gl['delete'+kind],live=new Set();
  gl['create'+kind]=function(...args){const item=create.apply(this,args);live.add(item);info[kind]=live.size;return item;};
  gl['delete'+kind]=function(item){live.delete(item);info[kind]=live.size;return release.call(this,item);};
 }
 const read=gl.readPixels;
 info.readbacks=0;
 gl.readPixels=function(...args){info.readbacks++;return read.apply(this,args);};
 const stop=mountPet(canvas,()=>{info.errors++;});
 const watch=observeAppearance(value=>{info.presentation=value.key;info.revision=value.revision;info.snapshots.push(value.key);});
 window.retire=()=>{stop();watch();};
}
