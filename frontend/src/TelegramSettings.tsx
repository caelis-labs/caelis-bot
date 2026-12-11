import {useEffect,useRef,useState} from 'react';
import {flushSync} from 'react-dom';
import {ArrowUpRightIcon} from '@phosphor-icons/react/dist/csr/ArrowUpRight';
import {CopyIcon} from '@phosphor-icons/react/dist/csr/Copy';
import {LockSimpleIcon} from '@phosphor-icons/react/dist/csr/LockSimple';
import {ArrowsClockwiseIcon} from '@phosphor-icons/react/dist/csr/ArrowsClockwise';
import {ChannelAccountAvatar,ChannelSetup} from './ChannelSetup';
import {ClipboardTextIcon} from '@phosphor-icons/react/dist/csr/ClipboardText';
import {QuestionIcon} from '@phosphor-icons/react/dist/csr/Question';
import {desktop} from './desktop';
import {isWebSurface} from './transport';
import {useI18n} from './i18n';
import type {MessageKey} from './i18n/catalogs';
import {telegramPhase,telegramURL,type TelegramStatus} from './telegram-state';

function TelegramMark(){
 return <svg className="channel-setup-mark" viewBox="0 0 64 64" aria-hidden="true">
  <circle cx="32" cy="32" r="32" fill="#20a4de"/>
  <path fill="#fff" d="M14 30.4 48.2 17c1.8-.7 2.7.4 2.3 2.2l-6 27.4c-.3 1.8-1.7 2.4-3.1 1.3L30.9 40l-6.3 5.3.7-11.4-6 2.1-5.5-2.2c-2.4-.9-2.2-2.4.2-3.4Z"/>
 </svg>;
}

function TelegramOpen({url,busy,pairing=false,nativeOpen}:{url:string;busy:boolean;pairing?:boolean;nativeOpen:()=>void}){
 const {t}=useI18n();
 const label=pairing?<>{t('settings.telegramOpenPairing')} <ArrowUpRightIcon size={16} aria-hidden="true"/></>:t('settings.telegramOpenBot');
 const className=pairing?'telegram-open primary channel-setup-primary':'telegram-open primary';
 if(isWebSurface()&&url&&!busy)return <a className={className} href={url} target="_blank" rel="noopener noreferrer">{label}</a>;
 return <button type="button" className={className} disabled={busy||!url} onClick={nativeOpen}>{label}</button>;
}

