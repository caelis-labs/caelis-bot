import {useEffect, useRef, useState} from 'react';
import {CheckCircleIcon} from '@phosphor-icons/react/dist/csr/CheckCircle';
import {CircleIcon} from '@phosphor-icons/react/dist/csr/Circle';
import {PauseCircleIcon} from '@phosphor-icons/react/dist/csr/PauseCircle';
import {WarningCircleIcon} from '@phosphor-icons/react/dist/csr/WarningCircle';
import {desktop} from './desktop';
import {useI18n} from './i18n';
import type {MessageKey} from './i18n/catalogs';
import {preserveTaskOrder} from './windows-task-order';
import {taskCardAtPoint, taskCardFrames, taskCardStride} from './windows-task-layout';
import type {TaskLayout} from './windows-task-layout';

type Task = {id:string; prompt:string; status:string; targetLabel?:string};
type DockLayout = TaskLayout & {left:number; top:number; prompt:{left:number; top:number; width:number; height:number}};

const running = (status:string) => ['pending','working','running','inProgress','starting','sending','interrupting'].includes(status);
const approval = (status:string) => ['approval','waiting_approval','awaiting_approval'].includes(status);
function statusLabel(status:string):MessageKey {
  if (running(status)) return 'native.taskRunning';
  if (approval(status)) return 'native.taskApproval';
  switch (status) {
    case 'completed': return 'native.taskFinished';
    case 'unknown': case 'unconfirmed': return 'native.taskUnknown';
    case 'unavailable': return 'native.taskUnavailable';
    case 'failed': return 'native.taskFailed';
    case 'interrupted': return 'native.taskInterrupted';
    default: return 'native.taskIdle';
  }
}
function TaskStatus({status}:{status:string}) {
  if (running(status)) return <span className="task-pill-spinner" aria-hidden="true"/>;
  if (status==='completed') return <CheckCircleIcon weight="fill" aria-hidden="true"/>;
  if (status==='failed' || approval(status)) return <WarningCircleIcon weight={status==='failed'?'fill':'regular'} aria-hidden="true"/>;
  if (status==='interrupted') return <PauseCircleIcon aria-hidden="true"/>;
  return <CircleIcon aria-hidden="true"/>;
}

