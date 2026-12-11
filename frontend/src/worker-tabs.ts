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

export function closeWorkerTab(state:WorkerTabs,id:number):WorkerTabs{
 const index=state.tabs.findIndex(tab=>tab.id===id);
 if(index<0)return state;
 const tabs=state.tabs.filter(tab=>tab.id!==id);
 return {...state,tabs,active:id===state.active?.id?(tabs[index]??tabs[index-1]):state.active};
}
