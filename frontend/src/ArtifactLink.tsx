import {isWebSurface} from './transport';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { ChatActionMenu, useChatMenu } from './ChatActionMenu';
import { isLocalChatFile } from './message-url';
import { backend, desktop } from './desktop';
import type { Artifact,TaskFileCopy } from './backend/contract';
import { useI18n } from './i18n';
import {AttachmentPreview,textFile} from './AttachmentPreview';
import {attachmentExcerpt} from './text-attachment';
const fileLabel = (value: string) => {
 const name = value.replaceAll('\\','/').split('/').at(-1) || 'artifact';
 return name.length > 255 || /[\u0000-\u001f\u007f]/.test(name) ? 'artifact' : name;
};

export function ArtifactLink({ file, report, attachment = false, label }: { file: Artifact; report: (message: string) => void; attachment?: boolean; label?: ReactNode }) {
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
 const failure = () => report(t('chat.artifactUnavailable'));
 const action = (method:string,...args:unknown[]) => {
  if(file.id.startsWith('task-file:'))void backend<TaskFileCopy>('WorkerFileCopy',file.id,false).then(setCopyInfo).catch(()=>{});
  void desktop(method,file.id,...args).catch(failure);
 };
 const refresh=async()=>{
  if(fetching)return;setFetching(true);
  try{setCopyInfo(await backend<TaskFileCopy>('WorkerFileCopy',file.id,true));}catch{failure();}finally{setFetching(false);}
 };
 const open=()=>action(local?'OpenLocalChatFile':'OpenArtifact');
 const preview=()=>action('ShowArtifactPreview',...(web?[name]:[]));
 const save=()=>local?action('SaveLocalChatFileAs'):action('SaveArtifactAs',name);
 const reveal=()=>local?action('RevealLocalChatFile'):void backend('RevealArtifact',file.id).catch(failure);
 if(!available){
  if(inline)return <span className="message-link-unavailable">{label} <small>({t('chat.artifactUnavailable')})</small></span>;
  if(attachment)return <span className="sent-file" role="img" aria-label={name}>{attachmentLabel}</span>;
  return <span>{name}</span>;
 }
 return <>
  <button ref={trigger} type="button" role={inline?'link':undefined} className={inline?'message-link':attachment?'sent-file':'artifact-link'}
   title={inline?name:undefined} aria-label={attachment?name:undefined} aria-description={attachment&&excerpt?excerpt:undefined}
   onClick={isText?preview:open} {...menuTrigger}>
   {inline?label:attachment?attachmentLabel:<><span aria-hidden="true">↗</span>{name}</>}
  </button>
  {copyInfo&&<small className="settings-note" role="status">{t(copyInfo.cached?'chat.workerFileCached':'chat.workerFileFetched',{time:new Date(copyInfo.fetchedAt).toLocaleString()})}</small>}
  {anchor&&<ChatActionMenu anchor={anchor} label={t('chat.moreArtifactActions')} close={close} actions={[
   {label:t('chat.openArtifact'),run:open},
   ...(!web?[{label:t(navigator.platform.startsWith('Mac')?'chat.revealInFinder':'chat.revealFile'),run:reveal},
    {label:t('chat.copyArtifactPath'),run:()=>action(local?'CopyLocalChatFilePath':'CopyArtifactPath')}]:[]),
   {label:t('chat.saveArtifactAs'),run:save},
   ...(isText?[{label:t('chat.copyArtifactContent'),run:()=>action('CopyArtifactContent')}]:[]),
   ...(file.id.startsWith('task-file:')&&!fetching?[{label:t('chat.workerFileRefresh'),run:refresh}]:[]),
  ]}/>}
 </>;
}
