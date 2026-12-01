import {useLayoutEffect,useRef,useState,type ReactNode} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {useI18n} from './i18n';
import {ArtifactLink} from './ArtifactLink';
import type {WorkerMessage} from './worker-messages';

function Disclosure({label,children,className}:{label:ReactNode;children:ReactNode;className:string}){
 const [open,setOpen]=useState(false);
 return <details className={className} onToggle={event=>setOpen(event.currentTarget.open)}>
  <summary><CaretRightIcon className="worker-caret" size={13} aria-hidden="true"/>{label}</summary>
  {open&&children}
 </details>;
}

const kindLabel=(kind?:string)=>({
 read:'chat.workbenchRead',edit:'chat.workbenchEdit',delete:'chat.workbenchEdit',move:'chat.workbenchEdit',
 execute:'chat.workbenchExecute',terminal:'chat.workbenchTerminal',search:'chat.workbenchSearch',plan:'chat.workbenchPlan',
}[kind??''] as 'chat.workbenchRead'|'chat.workbenchEdit'|'chat.workbenchExecute'|'chat.workbenchSearch'|'chat.workbenchPlan'|'chat.workbenchTerminal'|undefined)??'chat.workbenchTool';

function ToolStatus({status}:{status?:string}){
 const {t}=useI18n();
 switch(status){
  case 'in_progress':case 'inProgress':case 'running':case 'working':
   return <span className="worker-tool-state" data-state="working">{t('chat.statusInProgress')}</span>;
  case 'completed':return <span className="worker-tool-state" data-state="complete">{t('chat.statusCompleted')}</span>;
  case 'pending':return <span className="worker-tool-state">{t('native.taskIdle')}</span>;
  case 'failed':return <span className="worker-tool-state" data-state="failed">{t('chat.statusFailed')}</span>;
  case 'cancelled':case 'canceled':case 'interrupted':
   return <span className="worker-tool-state">{t('chat.statusInterrupted')}</span>;
  default:return null;
 }
}

function ToolOutput({output,label}:{output:string;label:string}){
 const {t}=useI18n();
 const view=useRef<HTMLPreElement>(null);
 const [overflow,setOverflow]=useState(false);
 useLayoutEffect(()=>{
  const element=view.current;
  if(!element)return;
  const measure=()=>setOverflow(element.scrollHeight>element.clientHeight+1);
  const observer=new ResizeObserver(measure);
  observer.observe(element);
  measure();
  return()=>observer.disconnect();
 },[output]);
 return <div className="worker-log-frame">
  <pre ref={view} className="worker-tool-output" aria-label={label} tabIndex={0}>{output}</pre>
  {overflow&&<p className="worker-log-hint">{t('chat.workbenchScrollOutput')}</p>}
 </div>;
}

export function WorkerTools({rows,report}:{rows:WorkerMessage[];report:(value:string)=>void}){
 const {t}=useI18n();
 const running=rows.some(row=>['working','running','inProgress','in_progress'].includes(row.status??''));
 const failed=rows.some(row=>row.status==='failed');
 return <Disclosure className="worker-tool-group" label={<><span>{t(rows.some(row=>row.tool?.workerTool?.kind==='terminal')?'chat.workbenchActivityCount':'chat.workbenchToolCount',{count:rows.length})}</span>{failed&&<ToolStatus status="failed"/>}{running&&<ToolStatus status="running"/>}</>}>
  <div className="worker-tool-rows">{rows.map(row=>{
   const item=row.tool!,data=item.workerTool;
   const kind=data?.kind||item.activity?.kind;
   const title=data?.title||item.activity?.target;
   const output=data?.output||item.details||item.text;
   const description=<><span className="worker-tool-kind">{t(kindLabel(kind))}</span>{title&&<span className="worker-tool-title" title={title}>{title}</span>}<ToolStatus status={row.status}/></>;
   if(!output&&!data?.diffs?.length&&!data?.plan?.length&&!row.artifacts.length&&data?.exitCode==null)
    return <div className="worker-tool-summary" key={row.id}>{description}</div>;
   return <Disclosure key={row.id} label={description} className="worker-tool-details">
    <div className="worker-tool-payload">
     {data?.plan?.map((entry,index)=><div key={index} className="worker-plan-step"><span>{entry.text}</span><ToolStatus status={entry.status}/></div>)}
     {data?.diffs?.map((diff,index)=><figure className="worker-diff" key={index}>
      {diff.path&&(title!==diff.path||data.diffs!.length>1)&&<figcaption>{diff.path}</figcaption>}
      {diff.patch?<pre tabIndex={0}>{diff.patch.split('\n').map((line,n)=><span key={n} data-change={line.startsWith('+')&&!line.startsWith('+++')?'add':line.startsWith('-')&&!line.startsWith('---')?'remove':undefined}>{line}{'\n'}</span>)}</pre>:
       (diff.before!=null||diff.after!=null)&&<pre tabIndex={0}>
        {diff.before!=null&&<span data-change="remove">− {diff.before}</span>}
        {diff.after!=null&&<span data-change="add">+ {diff.after}</span>}
       </pre>}
     </figure>)}
     {output&&<ToolOutput output={output} label={t(kind==='execute'||kind==='terminal'?'chat.workbenchTerminal':'chat.workbenchOutput')}/>}
     {data?.exitCode!=null&&<p className="worker-exit-code">{t('chat.workbenchExitCode',{code:data.exitCode})}</p>}
     {!!row.artifacts.length&&<div className="artifacts">{row.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
    </div>
   </Disclosure>;
  })}</div>
 </Disclosure>;
}
