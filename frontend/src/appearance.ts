import { useEffect, useSyncExternalStore } from 'react';
import { desktop } from './desktop';
import { defaultCharacterKey, localTimeKey } from './character/assets';
import { outfitAt, watchLocalTime } from './character/local-time';

export type Selection={character:string;avatar:string};
export type Appearance={revision:number;selection:Selection;model:string;avatar:string;key:string};
export type ContentState={appearance:Appearance;characters:Choice[];avatars:Choice[];packs:{id:string;name:string;author:string;version:string;license:string;active:boolean}[];notice:string};
type Choice={id:string;name:string;pack:string;group:string};
export const builtinAppearance:Appearance={revision:0,selection:{character:defaultCharacterKey,avatar:'follow'},model:'',avatar:'',key:defaultCharacterKey};
let preference=builtinAppearance,current=preference,initial:Promise<void>|undefined;
let stopClock:(()=>void)|undefined;
const listeners=new Set<()=>void>();
function publish(next:Appearance){
 current=next;
 listeners.forEach(notify=>notify());
}
function refreshClock(){
 const next=outfitAt(preference,new Date().getHours());
 if(current.key!==next.key)publish(next);
}
function syncClock(){
 const active=listeners.size>0&&preference.selection.character===localTimeKey;
 if(active&&!stopClock){
  stopClock=watchLocalTime(refreshClock);
  // The last surface may have been closed across a boundary.
  refreshClock();
 }
 if(!active&&stopClock){stopClock();stopClock=undefined;}
}
export function acceptAppearance(value:Appearance){
 if(value.revision<preference.revision)return;
 if(value.revision===preference.revision&&value.key===preference.key&&value.model===preference.model&&
    value.avatar===preference.avatar&&value.selection.character===preference.selection.character&&
    value.selection.avatar===preference.selection.avatar)return;
 preference=value;
 publish(outfitAt(value,new Date().getHours()));
 syncClock();
}
window.addEventListener('appearance-changed',event=>acceptAppearance((event as CustomEvent<Appearance>).detail));
const subscribe=(notify:()=>void)=>{
 listeners.add(notify);syncClock();
 return()=>{listeners.delete(notify);syncClock();};
};
export function initializeAppearance(){return initial??=desktop<Appearance>('Appearance').then(acceptAppearance).catch(()=>{initial=undefined;});}
export function observeAppearance(notify:(value:Appearance)=>void){
 let sent:Appearance|undefined;
 const changed=()=>{if(sent!==current){sent=current;notify(current);}};
 const remove=subscribe(changed);
 void initializeAppearance().then(()=>{if(listeners.has(changed))changed();});
 return remove;
}
export function useAppearance(){const value=useSyncExternalStore(subscribe,()=>current);useEffect(()=>{void initializeAppearance();},[]);return value;}
