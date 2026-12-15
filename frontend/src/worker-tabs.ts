export type WorkerTabFocusRequest={keyboard:boolean};
export type WorkerTab={id:number;task?:string};
export type WorkerTabs={tabs:WorkerTab[];active?:WorkerTab;nextID:number};

export function initialWorkerTabs(task?:string,open=true):WorkerTabs{
 const empty={tabs:[],nextID:0};
 return task||open?addWorkerTab(empty,task):empty;
}

export function addWorkerTab(state:WorkerTabs,task?:string):WorkerTabs{
 const tab={id:state.nextID,task};
 return {tabs:[...state.tabs,tab],active:tab,nextID:tab.id+1};
}

export function selectWorkerTab(state:WorkerTabs,id:number):WorkerTabs{
 const active=state.tabs.find(tab=>tab.id===id);
 return !active||active===state.active?state:{...state,active};
}

export function openWorkerTab(state:WorkerTabs,task:string):WorkerTabs{
 const existing=state.tabs.find(tab=>tab.task===task);
 if(existing)return selectWorkerTab(state,existing.id);
 if(!state.active||state.active.task)return addWorkerTab(state,task);
 const active={...state.active,task};
 return {...state,active,tabs:state.tabs.map(tab=>tab.id===active.id?active:tab)};
}

export function selectWorkerList(state:WorkerTabs):WorkerTabs{
 if(state.active&&!state.active.task)return state;
 const existing=[...state.tabs].reverse().find(tab=>!tab.task);
 return existing?selectWorkerTab(state,existing.id):addWorkerTab(state);
}

export type CloseScope='one'|'others'|'right';
export function closeWorkerTab(state:WorkerTabs,id:number,scope:CloseScope='one'):WorkerTabs{
 const index=state.tabs.findIndex(tab=>tab.id===id);
 if(index<0)return state;
 if(scope!=='one'){
  const target=state.tabs[index];
  const tabs=scope==='others'?[target]:state.tabs.slice(0,index+1);
  if(tabs.length===state.tabs.length)return state;
  const active=state.active&&tabs.includes(state.active)?state.active:target;
  return {...state,tabs,active};
 }
 const tabs=state.tabs.filter(tab=>tab.id!==id);
 return {...state,tabs,active:id===state.active?.id?(tabs[index]??tabs[index-1]):state.active};
}

export function moveWorkerTab(state:WorkerTabs,id:number,to:number):WorkerTabs{
 const from=state.tabs.findIndex(tab=>tab.id===id);
 if(from<0||from===to||!state.tabs[to])return state;
 const tabs=state.tabs.slice();
 tabs.splice(to,0,...tabs.splice(from,1));
 return {...state,tabs};
}

// Empty strings are distinct list tabs. Only restore tasks from a successful
// read of the current profile, never from local storage alone.
export type SavedWorkerTabs={order:string[];index:number};
export function restoreWorkerTabs(saved:SavedWorkerTabs,tasks:readonly {id:string}[],nextID:number):WorkerTabs{
 const available=new Set(tasks.map(task=>task.id));
 const tabs:WorkerTab[]=[];
 let active:WorkerTab|undefined;
 saved.order.forEach((task,index)=>{
  if(task&&!available.delete(task))return;
  const tab={id:nextID++,task:task||undefined};
  tabs.push(tab);
  if(index===saved.index)active=tab;
 });
 const state={tabs,active,nextID};
 return active?state:selectWorkerList(state);
}
