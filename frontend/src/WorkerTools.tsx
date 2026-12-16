import {createContext,useContext,useId,useState,type ReactNode} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {CodeIcon} from '@phosphor-icons/react/dist/csr/Code';
import {CircleNotchIcon} from '@phosphor-icons/react/dist/csr/CircleNotch';
import {FileTextIcon} from '@phosphor-icons/react/dist/csr/FileText';
import {FolderOpenIcon} from '@phosphor-icons/react/dist/csr/FolderOpen';
import {ImageSquareIcon} from '@phosphor-icons/react/dist/csr/ImageSquare';
import {ListChecksIcon} from '@phosphor-icons/react/dist/csr/ListChecks';
import {MagnifyingGlassIcon} from '@phosphor-icons/react/dist/csr/MagnifyingGlass';
import {PencilSimpleIcon} from '@phosphor-icons/react/dist/csr/PencilSimple';
import {TerminalWindowIcon} from '@phosphor-icons/react/dist/csr/TerminalWindow';
import {WrenchIcon} from '@phosphor-icons/react/dist/csr/Wrench';
import {useI18n} from './i18n';
import type {WorkerDiff} from './backend/contract';
import type {MessageKey} from './i18n/catalogs';
import {CopyText} from './MessageContent';
import {commandState,commandSummary,workerCommandText} from './worker-command';
import {ArtifactLink} from './ArtifactLink';
import {workerInvocationKind,workerItemActive,type WorkerMessage} from './worker-messages';
import {workerToolActionKind,workerToolGroupActionKinds,workerToolGroupSummary,type WorkerToolActionKind} from './worker-turn-presentation';

export function WorkerDisclosure({label,afterCaret,children,className,defaultOpen=false,open:controlledOpen,onToggle,onInteract,name,title,description,lazy=false,itemId,state}:{
 label:ReactNode;afterCaret?:ReactNode;children:ReactNode|((open:boolean)=>ReactNode);className:string;defaultOpen?:boolean;open?:boolean;onToggle?:(next:boolean)=>void;
 onInteract:()=>void;name?:string;title?:string;description?:string;lazy?:boolean;itemId?:string;state?:string;
}){
 const id=useId();
 const [manual,setManual]=useState<boolean>();
 const [opened,setOpened]=useState(Boolean(controlledOpen??defaultOpen));
 const open=controlledOpen??manual??defaultOpen;
 const toggle=(next:boolean)=>{
  if(next&&!opened)setOpened(true);
  if(onToggle)onToggle(next);
  else setManual(next);
 };
 return <div className={className} data-open={open||undefined} data-state={state} data-worker-message={itemId}>
  <button type="button" className="worker-disclosure" aria-label={name} aria-description={description} title={title} aria-expanded={open} aria-controls={id}
   onClick={()=>{onInteract();toggle(!open)}}>
   {label}<CaretRightIcon className="worker-caret" size={13} aria-hidden="true"/>{afterCaret}
  </button>
  <div id={id} hidden={!open&&typeof children!=='function'} onClickCapture={event=>{
   // Opening a nested output keeps its ancestors visible when work completes.
   if(event.target instanceof Element&&event.target.closest('.worker-disclosure[aria-expanded="false"]'))toggle(true);
  }}>{typeof children==='function'?children(open):(!lazy||open||opened)&&children}</div>
 </div>;
}

export const WorkerToolRuntime=createContext<string|undefined>(undefined);

const taskActions:Record<string,MessageKey>={
 wait:'chat.workbenchTaskWait',read:'chat.workbenchTaskRead',
 write:'chat.workbenchTaskWrite',cancel:'chat.workbenchTaskCancel',
};

const actionMeta:Record<WorkerToolActionKind,{label:MessageKey;Icon:typeof FileTextIcon}>={
 read:{label:'chat.workbenchRead',Icon:FileTextIcon},
 edit:{label:'chat.workbenchEdit',Icon:PencilSimpleIcon},
 execute:{label:'chat.workbenchExecute',Icon:TerminalWindowIcon},
 search:{label:'chat.workbenchSearch',Icon:MagnifyingGlassIcon},
 list:{label:'chat.workbenchList',Icon:FolderOpenIcon},
 web:{label:'chat.workbenchSearch',Icon:MagnifyingGlassIcon},
 fetch:{label:'chat.workbenchRead',Icon:FileTextIcon},
 delegate:{label:'chat.workbenchTool',Icon:WrenchIcon},
 image:{label:'chat.workbenchRead',Icon:FileTextIcon},
 plan:{label:'chat.workbenchPlan',Icon:ListChecksIcon},
 script:{label:'chat.workbenchScript',Icon:CodeIcon},
 task:{label:'chat.taskTitle',Icon:ListChecksIcon},
 compact:{label:'chat.workbenchTool',Icon:FolderOpenIcon},
 other:{label:'chat.workbenchTool',Icon:WrenchIcon},
};

