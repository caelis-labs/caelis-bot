import {CaretUpDownIcon} from '../../SettingsIcons';
import {ProfileIcon} from './ModelSourceIcon';

type Props={title:string;description:string;source?:string;hint?:string;disabled?:boolean;loading?:boolean;open:(button:HTMLButtonElement)=>void};
export function ModelSummary({title,description,source,hint,disabled,loading,open}:Props){
 return <button className="runtime-model-summary" aria-busy={loading} disabled={disabled} aria-label={description} title={description} onClick={e=>open(e.currentTarget)}>
  <span>{source&&<ProfileIcon id={source}/>}<strong>{title}</strong>{hint&&<small>{hint}</small>}</span>
  <CaretUpDownIcon aria-hidden="true" size={14} className="settings-selector-icon"/>
 </button>
}
