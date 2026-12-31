import {createContext,useContext,useEffect,useLayoutEffect,useRef,useId,useState,type ReactNode} from 'react';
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
import {useImageURL} from './MediaMessage';
import {isPreviewImageName,isLocalChatFile} from './message-url';
import type {Artifact,WorkerDiff} from './backend/contract';
import type {MessageKey} from './i18n/catalogs';
import {CopyText} from './MessageContent';
import {commandSummary,workerCommandText} from './worker-command';
import {desktop} from './desktop';
import {isWebSurface} from './transport';
import {documentAction} from './document-format';
import {ArtifactLink} from './ArtifactLink';
import {workerInvocationKind,workerItemActive,type WorkerMessage} from './worker-messages';
import {workerRunSummary,targetedActions,isTargetedAction,workerActionState,workerToolActionKind,workerToolGroupActionKinds,workerToolGroupSummary,type WorkerToolActionKind} from './worker-turn-presentation';

export function WorkerDisclosure({label,afterCaret,belowLabel,children,className,defaultOpen=false,open:controlledOpen,onToggle,keepOpenOnChild=false,onInteract,name,title,description,lazy=false,itemId,state}:{
 label:ReactNode;afterCaret?:ReactNode;belowLabel?:ReactNode;children:ReactNode|((open:boolean)=>ReactNode);className:string;defaultOpen?:boolean;open?:boolean;onToggle?:(next:boolean)=>void;keepOpenOnChild?:boolean;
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
  {belowLabel}
  <div id={id} hidden={!open&&typeof children!=='function'} onClickCapture={event=>{
   // Inspecting output can keep the turn visible, never the tool group.
   if(keepOpenOnChild&&event.target instanceof Element&&event.target.closest('.worker-disclosure[aria-expanded="false"]'))toggle(true);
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
 image:{label:'chat.workbenchRead',Icon:ImageSquareIcon},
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
  case 'declined':case 'rejected':return <span className="worker-tool-state">{t('chat.workbenchCommandDeclined')}</span>;
  case 'cancelled':case 'canceled':case 'interrupted':case 'stopped':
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

type ShellDetail={command:string;actions:ReactNode};

function ShellTranscript({command,actions,output,children}:ShellDetail&{output?:string;children:ReactNode}){
 const {t}=useI18n();
 const id=useId();
 const original=useRef<HTMLPreElement>(null);
 const transcript=useRef<HTMLDivElement>(null);
 const [long,setLong]=useState(false);
 const [expanded,setExpanded]=useState(false);
 const hasOutput=!!output;
 useLayoutEffect(()=>{
  if(!hasOutput)return;
  const node=original.current!;
  const measure=()=>{
   // scrollHeight includes the lines hidden by the two-line clamp.
   if(node.clientWidth)setLong(node.scrollHeight>2*parseFloat(getComputedStyle(node).lineHeight)+1);
  };
  measure();
  const observer=new ResizeObserver(measure);
  observer.observe(node);
  return ()=>observer.disconnect();
 },[hasOutput,command]);
 return <>
  <div className="worker-command-heading" data-shell>
   {hasOutput&&long?<button type="button" className="worker-command-toggle" aria-expanded={expanded} aria-controls={id}
    aria-label={t(expanded?'chat.workbenchCollapseCommand':'chat.workbenchExpandCommand')}
    onClick={()=>{transcript.current!.scrollTop=0;setExpanded(!expanded)}}>
    Shell<CaretRightIcon size={12} aria-hidden="true"/>
   </button>:<span>Shell</span>}
   {actions}
  </div>
  {children}
  <div ref={transcript} className="worker-shell-transcript" role="region" aria-label="Shell" tabIndex={0}>
   <pre ref={original} id={id} className="worker-command-original" data-folded={hasOutput&&!expanded||undefined}>{command}</pre>
   {output&&<pre className="worker-tool-output" aria-label={t('chat.workbenchTerminal')}>{output}</pre>}
  </div>
 </>;
}

function ToolPayload({row,isCode,observing,report,children,shell}:{
 row:WorkerMessage;shell?:ShellDetail;isCode:boolean;observing:boolean;report:(value:string)=>void;children?:ReactNode;
}){
 const {t}=useI18n();
 const item=row.tool!,data=item.workerTool;
 const output=data?.output||item.details||item.text;
 return <div className="worker-tool-payload">
  {data?.plan?.map((entry,index)=><div key={index} className="worker-plan-step"><span>{entry.text}</span><ToolStatus status={entry.status} observing={observing}/></div>)}
  {shell?<ShellTranscript {...shell} output={output}>{children}</ShellTranscript>:<>
   {children}
   {output&&<ToolOutput output={output} label={t(isCode?'chat.workbenchTerminal':'chat.workbenchOutput')}/>}
  </>}
  {!!row.artifacts.length&&<div className="artifacts">{row.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
 </div>;
}

type ToolRowProps={row:WorkerMessage;observing:boolean;report:(value:string)=>void;onInteract:()=>void};

function EditFiles({row,diffs,observing,report,onInteract,open,onToggle}:{diffs:WorkerDiff[]}&ToolRowProps&DisclosureState){
 const {t,number}=useI18n();
 const {tense}=workerActionState(row,'edit');
 const action=t(tense==='neutral'?'chat.workbenchEdit':targetedActions.edit[tense]);
 const item=row.tool!,data=item.workerTool!;
 const singleFile=diffs.length===1;
 const hasOperationDetails=!!(data.output||item.details||item.text||data.plan?.length||row.artifacts.length);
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
    open={singleFile?open:undefined} onToggle={singleFile?onToggle:undefined}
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

type DisclosureState={open?:boolean;onToggle?:(next:boolean)=>void};

function ActivityRow({row,kind,command,observing,report,onInteract,open,onToggle}:ToolRowProps&DisclosureState&{
 kind: keyof typeof targetedActions|'execute';command?:string;
}){
 const {t}=useI18n();
 const item=row.tool!,data=item.workerTool;
 const state=workerActionState(row,kind);
 const {Icon,label}=actionMeta[kind];
 const action=kind!=='execute'?targetedActions[kind]:undefined;
 const verb=action?(state.tense==='neutral'?label:action[state.tense]):state.label;
 const file=kind==='read'&&state.tense==='done'&&!isWebSurface()?data?.readFile:undefined;
 const summary=action?file?.name||item.activity?.target||data?.title:command
  ?data?.commandTruncated?command:commandSummary(command)
  :data?.title;
 const result=action&&state.failed?'chat.workbenchActionFailed'
  :action&&state.tense==='live'?'chat.statusInProgress':state.result;
 const description=<>
  <Icon size={15} aria-hidden="true"/>
  {summary&&verb&&<span className="worker-tool-action">{t(verb)}</span>}
  {file?<button type="button" className="worker-tool-title worker-read-link" title={file.path}
   onClick={()=>{onInteract();const method=documentAction(file.name,false);
    void desktop(method,file.id).catch(()=>report(t(method==='OpenHTMLDocument'?'chat.browserOpenFailed':'chat.artifactUnavailable')));}}>
   {file.name}
  </button>:<span className="worker-tool-title">{summary||workerToolGroupSummary([row],t)}</span>}
  {state.failed?<span className="worker-tool-state">{t(result)}</span>
   :<ToolStatus status={row.status} observing={observing}/>}
 </>;
 if(action&&kind!=='edit'&&!data?.diffs?.length)return <div data-worker-message={row.id} className="worker-read-row">
  <div className="worker-tool-summary">{description}
  </div>
  {!!row.artifacts.length&&<div className="artifacts">{row.artifacts.map(file=><ArtifactLink key={file.id} file={file} report={report}/>)}</div>}
 </div>;
 const title=command?undefined:data?.title||summary;
 const showExitCode=state.exitCode!=null&&(!command||state.phase!=='success'||state.exitCode!==0);
 const originalTitle=action&&data?.title!==summary?data?.title:undefined;
 if(action&&!originalTitle&&!data?.output&&!item.details&&!item.text&&!data?.diffs?.length&&
    !data?.plan?.length&&!row.artifacts.length&&state.tense!=='neutral')
  return <div className="worker-tool-summary" title={title} data-worker-message={row.id}>{description}</div>;
 const actions=<>
  <span className="worker-command-result" data-failed={state.failed}>
   <span>{t(result)}</span>
   {showExitCode&&<span>{t('chat.workbenchExitCode',{code:state.exitCode})}</span>}
  </span>
  {command&&!data?.commandTruncated&&<CopyText text={command} label={t('chat.workbenchCopyCommand')} report={report}/>}
 </>;
 return <WorkerDisclosure className="worker-tool-details worker-command" itemId={row.id} title={title}
  open={open} onToggle={onToggle} lazy onInteract={onInteract} label={description}>
  <ToolPayload row={row} observing={observing} shell={command?{command,actions}:undefined} isCode={!action} report={report}>
   {!command&&<div className="worker-command-heading">
    <span>{action?t(action.heading):t('chat.workbenchTerminal')}</span>
    {actions}
   </div>}
   {originalTitle&&<div className="worker-diff-note">{originalTitle}</div>}
   {data?.diffs?.map((diff,index)=><DiffPreview diff={diff} key={index}/>)}
  </ToolPayload>
 </WorkerDisclosure>;
}

function ToolRow(props:ToolRowProps&DisclosureState){
 const {row,observing,report,onInteract}=props;
 const {t}=useI18n();
 const item=row.tool!,data=item.workerTool;
 const runtime=useContext(WorkerToolRuntime);
 const kind=workerToolActionKind(row,runtime);
 if(kind==='edit'&&data?.diffs?.length)
  return <EditFiles {...props} diffs={data.diffs}/>;
 if(kind==='execute'||isTargetedAction(kind))
  return <ActivityRow {...props} kind={kind} command={kind==='execute'?workerCommandText(row,runtime):undefined}/>;
 const script=kind==='script'?data?.caelis:undefined;
 const isCode=!!script;
 const target=item.activity?.target;
 let title=(kind==='image'?target:undefined)||data?.title||target;
 if(kind==='task'&&data?.caelis)title=t(taskActions[data.caelis.action]);
 if(script)title=script.file||script.code?.trim().split('\n',1)[0];
 const showAction=!!script&&!!title||!!target&&kind==='image';
 const {label,Icon}=actionMeta[kind];
 const action=t(kind==='image'&&workerInvocationKind(row)==='image'?'chat.workbenchViewed':label);
 const description=<><Icon size={15} aria-hidden="true"/>
  {showAction&&<span className="worker-tool-action">{action}</span>}
  <span className="worker-tool-title" data-code={isCode||undefined}>{title||action}</span>
  {title&&!showAction&&<span className="worker-sr-only">{action}</span>}<ToolStatus status={row.status} observing={observing}/></>;
 const name=data?.title||title;
 const tooltip=name?`${action} · ${name}`:action;
 if(!script?.code&&!data?.output&&!item.details&&!item.text&&!data?.diffs?.length&&!data?.plan?.length&&!row.artifacts.length)
  return <div className="worker-tool-summary" title={tooltip} data-worker-message={row.id}>{description}</div>;
 return <WorkerDisclosure open={props.open} onToggle={props.onToggle} itemId={row.id} title={tooltip} label={description} className="worker-tool-details" lazy onInteract={onInteract}>
  <ToolPayload row={row} observing={observing} isCode={isCode} report={report}>
   {script?.code&&<ToolOutput label={action} output={script.code}/>}
   {data?.diffs?.map((diff,index)=><DiffPreview diff={diff} key={index}/>)}
  </ToolPayload>
 </WorkerDisclosure>;
}

function ImageFile({file}:{file:Artifact}){
 const slot=useRef<HTMLSpanElement>(null);
 const [visible,setVisible]=useState(false);
 useEffect(()=>{
  const observer=new IntersectionObserver(entries=>{
   if(entries.some(entry=>entry.isIntersecting)){
    observer.disconnect();
    setVisible(true);
   }
  });
  observer.observe(slot.current!);
  return ()=>observer.disconnect();
 },[]);
 const image=useImageURL('media',file.id,true,visible);
 if(visible&&image.failed)return null;
 return <span className="worker-image-slot" ref={slot}>
  {image.url&&<ArtifactLink file={file} label={<img src={image.url} alt={file.name} onError={image.fail}/>}/>}
 </span>;
}

// Worker handles can refer to a mutable path. Show linked files once per
// handle, separate from the ordered record of individual view operations.
function ImageFiles({rows}:{rows:WorkerMessage[]}){
 const {t}=useI18n();
 const files=new Map<string,Artifact>();
 for(const row of rows){
  if(workerInvocationKind(row)!=='image')continue;
  for(const file of row.artifacts){
   if(file.id&&!isLocalChatFile(file.id)&&isPreviewImageName(file.name)&&file.name===row.tool?.activity?.target)
    files.set(file.id,file);
  }
 }
 if(!files.size)return null;
 return <div className="worker-image-files" role="group" aria-label={t('chat.workbenchImageFiles')}>
  {[...files.values()].map(file=><ImageFile key={file.id} file={file}/>)}
 </div>;
}

export function WorkerTools({rows,report,onInteract,observing=false,running,open,onToggleGroup}:{
 rows:WorkerMessage[];report:(value:string)=>void;onInteract:()=>void;observing?:boolean;
 running:boolean;open:boolean;onToggleGroup:(next:boolean)=>void;
}){
 const {t}=useI18n();
 const runtime=useContext(WorkerToolRuntime);
 const [firstOpen,setFirstOpen]=useState(false);
 const actionKinds=workerToolGroupActionKinds(rows,runtime);
 const props={report,onInteract,observing};
 const activity=actionKinds.every(kind=>kind==='execute'||isTargetedAction(kind));
 // When a single command grows into a run, keep its inspected output visible.
 const first=<ToolRow key={rows[0].id} row={rows[0]} {...props} open={firstOpen} onToggle={next=>{
  setFirstOpen(next);
  if(rows.length===1&&activity)onToggleGroup(next);
 }}/>;
 if(rows.length===1&&activity&&(rows[0].tool?.workerTool?.diffs?.length??0)<=1)return first;
 const images=actionKinds.includes('image');
 const heading=rows.length>1||workerInvocationKind(rows[0])==='image'?workerRunSummary(rows,t):workerToolGroupSummary(rows,t,runtime);
 const GroupIcon=actionKinds.length===1?actionMeta[actionKinds[0]].Icon:WrenchIcon;
 if(rows.length===1&&actionKinds[0]==='compact'){
  const row=rows[0];
  return <div className="worker-tool-group worker-tool-summary" data-worker-message={row.id}>
   <GroupIcon size={15} aria-hidden="true"/><span className="worker-group-label">{heading}</span>
   <ToolStatus status={row.status} observing={observing}/>
  </div>;
 }
 return <WorkerDisclosure className={activity?'worker-tool-group worker-command-group':images?'worker-tool-group worker-images':'worker-tool-group'}
  belowLabel={images&&<ImageFiles rows={rows}/>}
  open={open} onToggle={onToggleGroup}
  lazy onInteract={onInteract}
  label={<><GroupIcon size={15} aria-hidden="true"/><span className="worker-group-label">{heading}</span>
  {running?observing&&<WorkerSpinner/>:rows.length===1&&<ToolStatus status={rows[0].status} observing={false}/>}</>}>
  <div className="worker-tool-rows">
   {first}
   {rows.slice(1).map(row=><ToolRow key={row.id} row={row} {...props}/>)}
  </div>
 </WorkerDisclosure>;
}
