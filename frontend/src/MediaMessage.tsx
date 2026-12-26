import {createContext,useContext,useEffect,useRef,useState,type CSSProperties} from 'react';
import {createPortal} from 'react-dom';
import {backend,desktop} from './desktop';
import type {DesktopMethod,MediaImage,MediaPresentation} from './backend/contract';
import {useI18n} from './i18n';
import {XIcon} from './SettingsIcons';
import {AttachmentPreview} from './AttachmentPreview';
import {ChatActionMenu,useChatMenu} from './ChatActionMenu';
import {cleanMediaLabel,isLocalChatFile} from './message-url';
import {isWebSurface} from './transport';

export const ChatImageQuote=createContext<((id:string)=>void)|null>(null);

type ImageSource='media'|'screen';
const imageURL=(source:ImageSource,id:string,thumbnail:boolean)=>{
 if(source==='screen')return backend<string>('ScreenImage',id,thumbnail);
 return isLocalChatFile(id)?desktop<string>('LocalChatImage',id,thumbnail):backend<string>('MediaImage',id,thumbnail);
};
const imageFormat=(data:string)=>/^data:image\/(png|jpeg|gif|webp);base64,/.exec(data)?.[1];

export function useImageURL(source:ImageSource,id:string,thumbnail:boolean,enabled:boolean){
 const [state,setState]=useState<{url:string;failed:boolean}>({url:'',failed:false});
 useEffect(()=>{
  let active=true;
  setState({url:'',failed:!enabled});
  if(enabled)void imageURL(source,id,thumbnail).then(data=>{
   if(active)setState(imageFormat(data)?{url:data,failed:false}:{url:'',failed:true});
  }).catch(()=>{if(active)setState({url:'',failed:true});});
  return()=>{active=false;};
 },[source,id,thumbnail,enabled]);
 return {...state,fail:()=>setState({url:'',failed:true})};
}

function canCopyInBrowser(){
 return typeof navigator!=='undefined'&&globalThis.isSecureContext&&
  typeof navigator.clipboard?.write==='function'&&typeof ClipboardItem==='function'&&
  (ClipboardItem.supports?.('image/png')??true);
}
async function pngBlob(data:string){
 if(!imageFormat(data))throw new Error('image unavailable');
 const blob=await (await fetch(data)).blob();
 if(blob.type==='image/png')return blob;
 const image=new Image();
 image.src=data;
 await image.decode();
 const canvas=document.createElement('canvas');
 canvas.width=image.naturalWidth;canvas.height=image.naturalHeight;
 const context=canvas.getContext('2d');
 if(!context)throw new Error('image unavailable');
 context.drawImage(image,0,0);
 return new Promise<Blob>((resolve,reject)=>canvas.toBlob(result=>{
  if(result)resolve(result);else reject(new Error('image unavailable'));
 },'image/png'));
}