export function WorkerSpinner({label}:{label?:string}={}){
 const {t}=useI18n();
 return <span className="worker-spinner" role="img" aria-label={label??t('chat.statusInProgress')}>
  <CircleNotchIcon size={14} weight="bold" aria-hidden="true"/>
 </span>;
}

function ToolStatus({status,observing}:{status?:string;observing:boolean}){
 const {t}=useI18n();
 if(workerItemActive(status))return observing?<WorkerSpinner/>:null;
 switch(status){
  case 'failed':return <span className="worker-tool-state">{t('chat.workbenchActionFailed')}</span>;
  case 'cancelled':case 'canceled':case 'interrupted':
   return <span className="worker-tool-state">{t('chat.statusInterrupted')}</span>;
  default:return null;
 }
}

function ToolOutput({output,label}:{output:string;label:string}){
 return <div className="worker-log-frame">
  <pre className="worker-tool-output" aria-label={label} tabIndex={0}>{output}</pre>
 </div>;
}

function DiffPreview({diff,showPath=true}:{diff:WorkerDiff;showPath?:boolean}){
 const {t}=useI18n();
 const hasContent=!!diff.patch||diff.before!=null||diff.after!=null;
 let inHunk=false;
 return <figure className="worker-diff">
  {showPath&&diff.path&&<figcaption>{diff.path}</figcaption>}
  {diff.patch?<pre tabIndex={0}>{diff.patch.split('\n').map((line,n)=>{
   if(line.startsWith('@@ '))inHunk=true;
   const change=line.startsWith('+')&&(inHunk||!line.startsWith('+++'))?'add':
    line.startsWith('-')&&(inHunk||!line.startsWith('---'))?'remove':undefined;
   return <span key={n} data-change={change}>{line}{'\n'}</span>;
  })}</pre>:hasContent&&<pre tabIndex={0}>
   {diff.before!=null&&<span data-change="remove">− {diff.before}</span>}
   {diff.after!=null&&<span data-change="add">+ {diff.after}</span>}
  </pre>}
  {(!hasContent||diff.truncated)&&<p className="worker-diff-note">{t(hasContent?'chat.workbenchDiffTruncated':'chat.workbenchDiffUnavailable')}</p>}
 </figure>;
}

