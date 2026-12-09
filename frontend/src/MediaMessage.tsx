import {useEffect,useRef,useState,type CSSProperties} from 'react';
import {createPortal} from 'react-dom';
import {backend,desktop} from './desktop';
import type {MediaImage,MediaPresentation} from './backend/contract';
import {useI18n} from './i18n';
import {cleanMediaLabel,isLocalChatFile} from './message-url';
import { XIcon } from './SettingsIcons';
import { AttachmentPreview } from './AttachmentPreview';

const imageURL=(id:string,thumbnail:boolean)=>isLocalChatFile(id)?desktop<string>('LocalChatImage',id,thumbnail):backend<string>('MediaImage',id,thumbnail);

export function MessageImage({value,label=value.name,inline=false,hideName=false,report}:{value:MediaImage;label?:string;inline?:boolean;hideName?:boolean;report?:(message:string)=>void}) {
 const {t}=useI18n();
 const safeLabel=cleanMediaLabel(label,cleanMediaLabel(value.name,t('chat.imageOpen')))||t('chat.imageOpen');
 const [url,setURL]=useState('');
 const [status,setStatus]=useState<'loading'|'ready'|'failed'>(value.unavailable?'failed':'loading');
 const [open,setOpen]=useState(false);
 const [full,setFull]=useState('');
 const [fullFailed,setFullFailed]=useState(false);
 const [openFeedback,setOpenFeedback]=useState(false);
 const dialog=useRef<HTMLDialogElement>(null),trigger=useRef<HTMLButtonElement>(null);
 const dismiss=()=>{setOpen(false);queueMicrotask(()=>trigger.current?.focus({preventScroll:true}));};
 useEffect(()=>{const close=()=>setOpen(false);window.addEventListener('history-close',close);return()=>window.removeEventListener('history-close',close);},[]);
 useEffect(()=>{
  let active=true;setURL('');setOpenFeedback(false);
  if(value.unavailable||!value.id){setStatus('failed');return()=>{active=false};}
  setStatus('loading');
  void imageURL(value.id,true).then(data=>{
   if(!active)return;
   if(/^data:image\/(png|jpeg|gif|webp);base64,/.test(data)){setURL(data);setStatus('ready');}
   else setStatus('failed');
  }).catch(()=>{if(active)setStatus('failed');});
  return()=>{active=false};
 },[value.id,value.unavailable]);
 useEffect(()=>{
  let active=true;setFull('');setFullFailed(false);
  if(open&&value.id&&!value.unavailable)void imageURL(value.id,false).then(data=>{
   if(!active)return;
   if(/^data:image\/(png|jpeg|gif|webp);base64,/.test(data))setFull(data);else setFullFailed(true);
  }).catch(()=>{if(active)setFullFailed(true);});
  else if(open)setFullFailed(true);
  return()=>{active=false};
 },[open,value.id,value.unavailable]);
 useEffect(()=>{if(open){if(!dialog.current?.open)dialog.current?.showModal()}else if(dialog.current?.open)dialog.current.close()},[open]);
 const openFailedMedia=()=>{
  if(value.id&&!value.unavailable){setOpen(true);return;}
  setOpenFeedback(true);
  report?.(t('chat.mediaUnavailable'));
 };
 if(status==='failed'){
  return <span className={`media-fallback${inline?' media-inline-fallback':''}`}>
   <button ref={trigger} type="button" className={hideName?"sent-file":"media-fallback-label"} onClick={openFailedMedia} aria-label={safeLabel} title={hideName?undefined:safeLabel}>{hideName?<AttachmentPreview name={safeLabel} image/>:safeLabel}</button>
   {openFeedback&&<small className="media-fallback-feedback" role="status">{t('chat.mediaUnavailable')}</small>}
   {open&&createPortal(<dialog className="screen-viewer" ref={dialog} aria-label={safeLabel} onCancel={e=>{e.preventDefault();dismiss();}}
    onKeyDown={e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();dismiss();}}}
    onClick={e=>{if(e.target===e.currentTarget)dismiss();}}>
    <div className="screen-viewer-toolbar"><span>{hideName?t('chat.imageOpen'):safeLabel}</span><button type="button" onClick={dismiss} aria-label={t('common.close')}><XIcon size={17} aria-hidden="true"/></button></div>
    {full&&!fullFailed?<img className="screen-full-image" src={full} alt={safeLabel} onError={()=>setFullFailed(true)}/>:fullFailed?<p role="status">{t('chat.mediaUnavailable')}</p>:<span className="media-viewer-loading" aria-busy="true"/>}
   </dialog>,document.body)}
  </span>;
 }
 const aspectStyle:CSSProperties|undefined=value.width>0&&value.height>0?{aspectRatio:`${value.width} / ${value.height}`}:undefined;
 return <span className={`media-image${inline?' media-inline-image':''}`}>
  {status==='ready'&&url?<button ref={trigger} className="media-thumbnail" type="button" onClick={()=>setOpen(true)} aria-label={t('chat.mediaOpen',{name:safeLabel})}>
   <img src={url} alt={hideName?'':safeLabel} onError={()=>setStatus('failed')}/>
  </button>:<span className="media-thumbnail media-thumbnail-loading" aria-busy="true" aria-label={safeLabel} style={aspectStyle}/>}
  {!hideName&&<span className="media-name" title={safeLabel}>{safeLabel}</span>}
  {open&&createPortal(<dialog className="screen-viewer" ref={dialog} aria-label={safeLabel} onCancel={e=>{e.preventDefault();dismiss();}}
   onKeyDown={e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();dismiss();}}}
   onClick={e=>{if(e.target===e.currentTarget)dismiss();}}>
   <div className="screen-viewer-toolbar"><span>{hideName?t('chat.imageOpen'):safeLabel}</span><button type="button" onClick={dismiss} aria-label={t('common.close')}><XIcon size={17} aria-hidden="true"/></button></div>
   {full&&!fullFailed?<img className="screen-full-image" src={full} alt={safeLabel} onError={()=>setFullFailed(true)}/>:fullFailed?<p role="status">{t('chat.mediaUnavailable')}</p>:<img className="screen-full-image" src={url} alt={safeLabel}/>}
  </dialog>,document.body)}
 </span>;
}
export function MediaMessage({value,note,report}:{value:MediaPresentation;note:string;report?:(message:string)=>void}) {
 return <div className="media-message">
  {note&&<p className="media-caption">{note}</p>}
  <div className="media-grid">{value.images.map(image=><MessageImage key={image.id} value={image} report={report}/>)}</div>
 </div>;
}
