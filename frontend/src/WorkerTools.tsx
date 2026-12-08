import {useId,useLayoutEffect,useRef,useState,type ReactNode} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {CircleNotchIcon} from '@phosphor-icons/react/dist/csr/CircleNotch';
import {FileTextIcon} from '@phosphor-icons/react/dist/csr/FileText';
import {FolderOpenIcon} from '@phosphor-icons/react/dist/csr/FolderOpen';
import {ListChecksIcon} from '@phosphor-icons/react/dist/csr/ListChecks';
import {MagnifyingGlassIcon} from '@phosphor-icons/react/dist/csr/MagnifyingGlass';
import {PencilSimpleIcon} from '@phosphor-icons/react/dist/csr/PencilSimple';
import {TerminalWindowIcon} from '@phosphor-icons/react/dist/csr/TerminalWindow';
import {WrenchIcon} from '@phosphor-icons/react/dist/csr/Wrench';
import {useI18n} from './i18n';
import {ArtifactLink} from './ArtifactLink';
import {isWorkerInvocation,workerItemActive,type WorkerMessage} from './worker-messages';

export function WorkerDisclosure({label,children,className,defaultOpen=false,onInteract,name,title,lazy=false,itemId}:{
 label:ReactNode;children:ReactNode;className:string;defaultOpen?:boolean;onInteract:()=>void;
 name?:string;title?:string;lazy?:boolean;itemId?:string;
}){
 const id=useId();
 const [manual,setManual]=useState<boolean>();
 const open=manual??defaultOpen;
 return <div className={className} data-open={open||undefined} data-worker-message={itemId}>
  <button type="button" className="worker-disclosure" aria-label={name} title={title} aria-expanded={open} aria-controls={id}
   onClick={()=>{onInteract();setManual(!open)}}>
   {label}<CaretRightIcon className="worker-caret" size={13} aria-hidden="true"/>
  </button>
  <div id={id} hidden={!open} onClickCapture={event=>{
   // Opening a nested output keeps its ancestors visible when work completes.
   if(event.target instanceof Element&&event.target.closest('.worker-disclosure[aria-expanded="false"]'))setManual(true);
  }}>{(!lazy||open||manual!==undefined)&&children}</div>
 </div>;
}

const kinds={
 read:{label:'chat.workbenchRead',Icon:FileTextIcon},
 edit:{label:'chat.workbenchEdit',Icon:PencilSimpleIcon},
 execute:{label:'chat.workbenchExecute',Icon:TerminalWindowIcon},
 terminal:{label:'chat.workbenchTerminal',Icon:TerminalWindowIcon},
 search:{label:'chat.workbenchSearch',Icon:MagnifyingGlassIcon},
 list:{label:'chat.workbenchList',Icon:FolderOpenIcon},
 plan:{label:'chat.workbenchPlan',Icon:ListChecksIcon},
 other:{label:'chat.workbenchTool',Icon:WrenchIcon},
} as const;

function toolPresentation(row:WorkerMessage){
 const item=row.tool!,data=item.workerTool;
 const native=data?.kind==='execute'?item.activity?.kind||data.kind:data?.kind||item.activity?.kind;
 const kind=native==='move'||native==='delete'?'edit':native??'other';
 const presentation=kinds[kind as keyof typeof kinds]??kinds.other;
 const path=kind==='edit'&&data?.diffs?.length===1?data.diffs[0].path:undefined;
 const name=path?.split(/[/\\]/).at(-1);
 const title=(kind==='read'||kind==='edit'||kind==='list'||kind==='search'?item.activity?.target||name:undefined)
  ||data?.title||item.activity?.target;
 return {...presentation,kind,title,detail:path||data?.title||title,file:kind==='read'&&data?.kind==='read'?data.title:undefined};
}

