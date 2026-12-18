import {isWebSurface} from './transport';
import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { ChatActionMenu, useChatMenu } from './ChatActionMenu';
import {canPreview,canOpenExternally,documentAction} from './document-format';
import { isLocalChatFile } from './message-url';
import { backend, desktop } from './desktop';
import type { Artifact,TaskFileCopy } from './backend/contract';
import { useI18n } from './i18n';
import { XIcon } from './SettingsIcons';
import {AttachmentPreview,textFile} from './AttachmentPreview';
import {attachmentExcerpt} from './text-attachment';
const fileLabel = (value: string) => {
 const name = value.replaceAll('\\','/').split('/').at(-1) || 'artifact';
 return name.length > 255 || /[\u0000-\u001f\u007f]/.test(name) ? 'artifact' : name;
};

// Callers may pass their shared reporter. File operations always give feedback here.
export function ArtifactLink({ file, attachment = false, label }: { file: Artifact; report?: (message: string) => void; attachment?: boolean; label?: ReactNode }) {
 const { t } = useI18n();
 const trigger = useRef<HTMLButtonElement>(null);
 const {anchor,trigger:menuTrigger,close}=useChatMenu();
 const web=isWebSurface();
 const local=isLocalChatFile(file.id);
 const available=!!file.id&&!(web&&local);
 const [copyInfo,setCopyInfo]=useState<TaskFileCopy|null>(null),[fetching,setFetching]=useState(false);
 const name = fileLabel(file.name);
 const inline = label !== undefined;
 const isText = !local && textFile(name);
 const readable=canPreview(name)&&!(local&&/\.a2ui$/i.test(name));
 const external=canOpenExternally(name);
 const [excerpt,setExcerpt]=useState('');
 useEffect(()=>{
  if(!attachment||!isText||!file.id||!trigger.current)return;
  let active=true;
  const observer=new IntersectionObserver(entries=>{
   if(!entries.some(entry=>entry.isIntersecting))return;
   observer.disconnect();
   void desktop<string>('ArtifactExcerpt',file.id).then(value=>{if(active)setExcerpt(attachmentExcerpt(value));}).catch(()=>{});
  });
  observer.observe(trigger.current);
  return()=>{active=false;observer.disconnect();};
 },[attachment,file.id,isText]);
 const attachmentLabel=<AttachmentPreview name={name} summary={excerpt}/>;
 const feedbackId=useId();
 const attempt=useRef(0);
 const [failure,setFailure]=useState<'chat.artifactUnavailable'|'chat.browserOpenFailed'>();
 // Only the latest action on this link can change its feedback.
 const run=async(operation:Promise<unknown>,browser=false)=>{
  const current=++attempt.current;
  try{await operation;if(current===attempt.current)setFailure(undefined);}
  catch{if(current===attempt.current)setFailure(browser?'chat.browserOpenFailed':'chat.artifactUnavailable');}
 };
 const dismiss=()=>{
  attempt.current++;
  setFailure(undefined);
  trigger.current?.focus({preventScroll:true});
 };
 const action = (method:string,...args:unknown[]) => {
  if(file.id.startsWith('task-file:'))void backend<TaskFileCopy>('WorkerFileCopy',file.id,false).then(setCopyInfo).catch(()=>{});
  void run(desktop(method,file.id,...args),method==='OpenHTMLDocument');
 };
 const refresh=async()=>{
  if(fetching)return;setFetching(true);
  await run(backend<TaskFileCopy>('WorkerFileCopy',file.id,true).then(setCopyInfo));
  setFetching(false);
 };
 const open=()=>action(local?'OpenLocalChatFile':'OpenArtifact');
 const view=()=>action(documentAction(name,web),...(web?[name]:[]));
 const save=()=>local?action('SaveLocalChatFileAs'):action('SaveArtifactAs',name);
 const reveal=()=>local?action('RevealLocalChatFile'):void run(backend('RevealArtifact',file.id));
 if(!available){
  if(inline)return <span className="message-link-unavailable">{label} <small>({t('chat.artifactUnavailable')})</small></span>;
  if(attachment)return <span className="sent-file" role="img" aria-label={name}>{attachmentLabel}</span>;
  return <span>{name}</span>;
 }
 return <span className={inline?'artifact-inline':'artifact-item'}>
  <button ref={trigger} type="button" role={inline?'link':undefined} className={inline?'message-link':attachment?'sent-file':'artifact-link'}
   aria-describedby={failure?feedbackId:undefined}
   title={inline?name:undefined} aria-label={attachment?name:undefined} aria-description={attachment&&excerpt?excerpt:undefined}
   onClick={readable?view:external&&!web?open:save} {...menuTrigger}>
   {inline?label:attachment?attachmentLabel:<><span aria-hidden="true">↗</span>{name}</>}
  </button>
  {failure?<span className="artifact-feedback">
   <small id={feedbackId} role="status">{t(failure)}</small>
   <button type="button" className="text-action" aria-label={t('common.close')} onClick={dismiss}><XIcon size={14} aria-hidden="true"/></button>
  </span>:copyInfo&&<small className="settings-note" role="status">{t(copyInfo.cached?'chat.workerFileCached':'chat.workerFileFetched',{time:new Date(copyInfo.fetchedAt).toLocaleString()})}</small>}
  {anchor&&<ChatActionMenu anchor={anchor} label={t('chat.moreArtifactActions')} close={close} actions={[
   ...(!web&&external?[{label:t('chat.openArtifact'),run:open}]:[]),
   ...(!web?[{label:t(navigator.platform.startsWith('Mac')?'chat.revealInFinder':'chat.revealFile'),run:reveal},
    {label:t('chat.copyArtifactPath'),run:()=>action(local?'CopyLocalChatFilePath':'CopyArtifactPath')}]:[]),
   {label:t('chat.saveArtifactAs'),run:save},
   ...(isText?[{label:t('chat.copyArtifactContent'),run:()=>action('CopyArtifactContent')}]:[]),
   ...(file.id.startsWith('task-file:')&&!fetching?[{label:t('chat.workerFileRefresh'),run:refresh}]:[]),
  ]}/>}
 </span>;
}