export function WindowsTaskDock() {
  const {t} = useI18n();
  const [tasks, setTasks] = useState<Task[]>([]);
  const [expanded, setExpanded] = useState(false);
  const [selected, setSelected] = useState('');
  const [layout, setLayout] = useState<DockLayout>({width:248,height:36,reverse:false,left:0,top:0,prompt:{left:0,top:0,width:0,height:0}});
  const [promptID, setPromptID] = useState('');
  const hover = useRef<ReturnType<typeof setTimeout>|null>(null);
  const promptTimer = useRef<ReturnType<typeof setTimeout>|undefined>(undefined);
  const promptBody = useRef<HTMLDivElement>(null);
  const region = useRef(Promise.resolve());
  const hovering = useRef(false);
  const activation = useRef(Promise.resolve());
  const pointerTask = useRef('');

  function cancelHover() {
    if (hover.current) clearTimeout(hover.current);
    hover.current = null;
  }
  function expand(value:boolean) {
    cancelHover();
    void desktop('SetWindowsTaskDockExpanded', value).catch(()=>{});
  }
  function hoverDock(inside:boolean) {
    hovering.current = inside;
    cancelHover();
    clearTimeout(promptTimer.current);
    hover.current = setTimeout(()=>expand(inside), inside ? 160 : 420);
  }
  function showPrompt(id:string) {
    clearTimeout(promptTimer.current);
    if(id===promptID)return;
    setPromptID('');
    if(id)promptTimer.current=setTimeout(()=>setPromptID(id),240);
  }
  useEffect(()=>{
    let active = true, sequence = 0;
    function load() {
      const request = ++sequence;
      void desktop<{tasks:Task[]; expanded:boolean; layout:DockLayout}>('WindowsTaskDockState').then(value=>{
        if (!active || request !== sequence) return;
        setExpanded(value.expanded);
        setLayout(value.layout);
        setTasks(previous=>preserveTaskOrder(previous, value.tasks??[], value.expanded && hovering.current));
        if (!value.expanded) {
          pointerTask.current = '';
          setSelected('');
          clearTimeout(promptTimer.current);
          setPromptID('');
        }
      }).catch(()=>{});
    }
    function escape(event:KeyboardEvent) {
      if (event.key==='Escape') expand(false);
    }
    load();
    window.addEventListener('tasks-changed', load);
    window.addEventListener('keydown', escape);
    return ()=>{
      active = false;
      cancelHover();
      clearTimeout(promptTimer.current);
      window.removeEventListener('tasks-changed', load);
      window.removeEventListener('keydown', escape);
    };
  }, []);

  const prompt=expanded&&layout.prompt?.width?tasks.find(task=>task.id===promptID):undefined;
  const showReader=!!prompt;
  useEffect(()=>{
    region.current=region.current.then(()=>desktop('SetWindowsTaskPromptVisible',showReader)).catch(()=>{});
  },[showReader]);
  useEffect(()=>{if(promptBody.current)promptBody.current.scrollTop=0;},[promptID]);

  function toggleTask(id:string) {
    activation.current=activation.current.then(()=>desktop('ToggleWorkerTask',id)).catch(()=>{});
  }

  if (!expanded) return <button className="windows-task-compact" data-running={tasks.some(task=>running(task.status))}
    onMouseEnter={()=>hoverDock(true)} onMouseLeave={()=>{hovering.current=false;cancelHover();}}
    onFocus={()=>expand(true)} onClick={()=>expand(true)} title={t('native.expandTasks')}
    aria-label={`${t('native.taskBackgroundTitle')} · ${tasks.length}`}>
    <span aria-hidden="true">●</span><span aria-hidden="true">●</span><span aria-hidden="true">●</span>
  </button>;

  const active = Math.max(0,tasks.findIndex(task=>task.id===selected));
  const frames = taskCardFrames(layout,tasks.length);
  // A slight overlap can cover the rim while leaving the text clear.
  const labelsFit = tasks.length<=1 || taskCardStride(layout.height,tasks.length)>=28;
  return <main className="windows-task-dock" aria-label={t('native.taskBackgroundTitle')}
    onMouseEnter={()=>{hovering.current=true;cancelHover();}}
    onMouseLeave={()=>{pointerTask.current='';hoverDock(false);}}
    onPointerMove={event=>{
      if(promptBody.current?.contains(event.target as Node))return;
      // Hit boundaries follow fixed centers, independent of which pill covers
      // the point. The buttons still own their native click targets.
      const bounds = event.currentTarget.getBoundingClientRect();
      const previous = tasks.findIndex(task=>task.id===pointerTask.current);
      const index = taskCardAtPoint(layout,frames,event.clientX-bounds.left-layout.left,event.clientY-bounds.top-layout.top,previous);
      const id=tasks[index]?.id??'';
      if(id===pointerTask.current)return;
      pointerTask.current=id;
      if(id){setSelected(id);showPrompt(id);}
    }}>
    <ol style={{left:layout.left,top:layout.top}}>
      {tasks.map((task,index)=>{
        const title = task.prompt || t('native.taskPromptMissing');
        const state = [t(statusLabel(task.status)), task.targetLabel].filter(Boolean).join(' · ');
        return <li key={task.id} style={{...frames[index],zIndex:tasks.length-Math.abs(index-active)}}>
          <button className="task-pill" data-label={labelsFit || index===active} data-status={task.status}
            title={layout.prompt?.width?undefined:title} aria-label={`${title} · ${state}`}
            onFocus={event=>{setSelected(task.id);if(event.currentTarget.matches(':focus-visible'))showPrompt(task.id);}}
            onClick={()=>toggleTask(task.id)}>
            <TaskStatus status={task.status}/><span className="task-pill-title">{title}</span>
          </button>
        </li>;
      })}
    </ol>
    {prompt&&<div ref={promptBody} className="windows-task-prompt" style={layout.prompt} tabIndex={0}>
      {prompt.prompt || t('native.taskPromptMissing')}
    </div>}
  </main>;
}
