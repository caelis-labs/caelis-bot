import type {MouseEventHandler,Ref} from 'react';
import {ArrowUpIcon} from '@phosphor-icons/react/dist/csr/ArrowUp';

export function ComposerSubmitButton({buttonRef,enabled,action,busy,label,title,onPress}:{
 buttonRef:Ref<HTMLButtonElement>;enabled:boolean;action:'send'|'stop';busy?:boolean;label:string;title?:string;onPress:MouseEventHandler<HTMLButtonElement>;
}){
 return <button ref={buttonRef} type="button" className="icon-button send" disabled={!enabled} onClick={onPress}
  aria-busy={busy} aria-label={label} title={title??label}>{action==='stop'?<span className="composer-stop" aria-hidden="true"/>:
   busy?<span className="composer-progress" aria-hidden="true"/>:<ArrowUpIcon size={17} weight="bold" aria-hidden="true"/>}</button>;
}
