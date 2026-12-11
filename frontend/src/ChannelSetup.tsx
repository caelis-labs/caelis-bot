import type {ReactNode} from 'react';

export function ChannelSetup({titleId,title,mark,children}:{titleId:string;title:string;mark:ReactNode;children:ReactNode}){
 return <div className="channel-setup">
  {mark}
  <h1 id={titleId} aria-live="polite">{title}</h1>
  {children}
 </div>;
}

const graphemes=new Intl.Segmenter(undefined,{granularity:'grapheme'});

export function ChannelAccountAvatar({name}:{name:string}){
 const words=name.trim().replace(/^@/,'').split(/\s+/).filter(Boolean);
 const initials=words.length>1
  ?words.slice(0,2).map(word=>graphemes.segment(word)[Symbol.iterator]().next().value?.segment).join('')
  :Array.from(graphemes.segment(words[0]??''),part=>part.segment).slice(0,2).join('');
 return <span className="channel-account-avatar" aria-hidden="true">{initials.toUpperCase()}</span>;
}