function toolGroupHeading(tools:ReturnType<typeof toolPresentation>[],t:ReturnType<typeof useI18n>['t']){
 const files=new Set(tools.map(tool=>tool.file));
 if(files.size>1&&tools.every(tool=>tool.file&&/^(?:[a-z]:)?[/\\]?(?:[\p{L}\p{N}_.-]+[/\\])*[\p{L}\p{N}_.-]+\.[\p{L}\p{N}_.-]+$/iu.test(tool.file))){
  return t('chat.workbenchReadFiles',{count:files.size})+' · '+tools[0].file;
 }
 const examples=new Map<string,typeof tools[number]>();
 for(const tool of tools){
  if(!examples.get(tool.kind)?.title)examples.set(tool.kind,tool);
 }
 return [...examples.values()].slice(0,2).map(tool=>{
  const target=tool.title?.trim().replace(/\s+/g,' ');
  if(tool.kind==='execute'&&target&&/^go test(?: |$)/.test(target)){
   return t('chat.workbenchGoTests')+(target.length>7?' · '+target.slice(8):'');
  }
  return target&&target!==t(tool.label)?t('chat.workbenchActionTarget',{action:t(tool.label),target}):t(tool.label);
 }).join(' · ');
}

export function WorkerSpinner({label}:{label?:string}={}){
 const {t}=useI18n();
 return <span className="worker-spinner" role="img" aria-label={label??t('chat.statusInProgress')}>
  <CircleNotchIcon size={14} weight="bold" aria-hidden="true"/>
 </span>;
}

function ToolStatus({status}:{status?:string}){
 const {t}=useI18n();
 if(workerItemActive(status))return <WorkerSpinner/>;
 switch(status){
  case 'failed':return <span className="worker-tool-state">{t('chat.workbenchActionFailed')}</span>;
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

export function WorkerTools({rows,report,onInteract,historic=false}:{rows:WorkerMessage[];report:(value:string)=>void;onInteract:()=>void;historic?:boolean}){
 const {t}=useI18n();
 const running=rows.some(row=>workerItemActive(row.status));
 const tools=rows.map(toolPresentation);
 const heading=toolGroupHeading(tools,t);
 const partial=rows.some(row=>row.incomplete);
 const count=!historic&&isWorkerInvocation(rows[0])?t(partial?'chat.workbenchLoadedToolCount':'chat.workbenchToolCount',{count:rows.length}):'';
 const GroupIcon=tools.every(tool=>tool.kind===tools[0].kind)?tools[0].Icon:FolderOpenIcon;
 return <WorkerDisclosure className="worker-tool-group" defaultOpen={running&&!historic} lazy={historic} onInteract={onInteract} title={heading}
  label={<><GroupIcon size={15} aria-hidden="true"/><span className="worker-group-label">{heading}</span>
  {count&&<span className="worker-group-count">{count}</span>}{running&&<WorkerSpinner/>}</>}>
  <div className="worker-tool-rows">{rows.map((row,index)=>{
   const item=row.tool!,data=item.workerTool,{kind,title,detail,label,Icon}=tools[index];
   const output=data?.output||item.details||item.text;
   const name=title?`${t(label)} · ${title}`:t(label);
   const description=<><Icon size={15} aria-hidden="true"/>
    <span className="worker-tool-title" data-code={kind==='execute'||kind==='terminal'||undefined}>{title||t(label)}</span>
    {title&&<span className="worker-sr-only">{t(label)}</span>}<ToolStatus status={row.status}/></>;
   const tooltip=detail&&detail!==title?`${t(label)} · ${detail}`:name;
   if(!output&&!data?.diffs?.length&&!data?.plan?.length&&!row.artifacts.length&&!data?.exitCode)
    return <div className="worker-tool-summary" title={tooltip} key={row.id} data-worker-message={row.id}>{description}</div>;
   return <WorkerDisclosure key={row.id} itemId={row.id} title={tooltip} label={description}
    className="worker-tool-details" lazy onInteract={onInteract}>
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
     {!!data?.exitCode&&<p className="worker-exit-code">{t('chat.workbenchExitCode',{code:data.exitCode})}</p>}
     {!!row.artifacts.length&&<div className="artifacts">{row.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
    </div>
   </WorkerDisclosure>;
  })}</div>
 </WorkerDisclosure>;
}
