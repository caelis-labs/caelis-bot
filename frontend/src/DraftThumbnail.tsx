import { SettingsDialog } from './settings/runtime/SettingsDialog';
import { PaperclipIcon } from '@phosphor-icons/react/dist/csr/Paperclip';
import {useState,useEffect} from 'react';
import {useI18n} from './i18n';
import {desktop,type DraftFile} from './desktop';

export function hasClipboardAttachments(data:DataTransfer){
 return data.files.length>0||Array.from(data.types).some(type=>type==='Files'||type==='text/uri-list'||type==='public.file-url'||type.startsWith('image/'));
}

export function DraftThumbnail({file,returnFocus}:{file:DraftFile;returnFocus:HTMLElement|null}) {
 const {t}=useI18n();
 const [url,setURL]=useState(''),[open,setOpen]=useState(false),[full,setFull]=useState(''),[failed,setFailed]=useState(false),[actualSize,setActualSize]=useState(false);
 useEffect(()=>{const close=()=>setOpen(false);window.addEventListener('history-close',close);return()=>window.removeEventListener('history-close',close);},[]);
 useEffect(()=>{
  let active=true;setURL('');
  if(!file.image||file.unavailable)return;
  void desktop<string>('DraftImage',file.id).then(value=>{if(active&&/^data:image\/(png|jpeg|webp);base64,/.test(value))setURL(value)}).catch(()=>{});
  return()=>{active=false};
 },[file.id,file.image,file.unavailable]);
 useEffect(()=>{
  let current=true;setFull('');setFailed(false);setActualSize(false);
  if(open)void desktop<string>('DraftImagePreview',file.id).then(value=>{
   if(!current)return;
   if(/^data:image\/(png|jpeg|gif|webp);base64,/.test(value))setFull(value);else setFailed(true);
  }).catch(()=>{if(current)setFailed(true)});
  return()=>{current=false};
 },[open,file.id]);
 const copy=<>{url?<img className="draft-thumbnail" src={url} alt=""/>:<PaperclipIcon className="attachment-fallback-icon" size={16} aria-hidden="true"/>}<span className="attachment-details"><strong>{file.name}</strong><small>{file.unavailable?t('chat.mediaUnavailable'):file.type}</small></span></>;
 return <>{url?<button className="attachment-open" type="button" aria-label={t('chat.mediaOpen',{name:file.name})} onClick={()=>setOpen(true)}>{copy}</button>:<span className="attachment-open">{copy}</span>}
  {open&&<SettingsDialog portalTarget={document.body} returnFocus={returnFocus} title={file.name} className="draft-image-viewer" onClose={()=>setOpen(false)}><div className="draft-image-toolbar">{full&&!failed&&<button type="button" aria-pressed={actualSize} onClick={()=>setActualSize(value=>!value)}>{t(actualSize?'chat.imageFit':'chat.imageActualSize')}</button>}</div>{full&&!failed?<div className={`draft-image-canvas${actualSize?' actual-size':''}`}><img src={full} alt={file.name} onError={()=>setFailed(true)}/></div>:<p role="status">{t(failed?'chat.mediaUnavailable':'common.loading')}</p>}</SettingsDialog>}
 </>;
}
