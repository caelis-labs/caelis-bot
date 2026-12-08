import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import type {ComponentProps,CSSProperties} from 'react';
import {CursorIcon} from '@phosphor-icons/react/dist/csr/Cursor';
import {ArrowUpRightIcon} from '@phosphor-icons/react/dist/csr/ArrowUpRight';
import {PencilSimpleIcon} from '@phosphor-icons/react/dist/csr/PencilSimple';
import {RectangleIcon} from '@phosphor-icons/react/dist/csr/Rectangle';
import {TextTIcon} from '@phosphor-icons/react/dist/csr/TextT';
import {CheckerboardIcon} from '@phosphor-icons/react/dist/csr/Checkerboard';
import {EyeSlashIcon} from '@phosphor-icons/react/dist/csr/EyeSlash';
import {ArrowUUpLeftIcon} from '@phosphor-icons/react/dist/csr/ArrowUUpLeft';
import {ArrowUUpRightIcon} from '@phosphor-icons/react/dist/csr/ArrowUUpRight';
import {CopyIcon} from '@phosphor-icons/react/dist/csr/Copy';
import {FloppyDiskIcon} from '@phosphor-icons/react/dist/csr/FloppyDisk';
import {PushPinIcon} from '@phosphor-icons/react/dist/csr/PushPin';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import {SparkleIcon} from '@phosphor-icons/react/dist/csr/Sparkle';
import {BrowserIcon} from '@phosphor-icons/react/dist/csr/Browser';
import {MonitorIcon} from '@phosphor-icons/react/dist/csr/Monitor';
import {desktop} from './desktop';
import {useI18n} from './i18n';
import {
 CAPTURE_TEXT_CORNER_RADIUS,CAPTURE_TEXT_FONT_FAMILY,CAPTURE_TEXT_MIN_WIDTH,CAPTURE_TEXT_PAD_X,CAPTURE_TEXT_PAD_Y,
 addCaptureMark,appendCaptureBrushPoint,applyCaptureHistoryCommand,applyCaptureSelectionMove,canRedoCapture,canUndoCapture,captureCommandKey,
 captureDimensionsBadgePosition,captureDragRect,captureKeyAction,captureMarkBounds,captureResizeCursor,captureTextBackdrop,captureTextFont,captureTextFontSize,
 captureTextLineHeight,captureToolbarPosition,commitCaptureTextDraft,emptyHistory,estimateCaptureTextWidth,
 fitCaptureTextDraftInSelection,hitTestCaptureMark,hitTestCaptureTextMark,moveCaptureSelection,paintCaptureMark,
 removeCaptureMark,replaceCaptureMark,resizeCaptureSelection,resolveCapturePointerHit,translateCaptureMark,
} from './capture-editor';
import type {CaptureHistory,CaptureMark,CaptureRect,CaptureTextDraft,Point} from './capture-editor';
import {captureDocumentReader,captureImage,confirmCapture} from './capture-recovery';
import type {CaptureDocument as Document} from './capture-recovery';
const clamp=(n:number,max:number)=>Math.max(0,Math.min(n,max));
const clampToSelection=(p:Point,sel:CaptureRect):Point=>({
 x:Math.max(sel.x,Math.min(sel.x+sel.width,p.x)),
 y:Math.max(sel.y,Math.min(sel.y+sel.height,p.y)),
});
type CaptureDragState=
 |{mode:'draw';mark:CaptureMark}
 |{mode:'new-selection';start:Point;end:Point}
 |{mode:'move-selection';start:Point;original:CaptureRect}
 |{mode:'resize-selection';edges:number;original:CaptureRect}
 |{mode:'move-mark';index:number;start:Point;original:CaptureMark;preview:CaptureMark;moved:boolean};
function CaptureButton({label,children,...props}:ComponentProps<'button'>&{label:string}) {
 return <button type="button" className="capture-icon-button" title={label} aria-label={label} {...props}>{children}</button>;
}

