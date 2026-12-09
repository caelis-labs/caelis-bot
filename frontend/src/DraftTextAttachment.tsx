import {useEffect,useRef,useState} from 'react';
import {desktop} from './desktop';
import {AttachmentPreview} from './AttachmentPreview';
import {CopyText} from './MessageContent';
import {useI18n} from './i18n';
import {SettingsDialog} from './settings/runtime/SettingsDialog';
import {attachmentExcerpt,pastedTextFilename} from './text-attachment';

type TextPreview={text:string;truncated:boolean};

export function DraftTextAttachment({id,text,original,report}:{id?:string;text?:string;original?:string;report:(message:string)=>void}){
 const {t}=useI18n();
 const trigger=useRef<HTMLButtonElement>(null);
 const [open,setOpen]=useState(false),[failed,setFailed]=useState(false),[preview,setPreview]=useState<TextPreview>();
 useEffect(()=>{
  const close=()=>setOpen(false);
  window.addEventListener('history-close',close);
  return()=>window.removeEventListener('history-close',close);
 },[]);
 useEffect(()=>{
  if(!open||!id)return;
  let active=true;
  void desktop<TextPreview>('DraftTextPreview',id).then(value=>{if(active)setPreview(value);},()=>{if(active)setFailed(true);});
  return()=>{active=false;};
 },[id,open]);
 const content=original??preview?.text;
 return <>
  <button type="button" className="attachment-open draft-text-open" ref={trigger} aria-label={t('chat.previewPastedText')} onClick={()=>{setFailed(false);setOpen(true);}}>
   <AttachmentPreview name={pastedTextFilename} summary={attachmentExcerpt(text??'')}/>
  </button>
  {open&&<SettingsDialog portalTarget={document.body} returnFocus={trigger.current} title={t('chat.pastedText')} className="pasted-text-dialog" onClose={()=>setOpen(false)}>
   {content!==undefined?<><CopyText text={content} report={report}/><pre tabIndex={0}>{content}</pre>{preview?.truncated&&<small>{t('chat.pastedTextPreviewTruncated')}</small>}</>:<p role="status">{t(failed?'chat.artifactUnavailable':'common.loading')}</p>}
  </SettingsDialog>}
 </>;
}
