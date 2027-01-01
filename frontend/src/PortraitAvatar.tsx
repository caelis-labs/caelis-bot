import { useEffect, useRef } from 'react';
import {defaultCharacterKey,wardrobe,characterSource} from './character/assets';
import pack from '../../resources/character-pack.json';
import {subscribePortrait} from './portrait-stream';
import type { PortraitClip } from './avatar-presentation';
import { quietAvatarScale } from './avatar-motion';

type Portrait={key:string;hash:string;poster:string;frameSize:number};
import type {Appearance} from './appearance';
const character=pack.characters.find(c=>c.id===pack.defaultCharacter);
const portraits=new Map<string,Portrait>();
for(const variant of character?.variants??[]){
 if(!('portrait' in variant))continue;
 const {portrait}=variant;
 const key=variant.id===pack.defaultVariant?defaultCharacterKey:`${defaultCharacterKey}/${variant.id}`;
 portraits.set(key,{hash:portrait.sourceSHA256,poster:portrait.poster,frameSize:portrait.frameSize,key});
}
for(const [key,{body,head}] of wardrobe){
 if(body===head)continue;
 const base=portraits.get(body),donor=portraits.get(head);
 if(!base||!donor)continue;
 const poster=characterSource(key,'').poster!;
 portraits.set(key,{...base,key,poster,hash:base.hash+'+'+donor.hash});
}
// The portrait worker receives the resolved URLs, never a path built from an item ID.
export function portraitFor(key:string,appearance?:Appearance){
 const known=portraits.get(key);
 if(known||!appearance?.clothing?.id||!appearance.headwear?.id||appearance.clothing.base==='ne10-v1')return known;
 const base=portraits.get(defaultCharacterKey)!;
 const {clothing,headwear}=appearance;
 const recipe=JSON.stringify({key,clothing,headwear});
 return {...base,key:recipe,hash:[base.hash,clothing.model,headwear.model].join('+')};
}
export const builtinPortrait=portraitFor(defaultCharacterKey);
const url=(path:string)=>path.replace(/^frontend\/public\//,'/');
export function PortraitAvatar({portrait,clip,animate}:{portrait:Portrait;clip:PortraitClip;animate:boolean}){
 const canvas=useRef<HTMLCanvasElement>(null);

 useEffect(()=>{
  const element=canvas.current;
  if(!element||!animate)return;
  const context=element.getContext('2d');if(!context)return;
  // Crossfade only within the same outfit. A new key remounts the canvas.
  const previous=document.createElement('canvas');previous.width=previous.height=portrait.frameSize;
  previous.getContext('2d')?.drawImage(element,0,0);
  const hadFrame=element.dataset.frame!==undefined;
  let disposed=false,inView=false,unsubscribe:(()=>void)|undefined;
  const reduced=matchMedia('(prefers-reduced-motion: reduce)');
  const fallback=()=>{
   context.clearRect(0,0,128,128);
   delete element.dataset.ready;delete element.dataset.frame;delete element.dataset.clip;
  };
  const sync=()=>{
   if(disposed)return;
   unsubscribe?.();unsubscribe=undefined;
   if(!inView||document.hidden){
    fallback();return;
   }
   const quiet=reduced.matches;
   let start:number|undefined;
   unsubscribe=subscribePortrait(portrait.key,portrait.hash,clip,quiet,{fallback,paint(image,frame,elapsed){
    start??=elapsed;
    const opacity=hadFrame&&!quiet?Math.min(1,(elapsed-start)/.22):1;
    const size=quiet?128*quietAvatarScale(elapsed):128,inset=(128-size)/2;
    context.clearRect(0,0,128,128);
    if(opacity<1){context.globalAlpha=1-opacity;context.drawImage(previous,0,0);}
    context.globalAlpha=opacity;context.drawImage(image,inset,inset,size,size);
    context.globalAlpha=1;element.dataset.frame=String(frame);element.dataset.clip=clip;element.dataset.ready='true';
   }});
  };
  const observer=new IntersectionObserver(entries=>{inView=entries.at(-1)?.isIntersecting??false;sync();});
  observer.observe(element);document.addEventListener('visibilitychange',sync);reduced.addEventListener('change',sync);
  return()=>{disposed=true;unsubscribe?.();observer.disconnect();document.removeEventListener('visibilitychange',sync);reduced.removeEventListener('change',sync);};
 },[portrait,clip,animate]);
 return <span className="bot-avatar portrait-avatar" role="img" aria-label="Caelis Bot" data-portrait={animate?clip:'still'}>
  <img key={portrait.poster} src={url(portrait.poster)} alt="" draggable={false} onError={event=>{if(!event.currentTarget.dataset.fallback){event.currentTarget.dataset.fallback='true';event.currentTarget.src='/icons/caelis-avatar.png';}}}/>
  {animate&&<canvas key={portrait.key} ref={canvas} width={portrait.frameSize} height={portrait.frameSize} aria-hidden="true"/>}
 </span>;
}
