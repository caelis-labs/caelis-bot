import {useId,useRef,useState,type KeyboardEvent} from 'react';
import {CaretRightIcon} from '@phosphor-icons/react/dist/csr/CaretRight';
import {CheckIcon} from '@phosphor-icons/react/dist/csr/Check';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import type {Approval,Decision} from './backend/contract';
import {useI18n} from './i18n';
import {backend} from './desktop';
import {SetupButton} from './SetupLoading';
import {decisionNotDispatched,approvalChoice,approvalOperation,approvalResult,approvalText,choiceStyle} from './approval-presentation';

function decisionKeys(event:KeyboardEvent<HTMLElement>) {
 if(event.nativeEvent.isComposing||!['ArrowDown','ArrowUp','ArrowLeft','ArrowRight','Home','End'].includes(event.key))return;
 const buttons=[...event.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
 const current=buttons.indexOf(document.activeElement as HTMLButtonElement);
 if(current<0||!buttons.length)return;
 event.preventDefault();
 const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:['ArrowDown','ArrowRight'].includes(event.key)?(current+1)%buttons.length:(current-1+buttons.length)%buttons.length;
 buttons[next].focus();
}

export function ApprovalPrompt({ value, refresh, onOpenPage, onDismissNotice, disabled }: { value: Approval; refresh: () => void; onOpenPage?:(id:string)=>void; onDismissNotice?:()=>void; disabled?:boolean }) {
  const {t,locale} = useI18n();
  const {title,text,location,directory,description}=approvalOperation(value,locale);
  const notice=['chat.caelisApproval','chat.workerApproval'].includes(value.noticeKey)?'':approvalText(locale,value.noticeKey,'');
  const choices=value.choices??[];
  const stack=choices.length>=4||choices.some(choice=>choice.details||approvalChoice(choice,locale).length>(choices.length===3?12:14));
  const inlineQuestion=value.questions?.length===1&&title===value.questions[0].title;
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
  const sections=(value.sections??[]).filter(section=>section.text&&section.text!==text&&section.text!==value.details);
  // Codex supplies requested access independently of its explanation or diff.
  // Keep those terms beside the operation even when the raw disclosure is shut.
  const access=sections.filter(section=>['chat.grantDirectory','chat.additionalPermissions','chat.networkTargets','chat.turnPermissions'].includes(section.titleKey));
  const raw=sections.filter(section=>!access.includes(section));
  const details=value.details&&value.details!==text&&value.details!==description?value.details:'';
  return <section className="approval" aria-busy={busy} data-approval-id={value.id} aria-label={title}>
   <div className="interaction-body">
    <div className="interaction-heading">
     {title&&<h3>{title}{inlineQuestion&&value.questions[0].required&&<span aria-label={t('chat.required')}> *</span>}</h3>}
     {description&&<p>{description}</p>}
     {notice&&notice!==title&&notice!==description&&<p>{notice}</p>}
     {value.status==='pending'&&!notice&&!choices.length&&!value.url&&<p>{t('chat.nativeOptionsUnavailable')}</p>}
    </div>
    {(text||location)&&<div className="approval-action">
     {text&&<pre><code>{text}</code></pre>}
     {location&&<div className="approval-target"><span>{t(directory?'chat.interactionDirectory':'chat.approvalTarget')}</span><code>{location}</code></div>}
    </div>}
    {access.map(section=><div className="approval-action" key={section.titleKey}>
     <p>{approvalText(locale,section.titleKey,'')}</p>
     <pre><code>{section.text}</code></pre>
    </div>)}
    {(details||raw.length>0)&&<details>
     <summary><CaretRightIcon size={13} aria-hidden="true"/>{t('chat.interactionDetails')}</summary>
     {details&&<pre tabIndex={0}>{details}</pre>}
     {raw.map((section,index)=><div key={index}>
      {section.titleKey!=='chat.approvalDetails'&&<p>{approvalText(locale,section.titleKey,'')}</p>}
      <pre tabIndex={0}>{section.text}</pre>
     </div>)}
    </details>}
    {value.status==='pending' && value.url && <button className="text-action" disabled={!enabled} onClick={() => void backend('OpenApprovalURL',value.id).catch(cause => {
     if(!String(cause).includes('remote_native_url_not_reachable')){setError(t('chat.urlPageUnavailable'));return;}
     if(onOpenPage)onOpenPage(value.id);else window.dispatchEvent(new CustomEvent('approval-page-open',{detail:value.id}));
    })}>{t('chat.approvalOpenUrl')}</button>}
    {value.status==='pending' && (value.questions ?? []).map(q => {
      const options = q.options?.length?q.options:q.type==='boolean'?[{id:'true',label:t('chat.yes')},{id:'false',label:t('chat.no')}]:[];
      const current = Object.hasOwn(answers,q.id)?answers[q.id]:[];
      const freeText = q.type==='text' || options.length===0;
      const custom = current.find(answer=>!options.some(option=>option.id===answer))??'';
      return <div className="question" key={q.id}>{!inlineQuestion&&<label htmlFor={freeText?`${id}-question-${q.id}`:undefined}>{q.title}{q.required && <span aria-label={t('chat.required')}> *</span>}</label>}
        {options.length>0&&<div className="question-options" role="group" aria-label={q.title} onKeyDown={decisionKeys}>{options.map(o => <button type="button" key={o.id} disabled={!enabled} aria-pressed={current.includes(o.id)} onClick={() => setAnswers({ ...answers, [q.id]: q.multiple ? current.includes(o.id)?current.filter(id=>id!==o.id):[...current,o.id] : [o.id] })}>{o.label}</button>)}</div>}
        {freeText&&<input aria-label={inlineQuestion?q.title:undefined} aria-required={q.required} id={`${id}-question-${q.id}`} autoComplete="off" type={q.secret ? 'password' : q.type === 'number' || q.type === 'integer' ? 'number' : 'text'} disabled={!enabled} value={custom} onChange={e => { const selected=q.multiple?current.filter(answer=>options.some(option=>option.id===answer)):[]; setAnswers({ ...answers, [q.id]:e.target.value?[...selected,e.target.value]:selected }); }} />}
      </div>;
    })}
    {error && <p role="status" className="question-feedback">{error}</p>}
   </div>
   {value.status==='pending'&&(awaiting
    ? <p className="approval-result quiet" role="status">{t(busy?'chat.decisionSubmitting':'chat.decisionAwaiting')}<button type="button" className="text-action" disabled={busy} onClick={refresh}>{t('settings.machineRecheck')}</button></p>
    : choices.length>0&&<div className="approval-choices" data-stack={stack||undefined} onKeyDown={decisionKeys}>
     {choices.map(choice=>{
      const label=approvalChoice(choice,locale);
      const tone=choiceStyle(choice);
      return <SetupButton className={tone==='primary'?'primary-decision':''} key={JSON.stringify([choice.id,label,choice.details])} type="button"
       data-tone={tone} disabled={!enabled} onClick={()=>void decide(choice.id)}>
       {label}{choice.details&&<code>{choice.details}</code>}
      </SetupButton>;
     })}
    </div>)}
    {value.status!=='pending'&&<p className="quiet approval-result" role="status" aria-label={resultLabel}>{value.status==='resolved'&&value.resolution?.outcome==='allowed'?<CheckIcon aria-hidden="true" size={16}/>:value.status==='resolved'&&(value.resolution?.outcome==='declined'||value.resolution?.outcome==='cancelled')?<XIcon aria-hidden="true" size={16}/>:null}<span>{resultLabel}</span>{['sent','sending','unknown','unconfirmed'].includes(value.status)&&<span className="interaction-result-actions"><button type="button" className="worker-receipt-check" onClick={refresh}>{t('chat.workbenchCheckReceipt')}</button>
     {onDismissNotice&&<button type="button" className="text-action" onClick={onDismissNotice}>{t('chat.interactionCloseNotice')}</button>}</span>}</p>}
  </section>;
}
