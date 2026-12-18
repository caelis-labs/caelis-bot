import {useId,useRef,useState,type KeyboardEvent} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {CheckIcon} from '@phosphor-icons/react/dist/csr/Check';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import type {Approval,Decision} from './backend/contract';
import {useI18n} from './i18n';
import {backend} from './desktop';
import {SetupButton} from './SetupLoading';
import {decisionNotDispatched,approvalChoice,approvalOperation,approvalResult,approvalText,approvalTitle,onceChoices} from './approval-presentation';

function decisionKeys(event:KeyboardEvent<HTMLElement>) {
 if(event.nativeEvent.isComposing||!['ArrowDown','ArrowUp','ArrowLeft','ArrowRight','Home','End'].includes(event.key))return;
 const buttons=[...event.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
 const current=buttons.indexOf(document.activeElement as HTMLButtonElement);
 if(current<0||!buttons.length)return;
 event.preventDefault();
 const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:['ArrowDown','ArrowRight'].includes(event.key)?(current+1)%buttons.length:(current-1+buttons.length)%buttons.length;
 buttons[next].focus();
}

export function ApprovalPrompt({ value, refresh, onOpenPage, onDismissNotice, disabled, inDrawer=false }: { value: Approval; refresh: () => void; onOpenPage?:(id:string)=>void; onDismissNotice?:()=>void; disabled?:boolean; inDrawer?:boolean }) {
  const {t,locale} = useI18n();
  const command = value.command;
  const operation = inDrawer ? approvalOperation(value,locale) : null;
  const title = operation?.title ?? (command ? t('chat.approvalCommandTitle') : approvalTitle(value,locale));
  const id = useId();
  const resultLabel=approvalResult(value,locale);
  const [answers, setAnswers] = useState<Record<string,string[]>>({});
  const [busy, setBusy] = useState(false);
  const submitted = useRef(false);
  const [awaiting, setAwaiting] = useState(false);
  const [error, setError] = useState('');
  const enabled = value.status === 'pending' && !busy && !awaiting && !disabled;
  const decide = async (choice: string) => {
    if(submitted.current || !enabled)return;
    submitted.current=true;setAwaiting(true);setBusy(true); setError('');
    try {
      const submittedAnswers=value.questions?.length&&(choice==='decline'||choice==='cancel')?{}:answers;
      await backend('Decide', { id: value.id, choice, answers:submittedAnswers } satisfies Decision);
      setAnswers({}); // Original submission has left this form.
    }
    catch (cause) {
      if(decisionNotDispatched(cause)){submitted.current=false;setAwaiting(false);setError(t('chat.replyRejected'));}
      else setError(t('chat.decisionUnconfirmed'));
    }
    finally { setBusy(false); refresh(); }
  };
  const once = (scope:string) => scope==='allow_once'||scope==='reject_once';
  const scopeNote = (scope:string) => {
    if(!inDrawer&&once(scope))return t('chat.approvalScopeOnce');
    if(scope==='allow_always'||scope==='reject_always')return t('chat.approvalRememberChoice');
    return '';
  };
  const compactPair = inDrawer && value.status==='pending' ? onceChoices(value.choices) : null;
  const button = (c: typeof value.choices[number]) => {
    const primary = c.scope === 'once' || c.scope === 'allow_once' || c.id === 'allow' || c.id === 'answer' || c.id === 'accept';
    const label = inDrawer && !compactPair && c.scope==='reject_once' && c.labelKey==='chat.decline'
      ? t('chat.declineOnce') : approvalChoice(c,locale);
    const scope = inDrawer && once(c.scope) ? t('chat.approvalScopeOnce') : undefined;
    return <SetupButton key={c.id} type="button" busy={busy} className={primary ? 'primary-decision' : ''} title={scope} aria-description={scope} disabled={!enabled} onClick={() => void decide(c.id)}>{label}{scope&&!c.labelKey&&` · ${scope}`}</SetupButton>;
  };
  const facts=command&&<dl className="interaction-facts">
    <dt>{t('chat.approvalCommandDirectory')}</dt><dd><code>{command.directory}</code></dd>
    <dt>{t('chat.approvalExecutionScope')}</dt>
    <dd className={command.bypassSandbox?'interaction-scope-emphasis':undefined}>{t(command.bypassSandbox==null?'chat.approvalSandboxUnspecified':command.bypassSandbox?'chat.approvalBypassSandbox':'chat.approvalNoBypassRequested')}</dd>
  </dl>;
  const titleWithChevron=(label:string)=><>{label}{inDrawer&&<CaretRightIcon size={13} aria-hidden="true"/>}</>;
  const sections=value.sections?.map((section,index)=>operation&&section.titleKey==='chat.approvalDetails'
    ? <pre key={index} tabIndex={0}>{section.text}</pre>
    : <details key={index}><summary>{titleWithChevron(approvalText(locale,section.titleKey,t('chat.approvalDetails')))}</summary><pre>{section.text}</pre></details>);
  const choices=value.status==='pending'&&(awaiting
   ? <p className="approval-result quiet" role="status">{t(busy?'chat.decisionSubmitting':'chat.decisionAwaiting')}<button type="button" className="text-action" disabled={busy} onClick={refresh}>{t('settings.machineRecheck')}</button></p>
   : value.choices.length>0&&<div className="approval-choices" onKeyDown={decisionKeys}>{compactPair
    ? compactPair.map(button)
    : value.choices.map(c=>c.scope==='rule'||c.scope==='conversation'||c.details||scopeNote(c.scope)?
      <div key={c.id} className="permission-option">
        {(c.scope==='rule'||c.scope==='conversation')&&<p>{c.scope==='rule'?t('chat.approvalRuleScope'):t('chat.approvalConversationScope')}</p>}
        {scopeNote(c.scope)&&<p>{scopeNote(c.scope)}</p>}
        {c.details&&<pre>{c.details}</pre>}{button(c)}
      </div>:button(c))}</div>);
  return <section className="approval" aria-busy={busy} data-approval-id={value.id} aria-label={title}>
    <h3>{title}</h3>
    <p className="approval-source">{value.taskTitle?t('chat.approvalTask',{name:value.taskTitle}):t(value.owner==='task'?'chat.interactionWorkerSource':'chat.questionConversation')}</p>
    {value.noticeKey && <p>{approvalText(locale,value.noticeKey,'')}</p>}
    {value.status==='pending'&&!value.noticeKey&&!value.choices.length&&!value.url&&<p>{t('chat.nativeOptionsUnavailable')}</p>}
    {value.description && <p>{value.description}</p>}
    {operation?.checkSandbox&&<p className="interaction-scope-emphasis">{t('chat.approvalCheckSandbox')}</p>}
    {operation || command ? <>
      <pre className="approval-action"><code>{operation?.preview ?? command?.line}</code></pre>
      {!inDrawer&&facts}
    </> : value.action && value.action !== title && value.action !== 'permission' && value.titleKey !== 'chat.approveAgentRead' && <pre className="approval-action">{value.action}</pre>}
    {value.target && value.target!==operation?.text && <p className="approval-target"><span>{t('chat.approvalTarget')}</span>{value.target}</p>}
    {!operation&&<>
     {value.details&&<details><summary>{titleWithChevron(t('chat.approvalDetails'))}</summary><pre>{value.details}</pre></details>}
     {sections}
    </>}
    {value.status==='pending' && value.url && <button className="text-action" disabled={!enabled} onClick={() => void backend('OpenApprovalURL',value.id).catch(cause => {
     if(!String(cause).includes('remote_native_url_not_reachable')){setError(t('chat.urlPageUnavailable'));return;}
     if(onOpenPage)onOpenPage(value.id);else window.dispatchEvent(new CustomEvent('approval-page-open',{detail:value.id}));
    })}>{t('chat.approvalOpenUrl')}</button>}
    {value.status==='pending' && (value.questions ?? []).map(q => {
      const options = q.options?.length?q.options:q.type==='boolean'?[{id:'true',label:t('chat.yes')},{id:'false',label:t('chat.no')}]:[];
      const current = answers[q.id]??[];
      const freeText = q.type==='text' || options.length===0;
      const custom = current.find(answer=>!options.some(option=>option.id===answer))??'';
      return <div className="question" key={q.id}><label htmlFor={freeText?`${id}-question-${q.id}`:undefined}>{q.title}{q.required && <span aria-label={t('chat.required')}> *</span>}</label>
        {options.length>0&&<div className="question-options">{options.map(o => <button type="button" key={o.id} disabled={!enabled} aria-pressed={current.includes(o.id)} onClick={() => setAnswers({ ...answers, [q.id]: q.multiple ? current.includes(o.id)?current.filter(id=>id!==o.id):[...current,o.id] : [o.id] })}>{o.label}</button>)}</div>}
        {freeText&&<input id={`${id}-question-${q.id}`} type={q.secret ? 'password' : q.type === 'number' || q.type === 'integer' ? 'number' : 'text'} disabled={!enabled} value={custom} onChange={e => { const selected=q.multiple?current.filter(answer=>options.some(option=>option.id===answer)):[]; setAnswers({ ...answers, [q.id]:e.target.value?[...selected,e.target.value]:selected }); }} />}
      </div>;
    })}
    {error && <p role="status" className="question-feedback">{error}</p>}
    {operation?<div className="approval-command-footer">
      <details><summary>{titleWithChevron(t('chat.approvalDetails'))}</summary>
       <pre tabIndex={0}><code>{operation.text}</code></pre>
       {facts}{value.details&&<pre tabIndex={0}>{value.details}</pre>}{sections}
      </details>
      {choices}
     </div>:choices}
    {value.status!=='pending'&&<p className="quiet approval-result" role="status" aria-label={resultLabel}>{value.status==='resolved'&&value.resolution?.outcome==='allowed'?<CheckIcon aria-hidden="true" size={16}/>:value.status==='resolved'&&(value.resolution?.outcome==='declined'||value.resolution?.outcome==='cancelled')?<XIcon aria-hidden="true" size={16}/>:null}<span>{resultLabel}</span>{['sent','sending','unknown','unconfirmed'].includes(value.status)&&<span className="interaction-result-actions"><button type="button" className="worker-receipt-check" onClick={refresh}>{t('chat.workbenchCheckReceipt')}</button>
     {onDismissNotice&&<button type="button" className="text-action" onClick={onDismissNotice}>{t('chat.interactionCloseNotice')}</button>}</span>}</p>}
  </section>;
}
