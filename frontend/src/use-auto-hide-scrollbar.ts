import {useLayoutEffect,useRef,type RefObject} from 'react';
import {attachOverlayScrollbar} from './overlay-scrollbar';
import {attachAutoHideScrollbar,type AutoHideScrollbarHandle} from './scrollbar-visibility';

export function useAutoHideScrollbar(
 ref:RefObject<HTMLElement|null>,
 options:{thumb:RefObject<HTMLDivElement|null>;enabled?:boolean;isProgrammatic?:()=>boolean;onUserScroll?:()=>void},
):RefObject<AutoHideScrollbarHandle|null>{
 const handle=useRef<AutoHideScrollbarHandle|null>(null);
 const enabled=options.enabled??true;
 const callbacks=useRef(options);
 callbacks.current=options;
 const thumbRef=options.thumb;
 useLayoutEffect(()=>{
  const element=ref.current;
  if(!enabled||!element)return;
  const isProgrammatic=()=>callbacks.current.isProgrammatic?.()??false;
  const thumb=thumbRef.current;
  const macOS=element.ownerDocument.documentElement.dataset.platform==='macos';
  const attached=macOS&&thumb
   ?attachOverlayScrollbar(element,thumb,isProgrammatic,()=>callbacks.current.onUserScroll?.())
   :attachAutoHideScrollbar(element,{isProgrammatic});
  handle.current=attached;
  return()=>{
   attached.dispose();
   if(handle.current===attached)handle.current=null;
  };
 },[ref,thumbRef,enabled]);
 return handle;
}
