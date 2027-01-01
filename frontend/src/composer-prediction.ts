import {useCallback,useLayoutEffect,useRef,useState} from 'react';
import type {Snapshot} from './backend/contract';
import {backend} from './desktop';
type Attempt={key:string;epoch:string;pending:boolean;text:string};
const foreground=()=>!document.hidden&&document.hasFocus();

export function useComposerPrediction(snapshot:Snapshot|null,active:boolean,empty:boolean,ready:boolean,busy:boolean){
 // Only the sending panel can observe the first eligible completion live.
 const submitted=useRef<string|undefined>(undefined);
 const slot=useRef<Attempt|null>(null);
 const [focused,setFocused]=useState(foreground);
 const [result,setResult]=useState<Attempt|null>(null);
 const cancelPending=useCallback(()=>{
  const a=slot.current;
  if(a?.pending){
   a.pending=false;
   void backend('CancelComposerPrediction',a.key).catch(()=>{});
  }
 },[]);
 useLayoutEffect(()=>{
  const leave=()=>{setFocused(false);cancelPending();};
  const sync=()=>setFocused(foreground());
  const events=['blur','pagehide','web-editor-lost'];
  for(const name of events)window.addEventListener(name,leave);
  for(const name of ['focus','pageshow'])window.addEventListener(name,sync);
  document.addEventListener('visibilitychange',sync);
  return ()=>{
   for(const name of events)window.removeEventListener(name,leave);
   for(const name of ['focus','pageshow'])window.removeEventListener(name,sync);
   document.removeEventListener('visibilitychange',sync);
   cancelPending();
  };
 },[cancelPending]);
 const key=snapshot?.predictionKey,epoch=snapshot?.processEpoch;
 const visible=focused&&active&&empty&&!busy&&ready&&snapshot?.connection==='ready'&&snapshot.phase==='completed'&&snapshot.canSend&&!snapshot.currentTurn&&!snapshot.scheduled&&!snapshot.maintenance;
 useLayoutEffect(()=>{
  const live=!!key&&!!submitted.current&&submitted.current===snapshot?.lastReceipt?.id;
  // A fast completion can arrive before the submit handler finishes.
  if(live&&(!busy||!empty||!active||!focused||!foreground()))submitted.current=undefined;
  const old=slot.current;
  if(old&&(old.key!==key||old.epoch!==epoch)){cancelPending();slot.current=null;setResult(null);}
  if(!key||!epoch||!visible||!foreground()){cancelPending();return;}
  if(slot.current)return;
  const a={key,epoch,pending:true,text:''};
  slot.current=a;
  void backend<string>('ComposerPrediction',epoch,key,live).then(value=>{
   if(slot.current!==a||!a.pending||!foreground())return;
   a.text=value;
   setResult(a);
  }).catch(()=>{}).finally(()=>{a.pending=false;});
 },[visible,key,epoch,cancelPending,busy,empty,active,focused]);
 return {preview:visible&&result?.key===key&&result?.epoch===epoch?result?.text:'',cancelPending,markForegroundSend:(id:string)=>{
  if(!active||!foreground()||!snapshot?.canSend||snapshot.currentTurn)return false;
  submitted.current=id;
  return true;
 }};
}
