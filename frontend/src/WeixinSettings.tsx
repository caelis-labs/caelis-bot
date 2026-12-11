import {useEffect,useRef,useState} from 'react';
import {WechatLogoIcon} from '@phosphor-icons/react/dist/csr/WechatLogo';
import {LockSimpleIcon} from '@phosphor-icons/react/dist/csr/LockSimple';
import {ChannelSetup} from './ChannelSetup';
import {desktop} from './desktop';
import {useI18n} from './i18n';
import type {MessageKey} from './i18n/catalogs';

export type WeixinStatus={enabled:boolean;paired:boolean;phase:string;owner:string;bot:string;issue:string;qrImage:string;expiresAt:number;confirmationId?:string;removalId?:string;removalTarget?:string};
const operationIssues={
 StartWeixinPairing:'start_failed',
 VerifyWeixinPairing:'verify_failed',
 ConfirmWeixinPairing:'confirm_failed',
 PauseWeixin:'pause_failed',
 ResumeWeixin:'resume_failed',
 ForgetWeixin:'forget_failed',
 FinishWeixinRemoval:'forget_failed',
} as const;

const issueKeys=new Set([...Object.values(operationIssues),'network','pairing_failed','channel_pairing_changed','storage','credential','auth_expired','session_cooldown','remote_error','backlog','input_uncertain','input_media_failed','input_media_too_large','input_media_rejected','delivery_retrying','delivery_uncertain','send_rejected','untrusted_api_host','file_unavailable','file_unsupported','file_changed','file_deferred','upload_unavailable','upload_unknown','upload_rejected','upload_untrusted','file_delivery_uncertain','file_send_rejected']);
const phases=new Set(['unconfigured','pairing','scanned','verify','blocked','expired','bound_elsewhere','confirm','connected','paused','attention']);
function stateKey(phase:string):MessageKey{return `settings.weixinState_${phases.has(phase)?phase:'attention'}` as MessageKey}
function issueKey(issue:string):MessageKey{return `settings.weixinIssue_${issueKeys.has(issue)?issue:'pairing_failed'}` as MessageKey}

