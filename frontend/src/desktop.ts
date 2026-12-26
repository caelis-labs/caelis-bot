// Use the runtime shipped by the pinned Go dependency, avoiding a second runtime version.
import type {BackendMethod,DesktopMethod} from './backend/contract';
import {nativeCall} from './native-call';
import {productTransport} from './transport';
type Runtime = { Call: { ByName<T>(name: string, ...args: unknown[]): Promise<T> } };
let runtime: Promise<Runtime> | undefined;
// These cover Web-only receipt reads and the headless updater. They have no
// corresponding Wails methods and are handled by the selected Web transport.
type WebBackendMethod='SubmitReceipt'|'QuestionAnswerReceipt';
type WebDesktopMethod='ManagedUpdateRead'|'ManagedUpdateCommand'|'RestartSurface';
export async function desktop<T = void>(method: DesktopMethod|WebDesktopMethod, ...args: unknown[]): Promise<T> {
	return host<T>('desktop',method,...args);
}
export async function backend<T = void>(method: BackendMethod|WebBackendMethod, ...args: unknown[]): Promise<T> {
	const start=performance.now();
	try{return await host<T>('backend',method,...args);}
	finally{if(navigator.platform.toLowerCase().startsWith('win')&&['SetupProfile','InspectSavedSetup','RefreshSavedSetup','InspectSetup','SetupModels','SetupOverview','ExecutionSettings','SavedExecutionSettings','LocalWorkerSelection'].includes(method))void desktop('WindowsUIPerformance',method,performance.now()-start).catch(()=>{});}
}
// Web reads can cancel their HTTP request. Wails owns its native invocation.
export async function backendRead<T>(signal:AbortSignal, method:BackendMethod, ...args:unknown[]):Promise<T> {
  signal.throwIfAborted();
  const selected=productTransport();
  const value=await (selected?selected<T>('backend',method,args,signal):backend<T>(method,...args));
  signal.throwIfAborted();
  return value;
}
async function host<T>(service: string,method: string,...args: unknown[]): Promise<T> {
  const selected=productTransport();
  if(selected)return selected<T>(service,method,args);
  const url = '/wails/runtime.js';
  if(!runtime) {
    const loading=import(/* @vite-ignore */ url) as Promise<Runtime>;
    runtime=loading;
    void loading.catch(()=>{if(runtime===loading)runtime=undefined;});
  }
  return nativeCall(service,method,async()=> (await runtime!).Call.ByName<T>(`github.com/caelis-labs/caelis-bot/internal/${service}.Renderer.${method}`, ...args),args);
}
export type Placement = { x: number; y: number; scale: number; visible: boolean; positioned: boolean };
export type DraftFile = { id: string; name: string; size: number; type: string; image: boolean; unavailable: boolean; submitted?: boolean; reserved?: boolean; textPreview?: string };
export type PasteResult = { handled: boolean; files: DraftFile[] };
