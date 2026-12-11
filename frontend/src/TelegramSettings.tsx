import {useEffect,useRef,useState} from 'react';
import {flushSync} from 'react-dom';
import {ArrowUpRightIcon} from '@phosphor-icons/react/dist/csr/ArrowUpRight';
import {ClipboardTextIcon} from '@phosphor-icons/react/dist/csr/ClipboardText';
import {QuestionIcon} from '@phosphor-icons/react/dist/csr/Question';
import {desktop} from './desktop';
import {isWebSurface} from './transport';
import {useI18n} from './i18n';
import type {MessageKey} from './i18n/catalogs';
import {telegramPhase,telegramURL,type TelegramStatus} from './telegram-state';

function TelegramLink({url,pairing=false,busy,label,nativeOpen}:{url:string;pairing?:boolean;busy:boolean;label:string;nativeOpen:()=>void}){
 const {t}=useI18n(),[copy,setCopy]=useState<{url:string;failed:boolean}|null>(null);
 const copied=copy?.url===url&&!copy.failed,failed=copy?.url===url&&copy.failed;
 const copyLink=async()=>{try{await desktop('CopyText',url);setCopy({url,failed:false});}catch{setCopy({url,failed:true});}};
 return <>
  <div className="telegram-link-actions">
   {isWebSurface()?(url&&!busy?<a className="telegram-open primary" href={url} target="_blank" rel="noopener noreferrer">{label}</a>:<button type="button" className="primary" disabled>{label}</button>):<button type="button" className="primary" disabled={busy} onClick={nativeOpen}>{label}</button>}
   {pairing&&url&&<button type="button" disabled={busy} onClick={()=>void copyLink()}>{t('settings.telegramCopyPairLink')}</button>}
  </div>
  {pairing&&<p className="settings-description">{t('settings.telegramPairLinkHelp')}</p>}
  {copied&&<p role="status">{t('chat.copied')}</p>}
  {failed&&<label className="telegram-copy-fallback">{t('settings.telegramPairLink')}<input aria-label={t('settings.telegramPairLink')} readOnly value={url} autoFocus onFocus={event=>event.currentTarget.select()}/><span role="status">{t('settings.telegramCopyManually')}</span></label>}
  {isWebSurface()&&!url&&<p role="alert">{t('settings.telegramIssue_open_failed')}</p>}
 </>;
}

const issues=new Set(['invalid_token','network','occupied','webhook','credential','storage','blocked','unavailable','setup_failed','open_failed','pairing_failed','pairing_expired','channel_pairing_changed','delivery_uncertain','file_delivery_uncertain','file_unavailable','rate_limited','telegram_error','sync_busy','approval_unavailable']);
function issueKey(issue:string):MessageKey {return `settings.telegramIssue_${issues.has(issue)?issue:'setup_failed'}` as MessageKey;}