function TelegramPairing({url,busy,nativeOpen,regenerate}:{url:string;busy:boolean;nativeOpen:()=>void;regenerate:()=>void}){
 const {t}=useI18n(),[copy,setCopy]=useState<'copied'|'failed'|null>(null);
 const copyLink=async()=>{try{await desktop('CopyText',url);setCopy('copied');}catch{setCopy('failed');}};
 return <>
  <TelegramOpen url={url} busy={busy} pairing nativeOpen={nativeOpen}/>
  <div className="channel-setup-actions">
   {url&&<button type="button" className="text-action" disabled={busy} onClick={()=>void copyLink()}>
    <CopyIcon size={18} aria-hidden="true"/>{t('settings.telegramCopyPairLink')}
   </button>}
   <button type="button" className="text-action" disabled={busy} onClick={regenerate}>
    <ArrowsClockwiseIcon size={18} aria-hidden="true"/>{t('settings.telegramNewPairLink')}
   </button>
  </div>
  {url&&<p className="channel-setup-privacy"><LockSimpleIcon size={16} aria-hidden="true"/>{t('settings.telegramPairPrivacy')}</p>}
  {copy==='copied'&&<p className="channel-setup-note" role="status">{t('chat.copied')}</p>}
  {copy==='failed'&&<label className="telegram-copy-fallback">{t('settings.telegramPairLink')}<input aria-label={t('settings.telegramPairLink')} readOnly value={url} autoFocus onFocus={event=>event.currentTarget.select()}/><span role="status">{t('settings.telegramCopyManually')}</span></label>}
  {!url&&<p className="channel-setup-note" role="alert">{t('settings.telegramPairLinkUnavailable')}</p>}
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
 const readyPhase=telegramPhase(status,false,issue);
 const showPairing=readyPhase==='pairing';
 const showCandidate=readyPhase==='candidate';
 const pairURL=telegramURL(status,true);
 const hasToken=token.trim().length>0;
 const tokenInvalid=issue==='invalid_token'&&!hasToken;
 const showToken=!status?.removalId&&(pending==='token'||phase==='unconfigured'||issue==='invalid_token'||issue==='credential'||issue==='webhook'||
  !!status&&!status.bot&&phase==='error'&&issue!=='unavailable');
 const connectLabel=t(issue==='webhook'?'settings.telegramTakeOver':'settings.telegramConnectTitle');
 const createLabel=<>{t('settings.telegramCreateBot')} <ArrowUpRightIcon size={13} aria-hidden="true"/></>;
 const centered=showToken||showPairing||showCandidate;
 return <section className={centered?'telegram-page channel-setup-page':'telegram-page'} aria-labelledby="telegram-title" data-settings-dirty={hasToken||busy||confirmForget}>
  {!centered&&<div className="telegram-heading"><div><h1 id="telegram-title">{t('settings.telegramTitle')}</h1><p>{t('settings.telegramDescription')}</p></div><span className={`telegram-state telegram-state-${phase}`} role="status">{t(`settings.telegramState_${phase}` as MessageKey)}</span></div>}
  {status?.removalId&&<div className="telegram-step"><p>{t('settings.channelRemovalPending')}</p><button className="primary" disabled={busy} onClick={()=>void act('FinishTelegramRemoval',status.removalId)}>{t('settings.channelRemovalRetry')}</button></div>}
  {phase==='loading'&&<p role="status">{t('common.loading')}</p>}
  {showToken&&<ChannelSetup titleId="telegram-title" title={t('settings.telegramConnectTitle')} mark={<TelegramMark/>}>
   <form className="telegram-token-form" onSubmit={event=>{event.preventDefault();if(hasToken&&!busy)void act('ConnectTelegram',token,issue==='webhook');}}>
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
  </ChannelSetup>}
  {!showToken&&showPairing&&<ChannelSetup titleId="telegram-title" title={t('settings.telegramPairHeading')} mark={<TelegramMark/>}>
   <p className="channel-setup-identity">@{status?.bot}</p>
   <p className="channel-setup-description">{t('settings.telegramPairStep')}</p>
   <TelegramPairing key={pairURL} url={pairURL} busy={busy} nativeOpen={()=>void open(true)} regenerate={()=>void act('ConnectTelegram','',false)}/>
  </ChannelSetup>}
  {!showToken&&showCandidate&&status&&<ChannelSetup titleId="telegram-title" title={t('settings.telegramConfirmHeading')} mark={<TelegramMark/>}>
   <ChannelAccountAvatar name={status.candidate}/>
   <p className="channel-setup-description">{t('settings.telegramConfirmAccount',{account:status.candidate})}</p>
   <button type="button" className="primary channel-setup-primary" key={status.confirmationId} disabled={busy||!status.confirmationId} onClick={()=>void act('ConfirmTelegram',status.confirmationId)}>{t('settings.telegramConfirm')}</button>
   <p className="channel-setup-privacy"><LockSimpleIcon size={16} aria-hidden="true"/>{t('settings.telegramConfirmHelp')}</p>
  </ChannelSetup>}
  {phase==='connecting'&&pending!=='token'&&<p role="status" className="telegram-feedback">{t('settings.telegramConnectingHelp')}</p>}
  {phase==='connected'&&<div className="telegram-step"><h3>@{status?.bot}</h3><p>{t('settings.telegramOwner',{account:status?.owner??''})}</p><TelegramOpen url={pairURL} busy={busy} nativeOpen={()=>void open(true)}/>{isWebSurface()&&!pairURL&&<p role="alert">{t('settings.telegramIssue_open_failed')}</p>}<p className="settings-description">{t('settings.telegramStayOnline')}</p></div>}
  {phase==='paused'&&<div className="telegram-step"><h3>@{status?.bot}</h3><p>{t('settings.telegramPausedHelp')}</p><button type="button" className="primary" disabled={busy} onClick={()=>void act('ConnectTelegram','',false)}>{t('settings.telegramResume')}</button></div>}
  {issue&&!status?.removalId&&issue!=='invalid_token'&&<div className="telegram-notice" role="alert"><p>{t(issue==='channel_removal_changed'?'settings.channelRemovalChanged':issueKey(issue))}</p>
   {(phase==='error'||phase==='reconnecting')&&!showToken&&<button type="button" className="primary" disabled={busy} onClick={()=>phase==='reconnecting'||issue==='unavailable'?void refresh():void act('ConnectTelegram','',false)}>{t(phase==='reconnecting'||issue==='unavailable'?'settings.telegramCheckAgain':'settings.telegramRetry')}</button>}
   {issue==='webhook'&&<p className="settings-description">{t('settings.telegramWebhookChoice')}</p>}
  </div>}
  {status?.bot&&(phase!=='connecting'||showPairing||showCandidate)&&<div className="telegram-manage">
   {status.enabled&&<button type="button" className={centered?'text-action':undefined} disabled={busy} onClick={()=>void act('DisconnectTelegram')}>{t('settings.telegramPause')}</button>}
   {!confirmForget?<button type="button" className="text-action" disabled={busy||!status.removalTarget} onClick={()=>setForgetTarget(status.removalTarget??'')}>{t('settings.telegramForget')}</button>:<div key={forgetTarget} className="telegram-forget" role="group" aria-label={t('settings.telegramForgetTitle')} onKeyDown={event=>{if(event.key==='Escape'){event.preventDefault();event.stopPropagation();setForgetTarget('')}}}><p>{t('settings.telegramForgetHelp')}</p><button type="button" disabled={busy} onClick={()=>void act('ForgetTelegram',forgetTarget)}>{t('settings.telegramForgetConfirm')}</button><button type="button" autoFocus disabled={busy} onClick={()=>setForgetTarget('')}>{t('settings.telegramCancel')}</button></div>}
  </div>}
 </section>;
}
