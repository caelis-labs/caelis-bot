export type PermissionID='screenCapture'|'automation'|'notifications';
export type PermissionRequestResult={state:'requested'|'authorized'|'settingsRequired'|'settingsOpened'};
export type PermissionCall=<T=unknown>(method:'OpenSystemPermissionSettings'|'RequestSystemPermission',...args:unknown[])=>Promise<T>;

// Only the host snapshot owns checked state. A click requests access or opens the
// OS settings for revocation; it never resets grants or flips a local permission.
export async function changeSystemPermission(call:PermissionCall,id:PermissionID,openSettings:boolean):Promise<PermissionRequestResult> {
 if(openSettings||id==='automation'){await call('OpenSystemPermissionSettings',id);return {state:'settingsOpened'};}
 // A refusal leaves navigation to the explicit recovery button.
 return call<PermissionRequestResult>('RequestSystemPermission',id);
}
