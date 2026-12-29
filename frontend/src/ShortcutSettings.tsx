import {isWebSurface} from './transport';
import { XIcon, ArrowClockwiseIcon } from './SettingsIcons';
import { useEffectEvent, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { desktop } from './desktop';
import { presentationWarning } from './presentation-warning';
import { SettingRow } from './SettingsUI';
import { useI18n } from './i18n';

type Shortcut={enabled:boolean;key:string;control:boolean;alt:boolean;shift:boolean;meta:boolean};
type State={shortcut:Shortcut;registered:boolean;message:string;status?:'available'|'conflict'|'disabled'|'unavailable'};
const initial:Shortcut={enabled:true,key:'F1',control:false,alt:false,shift:false,meta:false};
const mac=navigator.platform.toLowerCase().includes('mac');
function label(v:Shortcut){return [v.control?(mac?'⌃':'Ctrl'):'',v.alt?(mac?'⌥':'Alt'):'',v.shift?(mac?'⇧':'Shift'):'',v.meta?(mac?'⌘':'Meta'):'',v.key.replace(/^Key|^Digit/,'').replace('Space',mac?'␣':'Space')].filter(Boolean).join(mac?'':' + ');}
export function ShortcutSettings(props:{paste?:boolean}){return isWebSurface()?null:<NativeShortcutSettings {...props}/>;}
function NativeShortcutSettings({paste=false}:{paste?:boolean}){
 const defaults:Shortcut={...initial,key:paste?'F3':'F1'};
 const prefix=paste?'Paste':'Capture';
 const title=paste?'settings.pasteShortcutToggle':'settings.captureShortcutToggle';
 const {t}=useI18n();
 const edit=useRef<HTMLButtonElement>(null),recorder=useRef<HTMLInputElement>(null);
 const [value,setValue]=useState<Shortcut>(defaults),[recording,setRecording]=useState(false),[busy,setBusy]=useState(false),[ready,setReady]=useState(false),[message,setMessage]=useState('');
 const [availability,setAvailability]=useState<State['status']>();
 const readGeneration=useRef(0),interacting=useRef(false),reportedWarning=useRef('');
 interacting.current=busy||recording;
 const receive=(s:State)=>{if(s.registered&&s.message&&reportedWarning.current!==s.message){reportedWarning.current=s.message;presentationWarning('background_read_failed');}setValue(s.shortcut);setReady(true);setAvailability(s.status??(s.registered?'available':s.shortcut.enabled?'unavailable':'disabled'));};
 const loaded=useEffectEvent(receive);
 const readFailed=useEffectEvent(()=>{setAvailability('unavailable');});
 useEffect(()=>{
  let disposed=false,inFlight=false,failures=0;
  const refresh=async()=>{
   if(disposed||inFlight||interacting.current||document.visibilityState==='hidden')return;
   inFlight=true;const generation=readGeneration.current;
   try{const state=await desktop<State>(`${prefix}ShortcutSettings`);if(!disposed&&generation===readGeneration.current&&!interacting.current){loaded(state);failures=0;}}
   catch{if(!disposed&&generation===readGeneration.current&&++failures>=2)readFailed();}
   finally{inFlight=false;}
  };
  void refresh();const timer=window.setInterval(()=>void refresh(),1000);
  window.addEventListener('focus',refresh);document.addEventListener('visibilitychange',refresh);
  return()=>{disposed=true;window.clearInterval(timer);window.removeEventListener('focus',refresh);document.removeEventListener('visibilitychange',refresh);};
 },[prefix]);
 const restoreEdit=useRef(false);
 useLayoutEffect(()=>{
  if(recording)recorder.current?.focus();
  else if(!busy&&restoreEdit.current){
   restoreEdit.current=false;
   // A slow save must not take focus back from another setting.
   if(document.activeElement===document.body)edit.current?.focus();
  }
 },[recording,busy]);
 const cancel=()=>{restoreEdit.current=true;setRecording(false);setMessage('');};
 const save=async(v:Shortcut)=>{
  restoreEdit.current=true;readGeneration.current++;interacting.current=true;setBusy(true);setRecording(false);setMessage('');
  try{receive(await desktop<State>(`Save${prefix}Shortcut`,v));}
  catch{
   // The native service rejects a duplicate active binding before saving.
   // Check both slots instead of interpreting an opaque transport error.
   const [current,other]=await Promise.allSettled([desktop<State>(`${prefix}ShortcutSettings`),desktop<State>(paste?'CaptureShortcutSettings':'PasteShortcutSettings')]);
   if(current.status==='fulfilled')receive(current.value);
   const conflict=v.enabled&&other.status==='fulfilled'&&other.value.registered&&label(v)===label(other.value.shortcut);
   setMessage(conflict?t('settings.shortcutChooseAnother',{title:t(paste?'settings.captureShortcutToggle':'settings.pasteShortcutToggle')}):t('settings.shortcutSaveFailed'));
  }finally{interacting.current=false;setBusy(false);}
 };
 const warning=message||(!recording&&value.enabled&&(availability==='conflict'||availability==='unavailable')?t(availability==='conflict'?'settings.shortcutConflictUnavailable':'settings.shortcutUnavailable'):'');
 const warningId=prefix+'ShortcutWarning';
 return <div className="shortcut-setting">
  <SettingRow label={t(title)} description={warning?<span id={warningId} className="shortcut-status" role="alert">{warning}</span>:undefined}>
   <div className="shortcut-inline" role="group" aria-label={t(title)} aria-busy={busy}>
    {recording?<><input ref={recorder} className="shortcut-inline-recorder" readOnly aria-invalid={!!warning} aria-describedby={warning?warningId:undefined} value="" placeholder={t('settings.shortcutRecordingPlaceholder')} aria-label={t('settings.shortcutRecordingAria',{title:t(title)})} onBlur={()=>{setRecording(false);setMessage('');}} onKeyDown={event=>{
     if(event.key==='Tab'){setRecording(false);return;}
     event.preventDefault();event.stopPropagation();
     if(event.key==='Escape'){cancel();return;}
     if(event.repeat||event.nativeEvent.isComposing||['Control','Alt','Shift','Meta'].includes(event.key))return;
     if(!/^(Space|Key[A-Z]|Digit[0-9]|F([1-9]|1[0-2]))$/.test(event.code)||!(event.ctrlKey||event.altKey||event.metaKey||/^F([1-9]|1[0-2])$/.test(event.code))){setMessage(t('settings.captureShortcutInvalid'));return;}
     void save({enabled:true,key:event.code,control:event.ctrlKey,alt:event.altKey,shift:event.shiftKey,meta:event.metaKey});
    }}/><button className="shortcut-cancel" onMouseDown={event=>event.preventDefault()} onClick={cancel}>{t('common.cancel')}</button></>:<>
     {ready&&<>
      <button type="button" ref={edit} aria-describedby={warning?warningId:undefined} className={value.enabled?'shortcut-keycap':'shortcut-unset'} disabled={busy}
       aria-label={t('settings.shortcutEdit',{title:t(title)})+' · '+(value.enabled?label(value):t('settings.shortcutOff'))}
       onClick={()=>{readGeneration.current++;interacting.current=true;setMessage('');setRecording(true);}}>
       {value.enabled?<kbd>{label(value)}</kbd>:t('settings.shortcutOff')}
      </button>
      {(!value.enabled||label(value)!==label(defaults))&&<button type="button" className="shortcut-icon shortcut-reset" disabled={busy}
       aria-label={t('settings.shortcutResetDefault')+' · '+t(title)} title={t('settings.shortcutResetDefault')+' · '+label(defaults)}
       onClick={()=>void save(defaults)}><ArrowClockwiseIcon size={15}/></button>}
      {value.enabled&&<button type="button" className="shortcut-icon shortcut-clear" disabled={busy}
       aria-label={t('settings.shortcutClear',{title:t(title)})} title={t('settings.shortcutClear',{title:t(title)})}
       onClick={()=>void save({...value,enabled:false})}><XIcon size={14}/></button>}
     </>}
    </>}
   </div>
  </SettingRow>
 </div>;
}
