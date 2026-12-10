import type {ScreenPresentation} from './backend/contract';
import {MessageImage} from './MediaMessage';
import {useI18n} from './i18n';
import {UserMessageText} from './UserMessageText';

export function ScreenMessage({value,note,report,onToggleUserText}:{value:ScreenPresentation;note:string;report:(message:string)=>void;onToggleUserText:()=>void}) {
 const {t}=useI18n();
 const selection=value.images?.find(image=>image.role==='selection');
 const label=t('chat.screenSelection');
 const source=value.application||label;
 return <div className="screen-message">
  {selection?<div className="screen-image-card">
   <MessageImage value={{...selection,name:label}} source="screen" report={report}/>
   <div className="screen-source">{source}</div>
  </div>:<div className="screen-source">{source}</div>}
  {note&&<UserMessageText className="screen-note" text={note} onToggle={onToggleUserText}/>}
 </div>;
}