export function MessageImage({value,label=value.name,caption,inline=false,attachment=false,source='media',report}:{
 value:MediaImage;label?:string;caption?:string;inline?:boolean;attachment?:boolean;source?:ImageSource;report?:(message:string)=>void;
}){
 const {t}=useI18n();
 const quote=useContext(ChatImageQuote);
 const safeLabel=cleanMediaLabel(label,value.name)||t('chat.imageOpen');
 const trigger=useRef<HTMLButtonElement>(null),dialog=useRef<HTMLDialogElement>(null);
 const [open,setOpen]=useState(false),[openFeedback,setOpenFeedback]=useState(false),[actionError,setActionError]=useState('');
 const {anchor:menu,close:closeMenu,trigger:menuTrigger}=useChatMenu();
 const available=!!value.id&&!value.unavailable;
 const thumbnail=useImageURL(source,value.id,true,available);
 const full=useImageURL(source,value.id,false,open&&available);
 const dismiss=()=>{
  dialog.current?.close();
  setOpen(false);closeMenu();setActionError('');
  trigger.current?.focus({preventScroll:true});
 };
 useEffect(()=>{
  if(open&&!dialog.current?.open)dialog.current?.showModal();
 },[open]);
 useEffect(()=>{
  const close=()=>{setOpen(false);closeMenu();setActionError('');};
  window.addEventListener('history-close',close);
  return()=>window.removeEventListener('history-close',close);
 },[closeMenu]);

 const web=isWebSurface();
 // Windows uses its native clipboard for PNG, JPEG and GIF. WebP is
 // decoded by the WebView, which can write a PNG when its clipboard API is available.
 const windowsWebP=!web&&typeof navigator!=='undefined'&&navigator.platform.startsWith('Win')&&
  (full.url||thumbnail.url).startsWith('data:image/webp;');
 const useBrowserClipboard=web||windowsWebP;
 const copyable=!!(thumbnail.url||full.url)&&(!useBrowserClipboard||canCopyInBrowser());
 const preview=full.url||thumbnail.url;
 const quotable=!!quote&&available;
 const reportFailure=(message:string)=>{if(open)setActionError(message);else report?.(message);};
 const copy=async()=>{
  try{
   if(useBrowserClipboard){
    // Start the clipboard write during the gesture, including in WebKit.
    const png=(full.url?Promise.resolve(full.url):imageURL(source,value.id,false)).then(pngBlob);
    await navigator.clipboard.write([new ClipboardItem({'image/png':png})]);
   }else{
    await desktop(source==='screen'?'CopyScreenImage':'CopyChatImage',value.id);
   }
  }catch{reportFailure(t('chat.screenCopyFailed'));}
 };
 const fileAction=(method:DesktopMethod)=>void desktop(method,value.id).catch(()=>reportFailure(t('chat.artifactUnavailable')));
 const save=async()=>{
  if(!web)return fileAction(source==='screen'?'SaveScreenImageAs':'SaveChatImageAs');
  try{
   // Use the full retained image and its actual type, not the thumbnail or a URL from Markdown.
   const data=full.url||await imageURL(source,value.id,false);
   const format=imageFormat(data);
   if(!format)throw new Error('image unavailable');
   const link=document.createElement('a');
   link.href=data;
   const stem=cleanMediaLabel(value.name).replace(/\.[^.]+$/,'').replace(/[\\/:*?"<>|]/g,'_');
   link.download=(stem||'image')+'.'+format;
   link.click();
  }catch{reportFailure(t('chat.artifactUnavailable'));}
 };
 const actions=[
  ...(copyable?[{label:t('chat.copyImage'),run:copy}]:[]),
  ...(preview&&!web?[
   {label:t(navigator.platform.startsWith('Mac')?'chat.revealInFinder':'chat.revealFile'),run:()=>fileAction(source==='screen'?'RevealScreenImage':'RevealChatImage')},
   {label:t('chat.copyArtifactPath'),run:()=>fileAction(source==='screen'?'CopyScreenImagePath':'CopyChatImagePath')},
  ]:[]),
  ...(preview?[{label:t('chat.saveArtifactAs'),run:save}]:[]),
  ...(quotable&&!open?[{label:t('chat.quoteMessage'),run:()=>quote(source==='screen'?'screen:'+value.id:value.id)}]:[]),
 ];
 const menuProps=actions.length?menuTrigger:undefined;
 const openImage=()=>{
  if(available){setOpen(true);return;}
  setOpenFeedback(true);report?.(t('chat.mediaUnavailable'));
 };
 const aspectStyle:CSSProperties|undefined=value.width>0&&value.height>0?{aspectRatio:`${value.width} / ${value.height}`}:undefined;
 const fallback=t('chat.mediaUnavailable');
 return <>
  {thumbnail.failed?<span className={`media-fallback${inline?' media-inline-fallback':''}`}>
   <button ref={trigger} type="button" className={attachment?'sent-file':'media-fallback-label'} onClick={event=>{event.stopPropagation();openImage();}} {...menuProps}
    aria-label={safeLabel}>{attachment?<AttachmentPreview name={safeLabel} image/>:caption||fallback}</button>
   {openFeedback&&<small className="media-fallback-feedback" role="status">{fallback}</small>}
  </span>:<span className={`media-image${source==='screen'?' screen-chat-image':''}${inline?' media-inline-image':''}`}>
   {thumbnail.url?<button ref={trigger} className="media-thumbnail" type="button" onClick={event=>{event.stopPropagation();openImage();}}
    {...menuProps} aria-label={t('chat.mediaOpen',{name:safeLabel})}>
    <img src={thumbnail.url} alt={safeLabel} onError={thumbnail.fail}/>
   </button>:<span className="media-thumbnail media-thumbnail-loading" aria-busy="true" aria-label={safeLabel} style={aspectStyle}/>}
   {caption&&<span className="media-image-caption">{caption}</span>}
  </span>}
  {!open&&menu&&actions.length>0&&<ChatActionMenu anchor={menu} label={t('chat.imageActions')} actions={actions} close={closeMenu}/>}
  {open&&createPortal(<dialog className="screen-viewer chat-image-viewer" ref={dialog} aria-label={safeLabel}
   onCancel={event=>{event.preventDefault();dismiss();}} onContextMenu={event=>event.stopPropagation()}
   onKeyDown={event=>{if(event.key==='Escape'||(event.metaKey&&event.key==='w')){event.preventDefault();event.stopPropagation();dismiss();}}}
   onClick={event=>{event.stopPropagation();if(event.target===event.currentTarget)dismiss();}}>
   <button type="button" className="chat-image-close" onClick={dismiss} aria-label={t('common.close')}><XIcon size={17} aria-hidden="true"/></button>
   {full.failed&&!preview?<p role="status">{fallback}</p>:preview?<img className="screen-full-image" tabIndex={0} src={preview} alt={safeLabel}
    onError={full.fail} {...menuProps}/>:<span className="media-viewer-loading" aria-busy="true"/>}
   {caption&&<p className="media-image-caption">{caption}</p>}
   {actionError&&<p role="status">{actionError}</p>}
   {menu&&dialog.current&&actions.length>0&&<ChatActionMenu anchor={menu} label={t('chat.imageActions')} actions={actions} close={closeMenu} container={dialog.current}/>}
  </dialog>,document.body)}
 </>;
}

export function MediaMessage({value,note,report}:{value:MediaPresentation;note:string;report?:(message:string)=>void}){
 return <div className="media-message">
  {note&&<p className="media-caption">{note}</p>}
  <div className="media-grid">{value.images.map(image=><MessageImage key={image.id} value={image} report={report}/>)}</div>
 </div>;
}
