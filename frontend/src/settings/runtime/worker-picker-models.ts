import type {ModelOption} from '../../backend/contract';

type ConnectionModel=ModelOption&{runtime:string;selector:string};

export function workerPickerModels(models:ConnectionModel[]) {
 const titles=new Map<string,number>();
 const options=models.map(model=>{
  const synthetic=model.runtime==='caelis'&&model.selector.startsWith('acp:')&&model.name.startsWith('ACP · ');
  const name=synthetic?model.name.slice('ACP · '.length):model.name;
  const [,agent,title]=synthetic?(name.match(/^(.+?) — (.+)$/)??[]):[];
  const shortTitle=title||name||model.name;
  if(model.runtime==='caelis')titles.set(shortTitle,(titles.get(shortTitle)??0)+1);
  return {...model,model:model.profile||model.model,name:shortTitle,agent};
 });
 return options.map(({agent,...model})=>({
  ...model,
  name:agent&&(titles.get(model.name)??0)>1?`${model.name} — ${agent}`:model.name,
 }));
}
