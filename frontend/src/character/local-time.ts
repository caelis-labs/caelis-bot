import { characterSource,defaultCharacterKey,localTimeKey,starWitchKey } from './assets';
import type { Appearance } from '../appearance';

// Read local civil time anew on every check. A 24-hour duration is wrong
// across clock changes, DST transitions and laptop travel.
export const nightOutfit = (hour:number) => hour>=20||hour<6;
export const lateNight = (hour:number) => hour>=23||hour<6;

export function outfitAt(preference:Appearance,hour:number):Appearance {
 if(preference.selection.character!==localTimeKey)return preference;
 const key=nightOutfit(hour)?starWitchKey:defaultCharacterKey;
 const model=key===defaultCharacterKey?'':characterSource(key,'').url;
 return {...preference,key,model};
}

// Only automatic mode needs a clock. Recheck at the minute boundary and
// on resume, including WebViews that don't dispatch visibilitychange.
export function watchLocalTime(refresh:()=>void){
 let timer=0;
 const check=()=>{
  window.clearTimeout(timer);
  timer=window.setTimeout(check,60000-Date.now()%60000);
  refresh();
 };
 const events=['pageshow','focus','pet-visibility'];
 for(const name of events)window.addEventListener(name,check);
 document.addEventListener('visibilitychange',check);
 timer=window.setTimeout(check,60000-Date.now()%60000);
 return ()=>{
  window.clearTimeout(timer);
  for(const name of events)window.removeEventListener(name,check);
  document.removeEventListener('visibilitychange',check);
 };
}