export function WindowsCapture(){
 const params=new URLSearchParams(location.search),slot=params.get('slot')||'';
 const [id,setID]=useState(params.get('id')||'');
 useEffect(()=>{
  if(!slot)return;
  let live=true,received=false;
  const open=(event:Event)=>{received=true;setID((event as CustomEvent<string>).detail);};
  window.addEventListener('capture-open',open);
  void desktop<string>('WindowsCaptureSlot',slot).then(value=>{if(live&&!received)setID(value);}).catch(()=>{});
  return()=>{live=false;window.removeEventListener('capture-open',open);};
 },[slot]);
 return id?<WindowsCaptureEditor key={id} id={id}/>:null;
}
function WindowsCaptureEditor({id}:{id:string}){
 const {t}=useI18n();
 const [doc,setDoc]=useState<Document|null>(null),[selection,setSelection]=useState<CaptureRect|null>(null),[history,setHistory]=useState<CaptureHistory>(emptyHistory);
 const [kind,setKind]=useState('select'),[note,setNote]=useState(''),[actionError,setError]=useState(''),[busy,setBusy]=useState(false);
 const [activeText,setActiveText]=useState<CaptureTextDraft|null>(null),[ink,setInk]=useState('#e63854'),[width,setWidth]=useState(3),[pointer,setPointer]=useState<Point|null>(null);
 const [selectedMark,setSelectedMark]=useState(-1),[canvasCursor,setCanvasCursor]=useState('crosshair');
 const workspace=useRef<HTMLElement>(null),canvas=useRef<HTMLCanvasElement>(null),magnifier=useRef<HTMLCanvasElement>(null),source=useRef<HTMLImageElement|null>(null),drag=useRef<CaptureDragState|null>(null);
 const textArea=useRef<HTMLTextAreaElement>(null),composingRef=useRef(false);
 const [canvasBox,setCanvasBox]=useState<{left:number;top:number;width:number;height:number}|null>(null);
 const initialized=useRef(false),performing=useRef(false),acknowledged=useRef(0);
 const [loaded,setLoaded]=useState<{image:string;presentation:number}|null>(null),[confirmed,setConfirmed]=useState(false);
 const reader=useRef<ReturnType<typeof captureDocumentReader>|null>(null);
 const [recovery,setRecovery]=useState<{document?:boolean;image?:number;ready?:number}>({});
 const imageLoaded=!!doc&&loaded?.image===doc.image&&loaded.presentation===doc.presentation;
 const error=actionError||(recovery.document||doc&&(recovery.image===doc.presentation||recovery.ready===doc.presentation)?t('native.capture.windowsImageFailed'):'');
 const toolbar=useRef<HTMLDivElement>(null),dimensionsBadge=useRef<HTMLSpanElement>(null);
 const [selecting,setSelecting]=useState(false),[toolbarRect,setToolbarRect]=useState<CaptureRect|null>(null),[widthOpen,setWidthOpen]=useState(false);
 const [badgeSize,setBadgeSize]=useState<{width:number;height:number}>({width:76,height:22});
 const showToolbar=confirmed&&!!selection&&selection.width>0&&selection.height>0&&!selecting;
 const showDimensions=(confirmed||selecting)&&!!selection&&selection.width>0&&selection.height>0;
 const locked=busy||doc?.outcome==='unknown'||doc?.outcome==='accepted';
 const report=(phase:string)=>{if(doc?.diagnostics)void desktop('WindowsCaptureInput',id,phase).catch(()=>{});};
 useEffect(()=>{
  if(!doc?.diagnostics)return;
  const focus=()=>report('dom_focus'),blur=()=>report('dom_blur');
  window.addEventListener('focus',focus);window.addEventListener('blur',blur);
  return()=>{window.removeEventListener('focus',focus);window.removeEventListener('blur',blur);};
 },[doc?.diagnostics]);
 useEffect(()=>{
  const focus=()=>workspace.current?.focus({preventScroll:true});
  window.addEventListener('capture-focus',focus);
  return()=>window.removeEventListener('capture-focus',focus);
 },[]);
 useLayoutEffect(()=>{
  const panel=toolbar.current,c=canvas.current;
  if(!showToolbar||!panel||!c||!selection||!doc){setToolbarRect(null);return;}
  const position=()=>{
   const r=c.getBoundingClientRect();
   const card={width:panel.offsetWidth,height:panel.offsetHeight};
   const pt=captureToolbarPosition({x:r.left+selection.x*r.width/doc.width,y:r.top+selection.y*r.height/doc.height,width:selection.width*r.width/doc.width,height:selection.height*r.height/doc.height},{width:window.innerWidth,height:window.innerHeight},card);
   setToolbarRect({x:pt.x,y:pt.y,width:card.width,height:card.height});
  };
  position();const observer=new ResizeObserver(position);observer.observe(panel);observer.observe(c);window.addEventListener('resize',position);
  return()=>{observer.disconnect();window.removeEventListener('resize',position);};
 },[showToolbar,selection,doc?.width,doc?.height,doc?.outcome,widthOpen]);
 useLayoutEffect(()=>{
  const el=dimensionsBadge.current;
  if(!showDimensions||!el)return;
  const w=el.offsetWidth,h=el.offsetHeight;
  if(w>0&&h>0)setBadgeSize(prev=>prev.width===w&&prev.height===h?prev:{width:w,height:h});
 },[showDimensions,selection?.width,selection?.height]);
 const refresh=()=>reader.current?.refresh()??Promise.resolve();
 useEffect(()=>{
  const current=captureDocumentReader(id,()=>desktop<Document>('WindowsCaptureDocument',id),d=>{
   setDoc(d);
   if(!initialized.current){setSelection({x:0,y:0,width:d.width,height:d.height});setConfirmed(d.outcome!=='draft');initialized.current=true;}
  },failed=>setRecovery(value=>({...value,document:failed})));
  reader.current=current;
  const receipt=()=>void current.refresh().catch(()=>{});receipt();window.addEventListener('capture-receipt',receipt);
  const timer=window.setInterval(()=>void desktop('RefreshWindowsCapture',id).catch(()=>{}),5000);
  return()=>{current.stop();reader.current=null;window.removeEventListener('capture-receipt',receipt);window.clearInterval(timer);};
 },[id]);
 useEffect(()=>{
  if(!doc)return;
  const controller=new AbortController(),signal=controller.signal;
  void captureImage(doc.image,signal).then(image=>{
   if(signal.aborted)return;
   source.current=image;setLoaded({image:doc.image,presentation:doc.presentation});
   setRecovery(value=>({...value,image:undefined}));
   if(doc.diagnostics)void desktop('WindowsCaptureInput',id,'image_decoded').catch(()=>{});
  }).catch(()=>{if(!signal.aborted)setRecovery(value=>({...value,image:doc.presentation}));});
  return()=>controller.abort();
 },[doc?.image,doc?.presentation,id]);
 const paintSelection=(ctx:CanvasRenderingContext2D,r:CaptureRect,marks=history.marks,hiddenIndex=activeText?.index??-1,includeLiveDrag=false)=>{
  ctx.save();ctx.beginPath();ctx.rect(r.x,r.y,r.width,r.height);ctx.clip();
  const activeDrag=includeLiveDrag?drag.current:null;
  marks.forEach((m,i)=>{
   if(i===hiddenIndex)return;
   if(activeDrag?.mode==='move-mark'&&activeDrag.index===i){paintCaptureMark(ctx,activeDrag.preview);return;}
   paintCaptureMark(ctx,m);
  });
  if(activeDrag?.mode==='draw')paintCaptureMark(ctx,activeDrag.mark);
  ctx.restore();
 };
 const measureText=(value:string,strokeWidth:number)=>{
  const ctx=canvas.current?.getContext('2d');
  if(!ctx)return estimateCaptureTextWidth(value,strokeWidth);
  ctx.save();ctx.font=captureTextFont(strokeWidth);
  const measured=ctx.measureText(value).width;
  ctx.restore();
  return measured;
 };
 const commitActiveText=(baseHistory=history):CaptureHistory=>{
  if(!activeText)return baseHistory;
  composingRef.current=false;
  const next=commitCaptureTextDraft(baseHistory,activeText,selection,measureText);
  setActiveText(null);
  if(next!==baseHistory)setHistory(next);
  return next;
 };
 const runHistoryCommand=(redo:boolean)=>{
  composingRef.current=false;
  const res=applyCaptureHistoryCommand(history,activeText,redo,selection,measureText);
  setActiveText(res.draft);
  setSelectedMark(-1);
  setHistory(res.history);
 };
 const cancelActiveText=()=>{
  composingRef.current=false;
  setActiveText(null);
  workspace.current?.focus({preventScroll:true});
 };
 const openTextEdit=(p:Point,existingIndex:number,baseHistory=history)=>{
  if(!selection||!doc)return;
  if(existingIndex>=0&&existingIndex<baseHistory.marks.length){
   const mark=baseHistory.marks[existingIndex];
   setInk(mark.ink);setWidth(mark.width);
   const avail=Math.max(1,selection.x+selection.width-mark.start.x);
   const maxWidth=mark.maxWidth&&mark.maxWidth>0?Math.min(mark.maxWidth,avail):avail;
   setActiveText({origin:mark.start,maxWidth,value:mark.text||'',index:existingIndex,original:mark,ink:mark.ink,width:mark.width});
  }else{
   const minW=Math.min(CAPTURE_TEXT_MIN_WIDTH,Math.max(1,selection.width));
   const minH=Math.min(captureTextLineHeight(width)+CAPTURE_TEXT_PAD_Y*2,Math.max(1,selection.height));
   const ox=Math.max(selection.x,Math.min(p.x,selection.x+selection.width-minW));
   const oy=Math.max(selection.y,Math.min(p.y,selection.y+selection.height-minH));
   const maxWidth=Math.max(1,selection.x+selection.width-ox);
   setActiveText({origin:{x:ox,y:oy},maxWidth,value:'',index:-1,original:null,ink,width});
  }
 };
 useLayoutEffect(()=>{
  const c=canvas.current;
  if(!imageLoaded||!c){setCanvasBox(null);return;}
  const sync=()=>{const r=c.getBoundingClientRect();setCanvasBox({left:r.left,top:r.top,width:r.width,height:r.height});};
  sync();const observer=new ResizeObserver(sync);observer.observe(c);window.addEventListener('resize',sync);
  return()=>{observer.disconnect();window.removeEventListener('resize',sync);};
 },[imageLoaded,doc?.width,doc?.height,doc?.outcome]);
 const render=(d=doc)=>{
  const c=canvas.current,im=source.current;if(!c||!im||!d)return;c.width=d.width;c.height=d.height;
  const ctx=c.getContext('2d')!;ctx.drawImage(im,0,0,d.width,d.height);
  // The initial full-screen selection is only a keyboard default. Until the
  // user confirms or drags a region, dim the whole image to signal capture mode.
  const newSel=drag.current?.mode==='new-selection'?dragRect(drag.current.start,drag.current.end):null;
  const highlight=selecting?(drag.current?.mode==='new-selection'?newSel:selection):confirmed?selection:null;
  if(!highlight){ctx.fillStyle='#0006';ctx.fillRect(0,0,d.width,d.height);return;}
  if(selection){
   paintSelection(ctx,selection,history.marks,activeText?.index??-1,true);
   ctx.fillStyle='#0006';ctx.fillRect(0,0,d.width,selection.y);ctx.fillRect(0,selection.y+selection.height,d.width,d.height-selection.y-selection.height);ctx.fillRect(0,selection.y,selection.x,selection.height);ctx.fillRect(selection.x+selection.width,selection.y,d.width-selection.x-selection.width,selection.height);
   // Keep the outline visible against both light and dark pixels and inside
   // the screen edges. Its width is stable in CSS pixels at every DPI.
   const unit=d.width/Math.max(1,c.getBoundingClientRect().width),inset=Math.min(unit*1.5,selection.width/2,selection.height/2);
   const r={x:selection.x+inset,y:selection.y+inset,width:Math.max(0,selection.width-inset*2),height:Math.max(0,selection.height-inset*2)};
   ctx.strokeStyle='#163b65';ctx.lineWidth=3*unit;ctx.strokeRect(r.x,r.y,r.width,r.height);
   ctx.strokeStyle='#70c8ff';ctx.lineWidth=unit;ctx.strokeRect(r.x,r.y,r.width,r.height);
   // Draw 8 selection corner/edge resize handles in preview (never exported).
   const handle=6*unit;
   for(let hx=0;hx<3;hx++)for(let hy=0;hy<3;hy++)if(hx!==1||hy!==1){
    const cx=selection.x+hx*selection.width/2,cy=selection.y+hy*selection.height/2;
    ctx.fillStyle='#ffffff';ctx.fillRect(cx-handle/2,cy-handle/2,handle,handle);
    ctx.strokeStyle='#163b65';ctx.lineWidth=unit;ctx.strokeRect(cx-handle/2,cy-handle/2,handle,handle);
   }
   // Preview-only highlight around the selected annotation in Select mode.
   if(kind==='select'&&selectedMark>=0&&selectedMark<history.marks.length&&!selecting){
    const activeMark=drag.current?.mode==='move-mark'&&drag.current.index===selectedMark?drag.current.preview:history.marks[selectedMark];
    const box=captureMarkBounds(activeMark,measureText,d.width);
    const pad=4*unit;
    ctx.save();
    ctx.beginPath();ctx.rect(selection.x,selection.y,selection.width,selection.height);ctx.clip();
    ctx.strokeStyle='#70c8ff';ctx.lineWidth=1.5*unit;ctx.setLineDash([5*unit,3*unit]);
    ctx.strokeRect(box.x-pad,box.y-pad,box.width+pad*2,box.height+pad*2);
    ctx.setLineDash([]);
    ctx.restore();
   }
  }
 };
 useLayoutEffect(()=>{if(imageLoaded&&doc)render();},[doc,selection,history,activeText?.index,imageLoaded,confirmed,selecting,kind,selectedMark]);
 useLayoutEffect(()=>{
  if(!imageLoaded||!doc||acknowledged.current===doc.presentation)return;
  const controller=new AbortController(),signal=controller.signal,presentation=doc.presentation;
  // Hidden WebViews may throttle animation frames. Paint before revealing;
  // record acknowledgement only after the idempotent native claim confirms.
  const timer=window.setTimeout(()=>{
   void confirmCapture(()=>desktop('WindowsCaptureReady',id,presentation),signal).then(()=>{
    if(signal.aborted)return;
    acknowledged.current=presentation;setRecovery(value=>({...value,ready:undefined}));
   }).catch(()=>{if(!signal.aborted)setRecovery(value=>({...value,ready:presentation}));});
  },0);
  return()=>{controller.abort();window.clearTimeout(timer);};
 },[id,doc?.presentation,doc?.image,imageLoaded]);
 useEffect(()=>{
  const c=magnifier.current,im=source.current;if(!c||!im||!pointer||!doc)return;
  c.width=128;c.height=128;const ctx=c.getContext('2d')!;ctx.imageSmoothingEnabled=false;ctx.fillStyle='#151922';ctx.fillRect(0,0,128,128);
  ctx.drawImage(im,pointer.x-16,pointer.y-16,32,32,0,0,128,128);ctx.strokeStyle='#57aaff';ctx.lineWidth=1;
  ctx.beginPath();ctx.moveTo(64,0);ctx.lineTo(64,128);ctx.moveTo(0,64);ctx.lineTo(128,64);ctx.stroke();
 },[pointer,doc]);
 const canvasScale=()=>canvas.current&&doc?(canvas.current.getBoundingClientRect().width||doc.width)/doc.width:1;
 const point=(e:{currentTarget:HTMLCanvasElement;clientX:number;clientY:number})=>{const r=e.currentTarget.getBoundingClientRect();return{x:Math.round(clamp((e.clientX-r.left)*doc!.width/r.width,doc!.width)),y:Math.round(clamp((e.clientY-r.top)*doc!.height/r.height,doc!.height))};};
 const dragRect=(start:Point,end:Point)=>captureDragRect(start,end,canvasScale());
 const select=(r:CaptureRect)=>{setActiveText(null);setSelectedMark(-1);setSelection(r);setConfirmed(true);setHistory(emptyHistory());setError('');};
 const perform=async(action:string)=>{
  if(!doc||!selection||selection.width<1||selection.height<1||performing.current||locked)return;
  if(action==='send'&&(doc.imageCapability!=='supported'||doc.outcome==='pinned')){report('send_unavailable');return;}
  const committedHistory=commitActiveText(history);
  report(`action_${action}`);
  performing.current=true;setBusy(true);setError('');
  try{
   if(doc.outcome==='pinned'){
    await desktop('ExportWindowsCapture',{id,selection,png:'',note:'',action});return;
   }
   // Mosaic reads absolute image pixels. Flatten at source coordinates before
   // cropping so its sampling and redaction match the preview at every offset.
   const flattened=document.createElement('canvas');flattened.width=doc.width;flattened.height=doc.height;
   const ctx=flattened.getContext('2d')!;ctx.drawImage(source.current!,0,0);paintSelection(ctx,selection,committedHistory.marks,-1);
   const crop=document.createElement('canvas');crop.width=selection.width;crop.height=selection.height;
   crop.getContext('2d')!.drawImage(flattened,selection.x,selection.y,selection.width,selection.height,0,0,selection.width,selection.height);
   await desktop('ExportWindowsCapture',{id,selection,png:crop.toDataURL('image/png').split(',')[1],note,action});
   if(action==='send')await refresh();
  }catch{
   setError(t(action==='save'?'native.capture.saveFailed':action==='send'?'native.capture.unknown':'native.capture.windowsActionUnconfirmed'));
   if(action==='send'){
    // A failed RPC is not evidence that dispatch failed. Keep this request
    // locked until its native receipt makes the outcome authoritative.
    setDoc(current=>current?{...current,outcome:'unknown'}:current);
    void refresh().catch(()=>{});
   }
  }finally{performing.current=false;setBusy(false);}
 };
 useEffect(()=>{
  if(doc?.outcome!=='pinned')return;
  const action=(event:Event)=>{
   const value=(event as CustomEvent<string>).detail;
   if(value==='copy'||value==='save')void perform(value);
   else if(value==='edit')void desktop('EditWindowsCapture',id).catch(()=>setError(t('native.capture.windowsActionUnconfirmed')));
   else if(value==='close')void desktop('CloseWindowsCapture',id);
  };
  window.addEventListener('capture-pin-action',action);return()=>window.removeEventListener('capture-pin-action',action);
 },[doc,selection,busy]);
 useEffect(()=>{
  const pin=()=>{if(doc?.outcome==='draft')void perform('pin');};
  window.addEventListener('capture-pin',pin);
  return()=>window.removeEventListener('capture-pin',pin);
 },[doc,selection,history,activeText,ink,width,note,busy]);
 useEffect(()=>{
  const key=(e:KeyboardEvent)=>{
   const editing=e.target instanceof HTMLInputElement||e.target instanceof HTMLTextAreaElement||e.target instanceof HTMLSelectElement||(e.target instanceof HTMLElement&&e.target.isContentEditable);
   const commandKey=captureCommandKey(e,editing);
   const action=captureKeyAction(commandKey||e.key,e.ctrlKey);
   if(action&&action!=='all')report(`key_${action}`);
   else if(e.keyCode===229&&['KeyC','KeyS','Enter','F3'].includes(e.code))report('key_ime');
   if(commandKey===null)return;
   if(commandKey==='Escape'){
    e.preventDefault();
    if(activeText){cancelActiveText();return;}
    void desktop('CloseWindowsCapture',id);return;
   }
   if(locked)return;
   if(editing){
    if(e.target instanceof HTMLTextAreaElement&&e.target.dataset.captureText==='true')return;
    const input=e.target as HTMLInputElement;
    if(e.key==='Enter'&&input.dataset.captureNote==='true'){e.preventDefault();void perform('send');}
    else if(e.ctrlKey&&!e.altKey&&!e.shiftKey&&e.key.toLowerCase()==='s'){e.preventDefault();void perform('save');}
    else if(e.ctrlKey&&!e.altKey&&!e.shiftKey&&e.key.toLowerCase()==='c'&&input.selectionStart!==null&&input.selectionStart===input.selectionEnd){e.preventDefault();void perform('copy');}
    return;
   }
   if(e.target instanceof HTMLButtonElement&&(commandKey==='Enter'||commandKey===' '))return;
   if(activeText&&commandKey==='Enter'){e.preventDefault();return;}
   if(e.ctrlKey&&commandKey.toLowerCase()==='z'){e.preventDefault();runHistoryCommand(e.shiftKey);}
   else if(e.ctrlKey&&commandKey.toLowerCase()==='y'){e.preventDefault();runHistoryCommand(true);}
   else if(!e.altKey&&!e.shiftKey&&captureKeyAction(commandKey,e.ctrlKey)){
    e.preventDefault();const action=captureKeyAction(commandKey,e.ctrlKey)!;
    if(action==='all'&&doc)select({x:0,y:0,width:doc.width,height:doc.height});
    else if(action!=='all'&&(action!=='pin'||doc?.outcome!=='pinned'))void perform(action);
   }
   else if(e.key===' '&&doc?.outcome==='pinned'){e.preventDefault();void desktop('EditWindowsCapture',id);}
   else if((e.key==='Backspace'||e.key==='Delete')&&doc?.outcome==='draft'&&kind==='select'&&selectedMark>=0&&selectedMark<history.marks.length){
    e.preventDefault();
    setHistory(h=>removeCaptureMark(h,selectedMark));
    setSelectedMark(-1);
   }
   else if(selection&&doc?.outcome==='draft'&&['ArrowLeft','ArrowRight','ArrowUp','ArrowDown'].includes(e.key)){
    e.preventDefault();
    const step=e.shiftKey?10:1;
    const dx=e.key==='ArrowLeft'?-step:e.key==='ArrowRight'?step:0;
    const dy=e.key==='ArrowUp'?-step:e.key==='ArrowDown'?step:0;
    const moved=applyCaptureSelectionMove(history,activeText,selection,dx,dy,doc.width,doc.height,measureText);
    setActiveText(moved.draft);setHistory(moved.history);setSelection(moved.selection);
   }
  };window.addEventListener('keydown',key);return()=>window.removeEventListener('keydown',key);
 },[doc,selection,history,activeText,ink,width,note,busy,kind,selectedMark]);
 const activeCanvasBox=canvasBox??(canvas.current?(()=>{const r=canvas.current.getBoundingClientRect();return r.width>0&&r.height>0?{left:r.left,top:r.top,width:r.width,height:r.height}:null;})():null);
 const textEditorBox=(()=>{
  if(!activeText||!activeCanvasBox||!selection||!doc||doc.outcome==='pinned')return null;
  const sx=activeCanvasBox.width/doc.width,sy=activeCanvasBox.height/doc.height;
  const padX=CAPTURE_TEXT_PAD_X*sx,padY=CAPTURE_TEXT_PAD_Y*sy;
  const fontSize=captureTextFontSize(activeText.width)*sy,lineHeight=captureTextLineHeight(activeText.width)*sy;
  const fitted=fitCaptureTextDraftInSelection(activeText,selection,measureText);
  // Once any line wraps, expand the textarea to the exact maxWidth so browser
  // wrapping matches Canvas wrapping and never squeezes a wrapped line narrower.
  const boxW=fitted.layout.wrapped
   ?fitted.maxWidth*sx
   :Math.min(fitted.maxWidth*sx,Math.max(fitted.effectiveMinWidth*sx,fitted.layout.contentWidth*sx+padX*2+8));
  const boxH=fitted.clippedHeight*sy;
  const maxViewH=fitted.maxHeight*sy;
  const style:CSSProperties={
   left:activeCanvasBox.left+fitted.origin.x*sx,
   top:activeCanvasBox.top+fitted.origin.y*sy,
   width:boxW,
   height:boxH,
   maxHeight:maxViewH,
   padding:`${padY}px ${padX}px`,
   fontFamily:CAPTURE_TEXT_FONT_FAMILY,
   fontWeight:600,
   fontSize:`${fontSize}px`,
   lineHeight:`${lineHeight}px`,
   color:activeText.ink,
   background:captureTextBackdrop(activeText.ink),
   borderRadius:`${CAPTURE_TEXT_CORNER_RADIUS*sy}px`,
  };
  return{style,boxH,maxViewH,selTopPx:activeCanvasBox.top+selection.y*sy,selBottomPx:activeCanvasBox.top+(selection.y+selection.height)*sy,originTopPx:activeCanvasBox.top+fitted.origin.y*sy};
 })();
 useEffect(()=>{
  if(activeText&&textEditorBox&&textArea.current){
   textArea.current.focus({preventScroll:true});
   const len=textArea.current.value.length;
   textArea.current.setSelectionRange(len,len);
  }
 },[activeText?.index,activeText?.origin.x,activeText?.origin.y,Boolean(textEditorBox)]);
 useLayoutEffect(()=>{
  const el=textArea.current;
  if(!el||!textEditorBox)return;
  el.style.height=`${textEditorBox.boxH}px`;
  if(el.scrollHeight>textEditorBox.boxH){
   const desired=Math.min(el.scrollHeight,textEditorBox.selBottomPx-textEditorBox.selTopPx);
   const shiftedTop=Math.max(textEditorBox.selTopPx,Math.min(textEditorBox.originTopPx,textEditorBox.selBottomPx-desired));
   el.style.top=`${shiftedTop}px`;
   el.style.height=`${Math.min(desired,textEditorBox.selBottomPx-shiftedTop)}px`;
  }
 },[activeText?.value,activeText?.width,activeText?.maxWidth,activeCanvasBox?.width,activeCanvasBox?.height,textEditorBox?.boxH]);
 const dimensionsBadgePoint=(()=>{
  if(!showDimensions||!selection||!activeCanvasBox||!doc)return null;
  const sx=activeCanvasBox.width/doc.width,sy=activeCanvasBox.height/doc.height;
  return captureDimensionsBadgePosition(
   {x:activeCanvasBox.left+selection.x*sx,y:activeCanvasBox.top+selection.y*sy,width:selection.width*sx,height:selection.height*sy},
   {width:window.innerWidth,height:window.innerHeight},
   badgeSize,
   showToolbar?toolbarRect:null,
  );
 })();
 if(!doc)return error?<main className="capture-workspace"><p role="status">{error}</p></main>:null;
 const label=(key:Parameters<typeof t>[0])=>t(key).replace('⇧⌘','Ctrl+Shift+').replace('⌘','Ctrl+');
 const selectionHint=t(doc.screen?'native.capture.windowsSelect':'native.capture.windowsSelectImage');
 if(doc.outcome==='pinned')return <main ref={workspace} tabIndex={-1} className="capture-pin" style={{'--custom-contextmenu':id} as CSSProperties}
  onDoubleClick={()=>void desktop('CloseWindowsCapture',id)}
  onWheel={event=>{if(!busy&&event.deltaY)void desktop('ResizeWindowsPin',id,event.deltaY<0?1.08:1/1.08);}}>
  <img className="capture-pin-image" draggable={false} src={doc.image} alt={t('native.capture.pin')}/>
  {error&&<p className="capture-pin-error" role="alert">{error}</p>}
 </main>;
 return <main ref={workspace} tabIndex={-1} className="capture-workspace capture-editor" style={{visibility:imageLoaded?'visible':'hidden'}}>
 {showDimensions&&selection&&<span ref={dimensionsBadge} className="capture-dimensions-badge" aria-hidden="true" style={dimensionsBadgePoint?{left:dimensionsBadgePoint.x,top:dimensionsBadgePoint.y}:{left:-9999,top:-9999,visibility:'hidden'}}>{selection.width} × {selection.height}</span>}
 {showToolbar&&<div ref={toolbar} className="capture-palette" style={{left:toolbarRect?.x??0,top:toolbarRect?.y??0,visibility:toolbarRect?'visible':'hidden'}}>
  <div className="capture-toolbar" role="toolbar" aria-label={t('native.capture.edit')}>
   {([['select',CursorIcon],['rectangle',RectangleIcon],['arrow',ArrowUpRightIcon],['brush',PencilSimpleIcon],['mosaic',CheckerboardIcon],['redact',EyeSlashIcon],['text',TextTIcon]] as const).map(([k,Icon])=><CaptureButton key={k} label={t(`native.capture.tool.${k}`)} disabled={locked} aria-pressed={kind===k} onClick={()=>{commitActiveText();setKind(k);setSelectedMark(-1);setWidthOpen(false);}}><Icon weight="regular"/></CaptureButton>)}
   <span className="capture-separator"/>
   <label className="capture-color" title={t('native.capture.color')}><span className="capture-color-dot" style={{backgroundColor:ink}} aria-hidden="true"/><input type="color" aria-label={t('native.capture.color')} value={ink} disabled={locked} onChange={e=>{const v=e.target.value;setInk(v);setActiveText(c=>c?{...c,ink:v}:c);}}/></label>
   <CaptureButton label={t('native.capture.width')} disabled={locked} aria-expanded={widthOpen} onClick={()=>setWidthOpen(v=>!v)}><svg viewBox="0 0 20 20" aria-hidden="true"><path d="M3 5h14" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round"/><path d="M3 10h14" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round"/><path d="M3 15.5h14" stroke="currentColor" strokeWidth="3.2" strokeLinecap="round"/></svg></CaptureButton>
   <span className="capture-separator"/>
   <CaptureButton label={label('native.capture.undo')} disabled={(!canUndoCapture(history)&&!activeText?.value.trim())||locked} onClick={()=>runHistoryCommand(false)}><ArrowUUpLeftIcon weight="regular"/></CaptureButton>
   <CaptureButton label={label('native.capture.redo')} disabled={!canRedoCapture(history)||locked} onClick={()=>runHistoryCommand(true)}><ArrowUUpRightIcon weight="regular"/></CaptureButton>
   <span className="capture-separator"/>
   <CaptureButton label={t('native.capture.windowsCancel')} onClick={()=>{cancelActiveText();void desktop('CloseWindowsCapture',id);}}><XIcon weight="regular"/></CaptureButton>
   <CaptureButton label={t('native.capture.windowsPin')} disabled={locked} onClick={()=>void perform('pin')}><PushPinIcon weight="regular"/></CaptureButton>
   <CaptureButton label={label('native.capture.save')} disabled={locked} onClick={()=>void perform('save')}><FloppyDiskIcon weight="regular"/></CaptureButton>
   <CaptureButton label={label('native.capture.copy')} disabled={locked} onClick={()=>void perform('copy')}><CopyIcon weight="regular"/></CaptureButton>
  </div>
  {widthOpen&&<div className="capture-options"><label>{t('native.capture.width')}<input type="range" min="1" max="16" aria-label={t('native.capture.width')} value={width} disabled={locked} onChange={e=>{const v=Number(e.target.value);setWidth(v);setActiveText(c=>c?{...c,width:v}:c);}}/><output>{width}</output></label></div>}
  <div className="capture-composer-row">
   <div className="capture-scope-inline">
    <CaptureButton label={t('native.capture.windowsWindow')} disabled={!doc.window.width||locked} onClick={()=>select(doc.window)}><BrowserIcon weight="regular"/></CaptureButton>
    <CaptureButton label={t(doc.screen?'native.capture.windowsDisplay':'native.capture.windowsImage')} disabled={locked} onClick={()=>select({x:0,y:0,width:doc.width,height:doc.height})}><MonitorIcon weight="regular"/></CaptureButton>
   </div>
   <div className="capture-composer"><input data-capture-note="true" aria-label={t('native.capture.note')} placeholder={t('native.capture.note')} value={note} disabled={locked} onFocus={()=>commitActiveText()} onChange={e=>setNote(e.target.value)}/>
    <button className="capture-ask" disabled={locked||doc.imageCapability!=='supported'} title={doc.imageCapability==='supported'?t('native.capture.windowsAsk'):t('native.capture.imageUnknown')} onClick={()=>void perform('send')}><SparkleIcon aria-hidden="true"/>{t('native.capture.askButton')}</button>
   </div>
  </div>
  {(error||doc.message||doc.outcome==='unknown')&&<p className="capture-notice" role="status">{error||doc.message||t('native.capture.unknown')}</p>}
 </div>}
 <div className="capture-canvas-area"><canvas ref={canvas} aria-label={selectionHint} style={{cursor:canvasCursor}}
  onDoubleClick={e=>{
   const p=point(e);
   if(kind==='select'&&selection&&p.x>=selection.x&&p.y>=selection.y&&p.x<selection.x+selection.width&&p.y<selection.y+selection.height){
    const hit=hitTestCaptureTextMark(history.marks,p,-1,measureText,doc.width);
    if(hit>=0){setKind('text');setSelectedMark(-1);openTextEdit(p,hit);return;}
    if(hitTestCaptureMark(history.marks,p,-1,measureText,doc.width,6/Math.max(0.1,canvasScale()))>=0)return;
    void perform('copy');
   }
  }}
  onContextMenu={e=>{
   e.preventDefault();if(locked)return;drag.current=null;setSelecting(false);setSelectedMark(-1);
   if(activeText){commitActiveText();return;}
   if(kind!=='select'){setKind('select');render();return;}
   if(confirmed){select({x:0,y:0,width:doc.width,height:doc.height});setConfirmed(false);}
   else void desktop('CloseWindowsCapture',id);
  }}
  onPointerDown={e=>{
   const hadText=activeText!==null;
   const nextHistory=commitActiveText(history);
   if(e.button===0)workspace.current?.focus({preventScroll:true});
   if(locked||e.button!==0)return;const p=point(e);
   if(kind==='select'){
    setWidthOpen(false);
    if(!confirmed||!selection){
     setSelectedMark(-1);
     e.currentTarget.setPointerCapture(e.pointerId);
     drag.current={mode:'new-selection',start:p,end:p};
     setSelecting(true);
     return;
    }
    const hit=resolveCapturePointerHit(selection,nextHistory.marks,p,{measure:measureText,canvasWidth:doc.width,scale:canvasScale()});
    e.currentTarget.setPointerCapture(e.pointerId);
    if(hit.target==='resize'){
     setSelectedMark(-1);
     drag.current={mode:'resize-selection',edges:hit.edges,original:selection};
     setSelecting(true);
     setCanvasCursor(captureResizeCursor(hit.edges));
    }else if(hit.target==='mark'){
     const orig=nextHistory.marks[hit.index];
     setSelectedMark(hit.index);
     drag.current={mode:'move-mark',index:hit.index,start:p,original:orig,preview:orig,moved:false};
     setCanvasCursor('grabbing');
    }else if(hit.target==='move-selection'){
     setSelectedMark(-1);
     drag.current={mode:'move-selection',start:p,original:selection};
     setSelecting(true);
     setCanvasCursor('grabbing');
    }else{
     setSelectedMark(-1);
     drag.current={mode:'new-selection',start:p,end:p};
     setSelecting(true);
     setCanvasCursor('crosshair');
    }
    return;
   }
   if(!selection||p.x<selection.x||p.y<selection.y||p.x>selection.x+selection.width||p.y>selection.y+selection.height)return;
   setSelectedMark(-1);
   if(kind==='text'){
    const hit=hitTestCaptureTextMark(nextHistory.marks,p,-1,measureText,doc.width);
    if(hit>=0)openTextEdit(p,hit,nextHistory);
    else if(!hadText)openTextEdit(p,-1,nextHistory);
    return;
   }
   e.currentTarget.setPointerCapture(e.pointerId);
   const start=clampToSelection(p,selection);
   drag.current={mode:'draw',mark:kind==='brush'?{kind:'brush',start,end:start,points:[start],ink,width}:{kind,start,end:start,ink,width}};
   if(kind==='brush')render();
  }} onPointerMove={e=>{
   const p=point(e);setPointer(p);
   if(!drag.current){
    if(kind==='text'){
     setCanvasCursor(selection&&p.x>=selection.x&&p.y>=selection.y&&p.x<=selection.x+selection.width&&p.y<=selection.y+selection.height?'text':'default');
    }else if(kind!=='select'){
     setCanvasCursor('crosshair');
    }else if(!confirmed||!selection){
     setCanvasCursor('crosshair');
    }else{
     const hit=resolveCapturePointerHit(selection,history.marks,p,{measure:measureText,canvasWidth:doc.width,scale:canvasScale()});
     setCanvasCursor(hit.target==='resize'?captureResizeCursor(hit.edges):hit.target==='mark'||hit.target==='move-selection'?'move':'crosshair');
    }
    return;
   }
   const active=drag.current;
   if(active.mode==='new-selection'){
    active.end=p;
    const r=dragRect(active.start,active.end);
    if(r){setSelection(r);setHistory(emptyHistory());}
   }else if(active.mode==='move-selection'){
    setSelection(moveCaptureSelection(active.original,p.x-active.start.x,p.y-active.start.y,doc.width,doc.height));
   }else if(active.mode==='resize-selection'){
    setSelection(resizeCaptureSelection(active.original,active.edges,p,doc.width,doc.height));
   }else if(active.mode==='move-mark'){
    const nextMark=translateCaptureMark(active.original,p.x-active.start.x,p.y-active.start.y,selection,measureText,doc.width);
    active.preview=nextMark;
    active.moved=active.moved||nextMark.start.x!==active.original.start.x||nextMark.start.y!==active.original.start.y;
    render();
   }else if(active.mode==='draw'){
    const clamped=selection?clampToSelection(p,selection):p;
    if(active.mark.kind==='brush')active.mark=appendCaptureBrushPoint(active.mark,clamped);
    else active.mark={...active.mark,end:clamped};
    render();
   }
  }} onPointerLeave={()=>setPointer(null)} onPointerUp={e=>{
   if(!drag.current)return;const active=drag.current;const p=point(e);drag.current=null;
   if(active.mode==='new-selection'){
    const r=dragRect(active.start,p);if(r)select(r);
    setConfirmed(true);setSelecting(false);
   }else if(active.mode==='move-selection'||active.mode==='resize-selection'){
    setConfirmed(true);setSelecting(false);
   }else if(active.mode==='move-mark'){
    if(active.moved){
     setHistory(h=>replaceCaptureMark(h,active.index,active.preview));
    }
    setCanvasCursor('move');
    render();
   }else if(active.mode==='draw'){
    const clamped=selection?clampToSelection(p,selection):p;
    const finalMark=active.mark.kind==='brush'?appendCaptureBrushPoint(active.mark,clamped,0.5):{...active.mark,end:clamped};
    setHistory(h=>addCaptureMark(h,finalMark));
   }
  }} onPointerCancel={()=>{drag.current=null;setSelecting(false);render();}}/>{activeText&&textEditorBox&&<textarea ref={textArea} data-capture-text="true" className="capture-text-editor" aria-label={t('native.capture.tool.text')} value={activeText.value} maxLength={400} style={textEditorBox.style}
   onCompositionStart={()=>{composingRef.current=true;}}
   onCompositionEnd={()=>{composingRef.current=false;}}
   onChange={e=>setActiveText(current=>current?{...current,value:e.target.value}:current)}
   onKeyDown={e=>{
    const isComposing=composingRef.current||e.nativeEvent.isComposing||e.keyCode===229;
    if(isComposing)return;
    if(e.key==='Escape'){e.preventDefault();e.stopPropagation();cancelActiveText();return;}
    if(e.key==='Enter'&&e.ctrlKey){e.preventDefault();e.stopPropagation();commitActiveText();}
   }}/>}{pointer&&kind==='select'&&(!selection||selecting)&&!locked&&<canvas className="capture-magnifier" ref={magnifier} aria-hidden="true"/>}</div>
  {!showToolbar&&<p className="capture-selection-hint" role="status">{error||selectionHint}</p>}
 </main>;
}
