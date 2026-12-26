import {settingsDestination} from './settings-navigation.ts';

export type WebNavigation={view:'chat'|'settings'|'tasks'|'task';section?:string;task?:string};
export const setupRoute:WebNavigation={view:'settings',section:'setup'};
export function parseWebRoute(hash:string):WebNavigation{
 const parts=hash.replace(/^#\/?/,'').split('/');
 if(parts[0]==='setup')return setupRoute;
 if(parts[0]==='settings'){
  const section=settingsDestination(parts[1]||'general');
  return {view:'settings',section:section&&!['permissions','extras'].includes(section)?section:'general'};
 }
 if(parts[0]==='tasks')return {view:'tasks'};
 if(parts[0]==='task'&&/^[a-zA-Z0-9_-]{1,160}$/.test(parts[1]||''))return {view:'task',task:parts[1]};
 return {view:'chat'};
}
export function webRouteHash(route:WebNavigation){
 if(route.section==='setup')return '#/setup';
 if(route.view==='settings')return '#/settings/'+route.section;
 if(route.view==='task')return '#/task/'+route.task;
 if(route.view==='tasks')return '#/tasks';
 return '#/chat';
}

// The server's durable setup state is the gate. URL/history/storage never grant
// access to another surface. A late read cannot overtake a newer navigation.
export function createNavigationGuard(read:()=>Promise<{hasRuntimeChoice:boolean}>,commit:(route:WebNavigation,replace:boolean)=>void){
 let serial=0;
 return async(route:WebNavigation,replace=false,localSettings=false)=>{
  const current=++serial;
  // A local settings action also supersedes any pending history read.
  if(localSettings){commit(route,replace);return;}
  let required:boolean;
  try{required=!(await read()).hasRuntimeChoice;}
  catch(error){if(current!==serial)return;throw error;}
  if(current!==serial)return;
  const next=required?setupRoute:route.section==='setup'?{view:'chat'} as WebNavigation:route;
  commit(next,replace||required);
 };
}
