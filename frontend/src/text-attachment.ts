// Per paste event. The composer preserves its ordinary edit path for rich
// clipboard content, Caelis references and successive short pastes.
export const pastedTextThreshold=4000;
export const pastedTextFilename='pasted-text.txt';

export function longPlainPaste(clipboard:DataTransfer):string {
 if(clipboard.files.length||clipboard.types.some(type=>type!=='text/plain'))return '';
 const text=clipboard.getData('text/plain');
 return text.length>pastedTextThreshold&&text.trim()?text:'';
}

export function attachmentExcerpt(text:string):string {
 const first=text.trimStart().slice(0,1024).replace(/\r\n?/g,'\n').split(/\n[\t ]*\n/,1)[0].trim().replace(/\s+/g,' ');
 const chars=Array.from(first);
 return chars.length>160?chars.slice(0,160).join('')+'…':first;
}

export type PastedText={id:string;text:string};
const pendingPasteKey='caelis.pending-pasted-text';

// Keep the original in the current renderer and across a page reload until
// the host confirms the selection. Storage can be unavailable or full.
export function loadPastedText():PastedText|null {
 try {
  const value=JSON.parse(sessionStorage.getItem(pendingPasteKey)??'null') as PastedText|null;
  return value&&typeof value.id==='string'&&typeof value.text==='string'?value:null;
 }catch{return null;}
}

export function retainPastedText(paste:PastedText|null){
 try {
  if(paste)sessionStorage.setItem(pendingPasteKey,JSON.stringify(paste));
  else sessionStorage.removeItem(pendingPasteKey);
 }catch{/* The active composer still owns the original text. */}
}