export function WeixinSettings({active=true}:{active?:boolean}){
 const {t}=useI18n();
 const [status,setStatus]=useState<WeixinStatus|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(''),[code,setCode]=useState(''),[forgetTarget,setForgetTarget]=useState('');
 const acting=useRef(false),readRevision=useRef(0),lastAuto=useRef(''),autoSuppressed=useRef(false),autoQRCount=useRef(0);
 const forget=!!forgetTarget&&status?.removalTarget===forgetTarget;
 useEffect(()=>{setForgetTarget(target=>target===status?.removalTarget?target:'')},[status?.removalTarget]);
 useEffect(()=>{
  if(!active)return;
  let live=true,reading=false;
  const read=async()=>{
   if(acting.current||reading)return;
   reading=true;
   const revision=readRevision.current;
   try{
    const next=await desktop<WeixinStatus>('WeixinStatus');
    if(live&&revision===readRevision.current)setStatus(next);
   }catch{/* Retain the last status and let the next poll recover. */}
   finally{reading=false}
  };
  void read();
  const timer=window.setInterval(read,1500);
  return()=>{live=false;clearInterval(timer)};
 },[active]);
 useEffect(()=>{if(!active){setCode('');setForgetTarget('');autoSuppressed.current=false;lastAuto.current='';autoQRCount.current=0}},[active]);
 const act=async(method:keyof typeof operationIssues,...args:unknown[])=>{
  if(acting.current)return;
  acting.current=true;
  readRevision.current++;
  setBusy(true);
  setError('');
  try{
   setStatus(await desktop<WeixinStatus>(method,...args));
   if(method==='ForgetWeixin'||method==='FinishWeixinRemoval')autoSuppressed.current=true;
   setCode('');
   setForgetTarget('');
  }catch(failure){
   const cause=failure instanceof Error?failure.message:'';
   if(cause==='channel_removal_changed')setForgetTarget('');
   setError(cause==='channel_removal_changed'?'channel_removal_changed':operationIssues[method]);
   try{
    const current=await desktop<WeixinStatus>('WeixinStatus');
    setStatus(current);
    if(cause==='channel_pairing_changed'&&current.confirmationId)setError('channel_pairing_changed');
   }catch{/* The poll will refresh it without clearing the action feedback. */}
  }finally{
   acting.current=false;
   setBusy(false);
  }
 };
 useEffect(()=>{if(!active||!status||status.paired||status.removalId||autoSuppressed.current||!['unconfigured','expired'].includes(status.phase)||autoQRCount.current>=3)return;const key=`${status.phase}:${status.expiresAt}`;if(lastAuto.current===key)return;lastAuto.current=key;autoQRCount.current++;void act('StartWeixinPairing')},[active,status?.phase,status?.paired,status?.removalId,status?.expiresAt]);
 const phase=status?.phase??'unconfigured';
 const issue=error||status?.issue||'';
 const startPairing=()=>void act('StartWeixinPairing');
 const scan=['pairing','scanned','verify'].includes(phase);
 const renew=['expired','blocked','bound_elsewhere'].includes(phase);
 const setup=!status?.removalId&&(phase==='unconfigured'||scan||renew||phase==='confirm');
 const setupTitle=phase==='unconfigured'?t('settings.weixinConnectTitle'):phase==='pairing'?t('settings.weixinScanHeading'):
  phase==='confirm'?t('settings.weixinConfirmHeading'):t(stateKey(phase));
 return <section className={setup?'telegram-page channel-setup-page':'telegram-page'} aria-labelledby="weixin-title" data-settings-dirty={!!code||busy||forget}>
  {!setup&&<div className="telegram-heading"><div><h1 id="weixin-title">{t('settings.weixinTitle')}</h1><p>{t('settings.weixinDescription')}</p></div><span className={`telegram-state telegram-state-${phase==='connected'?'connected':phase==='paused'?'paused':'pairing'}`} role="status">{t(stateKey(phase))}</span></div>}
  {status?.removalId&&<div className="telegram-step"><p>{t('settings.channelRemovalPending')}</p><button className="primary" disabled={busy} onClick={()=>void act('FinishWeixinRemoval',status.removalId)}>{t('settings.channelRemovalRetry')}</button></div>}
  {setup&&<ChannelSetup titleId="weixin-title" title={setupTitle} mark={<WechatLogoIcon className="channel-setup-mark weixin-mark" size="100%" aria-hidden="true"/>}>
   {phase==='unconfigured'&&<>
    <p className="channel-setup-description">{t('settings.weixinStartHelp')}</p>
    <button type="button" className="primary channel-setup-primary" disabled={busy} onClick={startPairing}>{t('settings.weixinStart')}</button>
   </>}
   {scan&&<>
    {status?.qrImage&&<img className="weixin-qr" src={status.qrImage} width="280" height="280" alt={t('settings.weixinQRAlt')}/>}
    {phase==='verify'?<form className="weixin-verification" onSubmit={event=>{event.preventDefault();if(!busy&&code.trim().length>=3)void act('VerifyWeixinPairing',code)}}>
     <label htmlFor="weixin-verify">{t('settings.weixinVerifyLabel')}</label>
     <input id="weixin-verify" type="text" value={code} autoComplete="off" maxLength={32} onChange={event=>setCode(event.target.value)}/>
     <button type="submit" className="primary channel-setup-primary" disabled={busy||code.trim().length<3}>{t('settings.weixinVerify')}</button>
    </form>:<p className="channel-setup-description">{t(phase==='scanned'?'settings.weixinScannedHelp':'settings.weixinScanHelp')}</p>}
   </>}
   {phase==='confirm'&&<>
    <p className="channel-setup-description">{t('settings.weixinConfirmHelp',{account:status?.owner??''})}</p>
    <button type="button" className="primary channel-setup-primary" key={status?.confirmationId} disabled={busy||!status?.confirmationId} onClick={()=>void act('ConfirmWeixinPairing',status?.confirmationId)}>{t('settings.weixinConfirm')}</button>
    <p className="channel-setup-privacy"><LockSimpleIcon size={16} aria-hidden="true"/>{t('settings.weixinConfirmPrivacy')}</p>
   </>}
   {renew&&<>
    {phase!=='expired'&&<p className="channel-setup-description">{t(`settings.weixinHelp_${phase}` as MessageKey)}</p>}
    <button type="button" className="primary channel-setup-primary" disabled={busy} onClick={startPairing}>{t('settings.weixinNewQR')}</button>
   </>}
  </ChannelSetup>}
  {phase==='connected'&&<div className="telegram-step"><h3>{t('settings.weixinConnected')}</h3><p>{t('settings.weixinConnectedHelp')}</p><p>{t('settings.weixinOwner',{account:status?.owner??''})}</p></div>}
  {phase==='paused'&&<div className="telegram-step"><p>{t('settings.weixinPausedHelp')}</p><button className="primary" disabled={busy} onClick={()=>void act('ResumeWeixin')}>{t('settings.weixinResume')}</button></div>}
  {issue&&!status?.removalId&&<div className="telegram-notice" role="alert"><p>{t(issue==='channel_removal_changed'?'settings.channelRemovalChanged':issue==='unavailable'?'settings.weixinIssue_pairing_failed':issueKey(issue))}</p>{!status?.paired&&!status?.removalId&&!status?.qrImage&&phase!=='unconfigured'&&!renew&&<button type="button" disabled={busy} onClick={()=>void act('StartWeixinPairing')}>{t('settings.weixinNewQR')}</button>}</div>}
  {status?.paired&&<div className="telegram-manage">{status.enabled&&<button type="button" disabled={busy} onClick={()=>void act('PauseWeixin')}>{t('settings.weixinPause')}</button>}{!forget?<button type="button" className="text-action" disabled={busy||!status.removalTarget} onClick={()=>setForgetTarget(status.removalTarget??'')}>{t('settings.weixinForget')}</button>:<div key={forgetTarget} className="telegram-forget"><p>{t('settings.weixinForgetHelp')}</p><button type="button" disabled={busy} onClick={()=>void act('ForgetWeixin',forgetTarget)}>{t('settings.weixinForgetConfirm')}</button><button type="button" disabled={busy} onClick={()=>setForgetTarget('')}>{t('settings.telegramCancel')}</button></div>}</div>}
  {status?.removalId&&error&&<div className="telegram-notice" role="alert"><p>{t(error==='channel_removal_changed'?'settings.channelRemovalChanged':issueKey(error))}</p></div>}
 </section>;
}