export function TelegramSettings({active=true}:{active?:boolean}={}){
 const {t}=useI18n();
 const [status,setStatus]=useState<TelegramStatus|null>(null),[token,setToken]=useState(''),[pending,setPending]=useState<'token'|'manage'|null>(null),[error,setError]=useState('');
 const [forgetTarget,setForgetTarget]=useState(''),[manualPaste,setManualPaste]=useState(false);
 const alive=useRef(false),revision=useRef(0),acting=useRef(false),tokenInput=useRef<HTMLInputElement|null>(null);
 const pasteRevision=useRef(0),busy=pending!==null;
 const confirmForget=!!forgetTarget&&status?.removalTarget===forgetTarget;
 const clearToken=()=>{pasteRevision.current++;if(tokenInput.current)tokenInput.current.value='';setToken('');setManualPaste(false)};
 useEffect(()=>{setForgetTarget(target=>target===status?.removalTarget?target:'')},[status?.removalTarget]);
 useEffect(()=>{if(!active){clearToken();setForgetTarget('')}},[active]);
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;revision.current++;};},[]);
 useEffect(()=>{
  let live=true;
  const close=()=>flushSync(()=>{clearToken();setForgetTarget('')});
  window.addEventListener('settings-close',close);
  const load=()=>{if(acting.current)return;const current=++revision.current;void desktop<TelegramStatus>('TelegramStatus').then(s=>{if(live&&alive.current&&current===revision.current){setStatus(s);setError(previous=>previous==='unavailable'?'':previous)}}).catch(()=>{if(live&&alive.current&&current===revision.current)setError(previous=>previous||'unavailable')});};
  if(active)load();const timer=active?window.setInterval(load,2000):undefined;
  return()=>{live=false;revision.current++;if(timer!==undefined)clearInterval(timer);window.removeEventListener('settings-close',close)};
 },[active]);
 const refresh=async()=>{const current=++revision.current;try{const s=await desktop<TelegramStatus>('TelegramStatus');if(alive.current&&current===revision.current){setStatus(s);setError('')}}catch{if(alive.current&&current===revision.current)setError('unavailable')}};
 const act=async(method:'ConnectTelegram'|'ConfirmTelegram'|'DisconnectTelegram'|'ForgetTelegram'|'FinishTelegramRemoval',...args:unknown[])=>{
  if(acting.current)return;acting.current=true;revision.current++;setPending(method==='ConnectTelegram'&&args[0]?'token':'manage');setError('');
  if(method==='ConnectTelegram')clearToken();
  try{const s=await desktop<TelegramStatus>(method,...args);if(alive.current){setStatus(s);setForgetTarget('')}}
  catch(failure){
   if(alive.current){
    const changed=failure instanceof Error&&failure.message==='channel_pairing_changed';
    const removalChanged=failure instanceof Error&&failure.message==='channel_removal_changed';
    if(removalChanged)setForgetTarget('');
    const current=++revision.current;
    try{
     const s=await desktop<TelegramStatus>('TelegramStatus');
     if(alive.current&&current===revision.current){setStatus(s);setError(s.removalId?'':removalChanged?'channel_removal_changed':changed&&s.confirmationId?'channel_pairing_changed':s.issue||(changed?'':'setup_failed'))}
    }catch{if(alive.current&&current===revision.current)setError('unavailable')}
   }
  }
  finally{acting.current=false;if(alive.current)setPending(null)}
 };
 const open=async(pair:boolean)=>{try{await desktop('OpenTelegramSetup',pair);if(alive.current)setError('')}catch{if(alive.current)setError('open_failed')}};
 const changeToken=(value:string)=>{
  pasteRevision.current++;
  setToken(value);
  setManualPaste(false);
  if(error==='invalid_token')setError('');
 };
 const pasteToken=async()=>{
  const input=tokenInput.current;
  if(!input)return;
  input.focus();
  const current=++pasteRevision.current;
  let value='';
  try{value=(await navigator.clipboard?.readText())?.trim()??'';}catch{/* The focused field still accepts a manual paste. */}
  if(current!==pasteRevision.current||tokenInput.current!==input)return;
  if(value&&value.length<=input.maxLength)changeToken(value);
  else setManualPaste(true);
 };
 const issue=error||status?.issue||'';
 const phase=telegramPhase(status,busy,issue);
 const hasToken=token.trim().length>0;
 const tokenInvalid=issue==='invalid_token'&&!hasToken;
 const showToken=!status?.removalId&&(pending==='token'||phase==='unconfigured'||issue==='invalid_token'||issue==='credential'||issue==='webhook'||
  !!status&&!status.bot&&phase==='error'&&issue!=='unavailable');
 const connectLabel=t(issue==='webhook'?'settings.telegramTakeOver':'settings.telegramConnectTitle');
 const createLabel=<>{t('settings.telegramCreateBot')} <ArrowUpRightIcon size={13} aria-hidden="true"/></>;
 return <section className="telegram-page" aria-labelledby="telegram-title" data-settings-dirty={hasToken||busy||confirmForget}>
  {!showToken&&<div className="telegram-heading"><div><h1 id="telegram-title">{t('settings.telegramTitle')}</h1><p>{t('settings.telegramDescription')}</p></div><span className={`telegram-state telegram-state-${phase}`} role="status">{t(`settings.telegramState_${phase}` as MessageKey)}</span></div>}
  {status?.removalId&&<div className="telegram-step"><p>{t('settings.channelRemovalPending')}</p><button className="primary" disabled={busy} onClick={()=>void act('FinishTelegramRemoval',status.removalId)}>{t('settings.channelRemovalRetry')}</button></div>}
  {phase==='loading'&&<p role="status">{t('common.loading')}</p>}
  {phase==='connecting'&&pending!=='token'&&<p role="status" className="telegram-feedback">{t('settings.telegramConnectingHelp')}</p>}
  {showToken&&<div className="telegram-setup">
   <svg className="telegram-mark" viewBox="0 0 64 64" aria-hidden="true">
    <circle cx="32" cy="32" r="32" fill="#20a4de"/>
    <path fill="#fff" d="M14 30.4 48.2 17c1.8-.7 2.7.4 2.3 2.2l-6 27.4c-.3 1.8-1.7 2.4-3.1 1.3L30.9 40l-6.3 5.3.7-11.4-6 2.1-5.5-2.2c-2.4-.9-2.2-2.4.2-3.4Z"/>
   </svg>
   <h1 id="telegram-title">{t('settings.telegramConnectTitle')}</h1>
   <form onSubmit={event=>{event.preventDefault();if(hasToken&&!busy)void act('ConnectTelegram',token,issue==='webhook');}}>
    <div className="telegram-token-field">
     <input id="telegram-token" ref={tokenInput} type="password" autoComplete="off" spellCheck={false} value={token} maxLength={512}
      aria-label={t('settings.telegramToken')} placeholder={t('settings.telegramTokenPlaceholder')} disabled={busy}
      aria-invalid={tokenInvalid} aria-describedby={tokenInvalid?'telegram-token-error':manualPaste?'telegram-paste-help':undefined}
      onChange={event=>changeToken(event.target.value)}/>
     <button type="button" className="text-action telegram-paste" disabled={busy} aria-label={t('settings.telegramPasteToken')} title={t('settings.telegramPasteToken')} onClick={()=>void pasteToken()}>
      <ClipboardTextIcon size={17} aria-hidden="true"/>
     </button>
    </div>
   {tokenInvalid&&<p id="telegram-token-error" className="inline-error" role="alert">{t('settings.telegramIssue_invalid_token')}</p>}
    {manualPaste&&<p id="telegram-paste-help" role="status">{t('settings.telegramPasteManually')}</p>}
    <button type="submit" className="primary telegram-connect" disabled={busy||!hasToken}>{pending==='token'?t('settings.telegramState_connecting'):connectLabel}</button>
    {pending==='token'&&<p role="status">{t('settings.telegramConnectingHelp')}</p>}
   </form>
   <div className="telegram-create">
    <span>{t('settings.telegramNoBot')}</span>
    {isWebSurface()?<a href={telegramURL(status,false)} target="_blank" rel="noopener noreferrer">{createLabel}</a>:
     <button type="button" className="text-action" disabled={busy} onClick={()=>void open(false)}>{createLabel}</button>}
   </div>
   <details className="telegram-token-help">
    <summary><QuestionIcon size={16} aria-hidden="true"/>{t('settings.telegramTokenHelp')}</summary>
    <p>{t('settings.telegramTokenHelpNew')}</p>
    <p>{t('settings.telegramExisting')}</p>
   </details>
  </div>}
  {phase==='pairing'&&<div className="telegram-step"><h3>{t('settings.telegramPairHeading')}</h3><p>{t('settings.telegramPairStep',{bot:status?.bot??''})}</p><TelegramLink url={telegramURL(status,true)} pairing busy={busy} label={t('settings.telegramOpenBot')} nativeOpen={()=>void open(true)}/><p className="settings-description">{t('settings.telegramPairWaiting')}</p><button type="button" className="text-action" disabled={busy} onClick={()=>void act('ConnectTelegram','',false)}>{t('settings.telegramNewPairLink')}</button></div>}
  {phase==='candidate'&&<div className="telegram-step"><h3>{t('settings.telegramConfirmHeading')}</h3><p>{t('settings.telegramConfirmAccount',{account:status?.candidate??''})}</p><button type="button" className="primary" key={status?.confirmationId} disabled={busy||!status?.confirmationId} onClick={()=>void act('ConfirmTelegram',status?.confirmationId)}>{t('settings.telegramConfirm')}</button><p className="settings-description">{t('settings.telegramConfirmHelp')}</p></div>}
  {phase==='connected'&&<div className="telegram-step"><h3>@{status?.bot}</h3><p>{t('settings.telegramOwner',{account:status?.owner??''})}</p><TelegramLink url={telegramURL(status,true)} busy={busy} label={t('settings.telegramOpenBot')} nativeOpen={()=>void open(true)}/><p className="settings-description">{t('settings.telegramStayOnline')}</p></div>}
  {phase==='paused'&&<div className="telegram-step"><h3>@{status?.bot}</h3><p>{t('settings.telegramPausedHelp')}</p><button type="button" className="primary" disabled={busy} onClick={()=>void act('ConnectTelegram','',false)}>{t('settings.telegramResume')}</button></div>}
  {issue&&!status?.removalId&&issue!=='invalid_token'&&<div className="telegram-notice" role="alert"><p>{t(issue==='channel_removal_changed'?'settings.channelRemovalChanged':issueKey(issue))}</p>
   {(phase==='error'||phase==='reconnecting')&&!showToken&&<button type="button" className="primary" disabled={busy} onClick={()=>phase==='reconnecting'||issue==='unavailable'?void refresh():void act('ConnectTelegram','',false)}>{t(phase==='reconnecting'||issue==='unavailable'?'settings.telegramCheckAgain':'settings.telegramRetry')}</button>}
   {issue==='webhook'&&<p className="settings-description">{t('settings.telegramWebhookChoice')}</p>}
  </div>}
  {status?.bot&&phase!=='connecting'&&<div className="telegram-manage">
   {status.enabled&&<button type="button" disabled={busy} onClick={()=>void act('DisconnectTelegram')}>{t('settings.telegramPause')}</button>}
   {!confirmForget?<button type="button" className="text-action" disabled={busy||!status.removalTarget} onClick={()=>setForgetTarget(status.removalTarget??'')}>{t('settings.telegramForget')}</button>:<div key={forgetTarget} className="telegram-forget" role="group" aria-label={t('settings.telegramForgetTitle')} onKeyDown={event=>{if(event.key==='Escape'){event.preventDefault();event.stopPropagation();setForgetTarget('')}}}><p>{t('settings.telegramForgetHelp')}</p><button type="button" disabled={busy} onClick={()=>void act('ForgetTelegram',forgetTarget)}>{t('settings.telegramForgetConfirm')}</button><button type="button" autoFocus disabled={busy} onClick={()=>setForgetTarget('')}>{t('settings.telegramCancel')}</button></div>}
  </div>}
 </section>;
}