function ToolPayload({row,isCode,observing,report,children,command=false}:{command?:boolean;row:WorkerMessage;isCode:boolean;observing:boolean;report:(value:string)=>void;children?:ReactNode}){
 const {t}=useI18n();
 const item=row.tool!,data=item.workerTool;
 const output=data?.output||item.details||item.text;
 return <div className="worker-tool-payload">
  {data?.plan?.map((entry,index)=><div key={index} className="worker-plan-step"><span>{entry.text}</span><ToolStatus status={entry.status} observing={observing}/></div>)}
  {children}
  {output&&<ToolOutput output={output} label={t(isCode?'chat.workbenchTerminal':'chat.workbenchOutput')}/>}
  {!command&&!!data?.exitCode&&<p className="worker-exit-code">{t('chat.workbenchExitCode',{code:data.exitCode})}</p>}
  {!!row.artifacts.length&&<div className="artifacts">{row.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
 </div>;
}

type ToolRowProps={row:WorkerMessage;observing:boolean;report:(value:string)=>void;onInteract:()=>void};

function EditFiles({row,diffs,observing,report,onInteract}:{diffs:WorkerDiff[]}&ToolRowProps){
 const {t,number}=useI18n();
 const action=t('chat.workbenchEdit');
 const item=row.tool!,data=item.workerTool!;
 const singleFile=diffs.length===1;
 const hasOperationDetails=!!(data.output||item.details||item.text||data.plan?.length||data.exitCode||row.artifacts.length);
 const occurrences=new Map<string,number>();
 return <div data-worker-message={row.id}>
  {diffs.map((diff,index)=>{
   const path=diff.pathKey||diff.path;
   const occurrence=occurrences.get(path)??0;
   occurrences.set(path,occurrence+1);
   const filename=diff.path.split(/[/\\]/).at(-1);
   const stats=diff.stats&&<span className="worker-diff-stats">
    <span data-change="add">+{number(diff.stats.added)}</span>
    <span data-change="remove">−{number(diff.stats.removed)}</span>
   </span>;
   const preview=<DiffPreview diff={diff} showPath={false}/>;
   return <WorkerDisclosure key={JSON.stringify([path,occurrence])} title={diff.path||action}
    description={diff.path===filename?undefined:diff.path} className="worker-tool-details"
    lazy onInteract={onInteract} afterCaret={stats} label={<>
     <PencilSimpleIcon size={15} aria-hidden="true"/>
     <span className="worker-tool-action">{action}</span>
     {filename&&<span className="worker-tool-title">{filename}</span>}
     {index===0&&<ToolStatus status={row.status} observing={observing}/>}
    </>}>
    {singleFile
     ?<ToolPayload row={row} observing={observing} isCode={false} report={report}>{preview}</ToolPayload>
     :<div className="worker-tool-payload">{preview}</div>}
   </WorkerDisclosure>;
  })}
  {!singleFile&&hasOperationDetails&&<ToolPayload row={row} observing={observing} isCode={false} report={report}/>}
 </div>;
}

function CommandRow({row,observing,report,onInteract,open,onToggle}:ToolRowProps&{open?:boolean;onToggle?:(next:boolean)=>void}){
 const {t}=useI18n();
 const runtime=useContext(WorkerToolRuntime);
 const item=row.tool!,data=item.workerTool;
 const command=workerCommandText(row,runtime);
 const state=commandState(row.status,data?.exitCode);
 const kind=workerToolActionKind(row,runtime);
 const target=item.activity?.target;
 const summary=target&&(kind==='read'||kind==='search'||kind==='list')
  ?t('chat.workbenchActionTarget',{action:t(actionMeta[kind].label),target})
  :command?(data?.commandTruncated?command:commandSummary(command)):data?.title||target||t(actionMeta[kind].label);
 return <WorkerDisclosure className="worker-tool-details worker-command" itemId={row.id} title={command?undefined:summary}
  open={open} onToggle={onToggle} lazy onInteract={onInteract} label={<>
   <TerminalWindowIcon size={15} aria-hidden="true"/>
   {state.label&&<span className="worker-tool-action">{t(state.label)}</span>}
   <span className="worker-tool-title">{summary}</span>
   {observing&&workerItemActive(row.status)&&!state.failed&&<WorkerSpinner/>}
  </>}>
  <ToolPayload row={row} observing={observing} isCode report={report} command>
   <div className="worker-command-heading">
    {command?'Shell':t('chat.workbenchTerminal')}
    <span className="worker-command-result" data-failed={state.failed}>
     <span>{t(state.result)}</span>
     {data?.exitCode!=null&&<span>{t('chat.workbenchExitCode',{code:data.exitCode})}</span>}
    </span>
   </div>
   {command&&<div className="worker-command-line">
    <pre className="worker-command-original" tabIndex={0}>{command}</pre>
    {!data?.commandTruncated&&<CopyText text={command} label={t('chat.workbenchCopyCommand')} report={report}/>}
   </div>}
  </ToolPayload>
 </WorkerDisclosure>;
}

type ToolGroupProps=Omit<ToolRowProps,'row'>&{rows:WorkerMessage[]};

function CommandGroup({rows,...props}:ToolGroupProps){
 const {t}=useI18n();
 // Keep an inspected single command open when another command streams in.
 const [firstOpen,setFirstOpen]=useState(false);
 const [groupOpen,setGroupOpen]=useState(false);
 const first=<CommandRow key={rows[0].id} row={rows[0]} {...props} open={firstOpen} onToggle={next=>{
  setFirstOpen(next);
  if(rows.length===1)setGroupOpen(next);
 }}/>;
 if(rows.length===1)return first;
 const labels=rows.map(row=>commandState(row.status,row.tool?.workerTool?.exitCode).label);
 const running=labels.includes('chat.workbenchCommandRunning');
 const label=running?'chat.workbenchCommandRunning':labels.every(Boolean)?'chat.workbenchCommandRan':undefined;
 const kinds=workerToolGroupActionKinds(rows).filter(kind=>kind!=='execute');
 const actions=kinds.map(kind=>t(actionMeta[kind].label)).join(t('chat.workbenchActionSeparator'));
 return <WorkerDisclosure className="worker-tool-group worker-command-group" open={groupOpen} onToggle={setGroupOpen} lazy onInteract={props.onInteract}
  label={<><TerminalWindowIcon size={15} aria-hidden="true"/>
   {label&&<span className="worker-tool-action">{t(label)}</span>}
   <span className="worker-group-label">{t('chat.workbenchCommands',{count:rows.length})}{actions&&' · '+actions}</span>
   {props.observing&&running&&<WorkerSpinner/>}</>}>
  <div className="worker-tool-rows">
   {first}
   {rows.slice(1).map(row=><CommandRow key={row.id} row={row} {...props}/>)}
  </div>
 </WorkerDisclosure>;
}

function ToolRow({row,observing,report,onInteract}:ToolRowProps){
 const {t}=useI18n();
 const item=row.tool!,data=item.workerTool;
 const runtime=useContext(WorkerToolRuntime);
 const kind=workerToolActionKind(row,runtime);
 if(workerInvocationKind(row)==='execution')return <CommandRow row={row} observing={observing} report={report} onInteract={onInteract}/>;
 if(kind==='edit'&&data?.diffs?.length)
  return <EditFiles row={row} observing={observing} diffs={data.diffs} report={report} onInteract={onInteract}/>;
 const script=kind==='script'?data?.caelis:undefined;
 const isCode=!!script||kind==='execute'||(data?.kind||item.activity?.kind)==='terminal';
 const target=item.activity?.target;
 const preferTarget=kind==='read'||kind==='edit'||kind==='image'||kind==='list'||kind==='search';
 let title=(preferTarget?target:undefined)||data?.title||target;
 if(kind==='task'&&data?.caelis)title=t(taskActions[data.caelis.action]);
 if(script)title=script.file||script.code?.trim().split('\n',1)[0];
 const showAction=!!script&&!!title||!!target&&(kind==='read'||kind==='image'||kind==='edit');
 const {label,Icon}=actionMeta[kind];
 const action=t(label);
 const description=<><Icon size={15} aria-hidden="true"/>
  {showAction&&<span className="worker-tool-action">{action}</span>}
  <span className="worker-tool-title" data-code={isCode||undefined}>{title||action}</span>
  {title&&!showAction&&<span className="worker-sr-only">{action}</span>}<ToolStatus status={row.status} observing={observing}/></>;
 const name=data?.title||title;
 const tooltip=name?`${action} · ${name}`:action;
 if(!script?.code&&!data?.output&&!item.details&&!item.text&&!data?.diffs?.length&&!data?.plan?.length&&!row.artifacts.length&&!data?.exitCode)
  return <div className="worker-tool-summary" title={tooltip} data-worker-message={row.id}>{description}</div>;
 return <WorkerDisclosure itemId={row.id} title={tooltip} label={description} className="worker-tool-details" lazy onInteract={onInteract}>
  <ToolPayload row={row} observing={observing} isCode={isCode} report={report}>
   {script?.code&&<ToolOutput label={action} output={script.code}/>}
   {data?.diffs?.map((diff,index)=><DiffPreview diff={diff} key={index}/>)}
  </ToolPayload>
 </WorkerDisclosure>;
}

export function WorkerTools({rows,report,onInteract,observing=false}:{rows:WorkerMessage[];report:(value:string)=>void;onInteract:()=>void;observing?:boolean}){
 const {t}=useI18n();
 const running=rows.some(row=>workerItemActive(row.status));
 const runtime=useContext(WorkerToolRuntime);
 const group=workerInvocationKind(rows[0]);
 if(group==='command'||group==='execution'&&rows.every(row=>workerInvocationKind(row)==='execution'))return <CommandGroup rows={rows} observing={observing} report={report} onInteract={onInteract}/>;
 if(group==='image'){
  const names=rows.map(row=>row.tool?.activity?.target||row.tool?.workerTool?.title).filter(Boolean).join('\n');
  const files=rows.flatMap(row=>row.artifacts.map(file=>
   <ArtifactLink key={JSON.stringify([row.id,file.id])} file={file} label={file.name}/>));
  return <div className="worker-tool-summary worker-images" data-worker-message={rows[0].id} title={names||undefined}>
   <ImageSquareIcon size={15} aria-hidden="true"/>
   <span className="worker-group-label">{t('chat.workbenchImages',{count:rows.length})}</span>
   {!!files.length&&<span className="worker-image-files">{files}</span>}
  </div>;
 }
 const actionKinds=workerToolGroupActionKinds(rows,runtime);
 const heading=workerToolGroupSummary(rows,t,runtime);
 const GroupIcon=actionKinds.length===1?actionMeta[actionKinds[0]].Icon:WrenchIcon;
 if(rows.length===1&&actionKinds[0]==='compact'){
  const row=rows[0];
  return <div className="worker-tool-group worker-tool-summary" data-worker-message={row.id}>
   <GroupIcon size={15} aria-hidden="true"/><span className="worker-group-label">{heading}</span>
   <ToolStatus status={row.status} observing={observing}/>
  </div>;
 }
 return <WorkerDisclosure className="worker-tool-group" defaultOpen={false} lazy onInteract={onInteract}
  label={<><GroupIcon size={15} aria-hidden="true"/><span className="worker-group-label">{heading}</span>
  {observing&&running&&<WorkerSpinner/>}</>}>
  <div className="worker-tool-rows">{rows.map(row=><ToolRow key={row.id} row={row} observing={observing} report={report} onInteract={onInteract}/>)}</div>
 </WorkerDisclosure>;
}
