import type {RuntimeConnectionGroup} from '../../backend/contract';
import type {ConnectionKind} from './types';

export function providerBrand(route:string){
 const id=route.split('@')[0];
 return id==='xai'?'grok':id;
}

// Match only an obsolete direct Caelis selector. An ACP handle and a gateway
// model such as magpie@local/codex/gpt remain independent choices.
export function retiredAccount(runtime:string,selector:string){
 return runtime==='caelis'&&/^(?:provider:)?(?:openai-)?codex(?:@[^/]+)?\//i.test(selector);
}

// Core already filters provider choices per endpoint. Only reinsert disabled
// rows when this form identifies the same endpoint without guessing a URL hash.
export function connectedModels(groups:RuntimeConnectionGroup[],kind:ConnectionKind,provider:string,baseUrl:string){
 return groups.flatMap(group=>{
  if(kind==='agent'){
   if(group.kind!=='agent'||group.id!==provider)return [];
  }else{
   if(group.kind!=='provider'||providerBrand(group.id)!==provider)return [];
   const endpoint=group.id.split('@')[1]||'default';
   if(provider==='xiaomi'){
    if(endpoint!==(baseUrl.includes('token-plan-cn.')?'token-plan-cn':'api-cn'))return [];
   }else if(provider==='magpie'||provider==='ollama'){
    const local=provider==='magpie'?'http://127.0.0.1:3425/v1':'http://localhost:11434';
    if(endpoint!=='local'||baseUrl.replace(/\/$/,'')!==local)return [];
   }else if(endpoint!=='default'||provider==='custom')return [];
  }
  return group.models.filter(m=>!m.unavailable).map(m=>({
   model:m.remote||m.id.slice(m.id.indexOf('/')+1),
   name:friendlyModel(m.name||m.id)
  }));
 });
}

export function friendlyModel(name:string) {
 const id=name.includes('/')?name.slice(name.lastIndexOf('/')+1):name;
 if(/^gpt-/i.test(id))return id.replace(/^gpt-/i,'GPT-');
 if(/^grok-/i.test(id))return id.replace(/^grok-/i,'Grok ');
 if(/^mimo-/i.test(id))return id.replace(/^mimo-/i,'MiMo-');
 if(/^deepseek-/i.test(id))return id.replace(/^deepseek-/i,'DeepSeek ');
 return id;
}
