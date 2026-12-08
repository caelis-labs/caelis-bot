import {useLayoutEffect,useRef,type RefObject} from 'react';
import {attachAutoHideScrollbar,type AutoHideScrollbarHandle} from './scrollbar-visibility';

export function useAutoHideScrollbar(
 ref:RefObject<HTMLElement|null>,
 options?:{enabled?:boolean;isProgrammatic?:()=>boolean},
):RefObject<AutoHideScrollbarHandle|null>{
 const handle=useRef<AutoHideScrollbarHandle|null>(null);
 const enabled=options?.enabled??true;
 const programmatic=useRef(options?.isProgrammatic);
 programmatic.current=options?.isProgrammatic;
 useLayoutEffect(()=>{
  const element=ref.current;
  if(!enabled||!element)return;
  const attached=attachAutoHideScrollbar(element,{
   isProgrammatic:()=>programmatic.current?.()??false,
  });
  handle.current=attached;
  return()=>{
   attached.dispose();
   if(handle.current===attached)handle.current=null;
  };
 },[ref,enabled]);
 return handle;
}
