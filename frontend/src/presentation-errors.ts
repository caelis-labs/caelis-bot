import type {MessageKey} from './i18n/catalogs';
import {formatMessage} from './i18n/core.ts';

// Some native actions still reject with a localized catalog string. Match
// only exact, static guidance for this action, then render the current locale.
// A transport exception, response excerpt or unknown code is never UI copy.
export function nativeMessageKey(error:unknown,allowed:readonly MessageKey[]){
 const text=error instanceof Error?error.message:error;
 if(typeof text!=='string'||!text)return;
 return allowed.find(key=>text===formatMessage('en',key)||text===formatMessage('zh-CN',key));
}

const attachmentGuidance:readonly MessageKey[]=[
 'native.pickerUnavailable','native.pickFileFailed','native.clipboardUnavailable',
 'native.clipboardImageInvalid','native.clipboardImageNotSaved','native.selectRegularFile',
 'native.fileTooLarge','native.maxFilesExceeded','native.selectionNotSaved',
 'native.selectionUnreadable','native.attachmentStorageUnavailable',
];

export function attachmentErrorKey(error:unknown,fallback:'chat.pickFilesFailed'|'chat.pasteFailed'|'chat.attachmentUpdateFailed'){
 return nativeMessageKey(error,attachmentGuidance)??fallback;
}

// The caller owns delivery and editor state. Displaying a message cannot
// release a receipt or turn an uncertain action into a rejected one.
export function composerErrorKey(error:unknown,action:'saveDraft'|'notSent'|'interrupt'):MessageKey {
 const code=(error as {code?:unknown}|null)?.code;
 if(action==='interrupt')
  return code==='operation_rejected'||code==='not_dispatched'||code==='operation_capacity'?'chat.interruptFailed':'chat.interruptPending';
 if(code==='composer_owned_elsewhere')return 'chat.composerOwnedElsewhere';
 if(code==='previous_operation_resolved')return 'chat.previousOperationResolved';
 if(action==='saveDraft')return 'chat.draftSaveFailed';
 return code==='operation_unconfirmed'?'chat.sendPending':'chat.messageNotSent';
}
