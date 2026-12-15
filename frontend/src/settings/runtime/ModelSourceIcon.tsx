import caelisIcon from './provider-icons/caelis.svg';
import codexIcon from './provider-icons/codex.png';
import antigravityIcon from './provider-icons/antigravity.svg';

const providerIcons:Partial<Record<string,string>>={caelis:caelisIcon,codex:codexIcon,antigravity:antigravityIcon};

export function ModelSourceIcon({source}:{source:string}) {
 const icon=providerIcons[source];
 if(source==='caelis')return <span className="model-picker-source-icon" aria-hidden="true" style={{maskImage:`url("${caelisIcon}")`}}/>;
 return icon?<img className="model-picker-source-icon" src={icon} alt=""/>:null;
}
