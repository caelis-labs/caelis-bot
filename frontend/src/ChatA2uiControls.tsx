import {createContext, useContext, useId, useState, type CSSProperties, type ReactNode} from 'react';
import Markdown from 'react-markdown';
import {createComponentImplementation} from '@a2ui/react';
import {type ResolvedChildRef} from '@a2ui/web_core';
import {CheckBoxApi, ChoicePickerApi, DividerApi, SliderApi, TabsApi, TextFieldApi} from '@a2ui/web_core/catalogs/basic/v1';
import {chatQuiz, chatFlashcard, correct} from './chat-a2ui-study';
import './chat-a2ui-prototype.css';
import {type StatusState, chatStatus, chatMetrics, chatDetails, chatToolbar, chatSetting, chatDisclosure, chatCodeBlock} from './chat-a2ui-catalog';
import {chatBarChart, chatButton, chatCard, chatCell, chatColumn, chatFlowChart, chatForm, chatGrid, chatLineChart, chatList, chatPieChart, chatRow, chatShow, chatTable, chatText, chatTimeline} from './chat-a2ui-catalog';
import {ChatBarChartView, ChatLineChartView, ChatPieChartView} from './ChatA2uiCharts';
import {ChatA2uiFlow} from './ChatA2uiFlow';
import {ChatA2uiSubmitEnabled} from './ChatA2uiActions';
import {chatEvent, openUrlAction} from './chat-a2ui-actions';
import {backend} from './desktop';
import {messageURL} from './message-url';
import {resolveMediaURL} from './chat-a2ui-media';
import {ChatA2uiMediaScope} from './ChatA2uiMediaScope';
import {fieldText} from './chat-a2ui-functions';
import {ChatA2uiForm, useAnswer} from './ChatA2uiForm';
import {ChatCardDraft} from './ChatA2uiViewport';
import {useI18n} from './i18n';
import {chatImageView, chatIconView} from './ChatA2uiMedia';

// SDK child IDs change on remount. Positions within the same card source and
// template paths distinguish repeated references across viewport evictions.
const InstancePath = createContext<readonly string[]>([]);
function ChildInstance({segment, children}: {segment: string; children: ReactNode}) {
 const parent = useContext(InstancePath);
 return <InstancePath.Provider value={[...parent, segment]}>{children}</InstancePath.Provider>;
}

type BuildChild = (id: string, basePath?: string) => ReactNode;
function childrenOf(children: (string | ResolvedChildRef)[], buildChild: BuildChild, list = false) {
 return children.map((child, index) => {
  const node = typeof child === 'string' ? buildChild(child) : buildChild(child.id, child.basePath);
  const key = typeof child === 'string' ? `${child}:${index}` : `${child.id}:${child.basePath}:${index}`;
  const segment = typeof child === 'string' ? `child:${index}` : `child:${index}:${child.basePath}`;
  return <ChildInstance key={key} segment={segment}>{list ? <div role="listitem">{node}</div> : node}</ChildInstance>;
 });
}

const justifyContent = {start: 'flex-start', end: 'flex-end', center: 'center', spaceAround: 'space-around', spaceBetween: 'space-between', spaceEvenly: 'space-evenly', stretch: 'stretch'};
const alignItems = {start: 'flex-start', end: 'flex-end', center: 'center', stretch: 'stretch'};

const ButtonText = createContext(false);
const inlineTextElements = ['strong', 'em', 'code', 'br'];
const blockTextElements = [...inlineTextElements, 'p', 'ul', 'ol', 'li', 'blockquote', 'pre', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6'];

const text = createComponentImplementation(chatText, ({props, accessibilityRef}) => {
 const inButton = useContext(ButtonText);
 const style: CSSProperties = {flex: props.weight, textAlign: props.align, fontVariantNumeric: props.digits ? 'tabular-nums' : undefined};
 const markdown = /[\x60*_<>\[\]#\n]/.test(props.text ?? '');
 const block = markdown && !inButton && (props.variant === undefined || props.variant === 'body');
 const content = markdown
  ? <Markdown allowedElements={block ? blockTextElements : inlineTextElements} unwrapDisallowed>{props.text}</Markdown>
  : props.text;
 const attributes = {ref:accessibilityRef, 'data-tone':props.tone, style};
 if (props.variant === 'heading') return <h3 className="chat-a2ui-section-title" {...attributes}>{content}</h3>;
 if (props.variant === 'title') return <strong className="chat-a2ui-title" {...attributes}>{content}</strong>;
 if (props.variant === 'caption') return <small className="chat-a2ui-caption" {...attributes}>{content}</small>;
 return block ? <div className="chat-a2ui-text-md" {...attributes}>{content}</div> : <span {...attributes}>{content}</span>;
});
const grid = createComponentImplementation(chatGrid, ({props, buildChild}) =>
 <div className="chat-a2ui-grid" data-gap={props.gap} data-accent={props.accent} data-bounded={props.maxWidth ? '' : undefined}
  style={{'--grid-columns': props.columns, '--grid-max-width': props.maxWidth ? `${props.maxWidth}px` : undefined} as CSSProperties}>
  {childrenOf(props.children, buildChild)}
 </div>);
const cell = createComponentImplementation(chatCell, ({props, buildChild}) =>
 <div className="chat-a2ui-cell" style={{'--cell-span': props.span} as CSSProperties}>{buildChild(props.child)}</div>);
const row = createComponentImplementation(chatRow, ({props, buildChild}) =>
 <div className="chat-a2ui-row" data-gap={props.gap} data-a2ui-width={props.width} data-narrow={props.narrow} data-justify={props.justify}
  style={{flex: props.weight, justifyContent: justifyContent[props.justify ?? 'start'],
   '--a2ui-row-align': alignItems[props.align ?? 'stretch']} as CSSProperties}>
  {childrenOf(props.children, buildChild)}
 </div>);
const column = createComponentImplementation(chatColumn, ({props, buildChild}) =>
 <div className="chat-a2ui-column" data-gap={props.gap} data-a2ui-width={props.width} data-justify={props.justify} style={{flex: props.weight, justifyContent: justifyContent[props.justify ?? 'start'], alignItems: alignItems[props.align ?? 'stretch']}}>
  {childrenOf(props.children, buildChild)}
 </div>);
const list = createComponentImplementation(chatList, ({props, buildChild}) =>
 <div role="list" data-direction={props.direction} className={props.direction === 'horizontal' ? 'chat-a2ui-row' : 'chat-a2ui-column'} data-gap={props.gap} style={{flex: props.weight, alignItems: alignItems[props.align ?? 'stretch']}}>
  {childrenOf(props.children, buildChild, true)}
 </div>);
const card = createComponentImplementation(chatCard, ({props, buildChild}) => <div className="chat-a2ui-card" data-padding={props.padding} data-a2ui-width={props.width} style={{flex: props.weight}}>{buildChild(props.child)}</div>);
const divider = createComponentImplementation(DividerApi, ({props}) =>
 <hr className="chat-a2ui-divider" aria-orientation={props.axis ?? 'horizontal'} style={{flex: props.weight}}/>);
const form = createComponentImplementation(chatForm, ({props, buildChild}) => <ChatA2uiForm title={props.title}>{buildChild(props.child)}</ChatA2uiForm>);

const button = createComponentImplementation(chatButton, ({props, context, buildChild, accessibilityRef}) => {
 const id = useId();
 const [checked, setChecked] = useState(false);
 const canSubmit = useContext(ChatA2uiSubmitEnabled);
 const {authoring} = useContext(ChatA2uiMediaScope);
 const action = context.componentModel.properties.action;
 const submits = chatEvent(action) === 'submit';
 const link = openUrlAction(action);
 const invalid = checked && props.isValid === false;
 return <div className="chat-a2ui-action" data-fill={props.fill || undefined} style={{flex: props.weight}}>
  <button ref={accessibilityRef} className="chat-a2ui-button" data-variant={props.variant} data-shape={props.shape} data-tone={props.tone}
   aria-pressed={props.selected} aria-label={props.label} title={props.label} style={{textAlign: props.align}}
   type="button" disabled={props.enabled === false || submits && !canSubmit || authoring && !!link}
   aria-describedby={invalid ? `${id}-error` : undefined} onClick={event => {
    setChecked(true);
    if (props.isValid === false) return;
    if (link) {
     if (!event.isTrusted || authoring) return;
     const url = context.dataContext.resolveDynamicValue(link.url);
     const resolved = typeof url === 'string' && resolveMediaURL(url, document.baseURI, true);
     const target = resolved && messageURL(resolved);
     if (target) void backend('OpenMessageLink', target).catch(() => {});
    } else void props.action();
   }}><ButtonText.Provider value>{buildChild(props.child)}</ButtonText.Provider></button>
  {invalid && <FieldError id={id} messages={props.validationErrors}/>}
 </div>;
});

const show = createComponentImplementation(chatShow, ({props, buildChild}) =>
 props.when ? <>{buildChild(props.child)}</> : null);

const table = createComponentImplementation(chatTable, ({props}) =>
 <div className="message-table chat-a2ui-table" tabIndex={0}><table>
  <thead><tr>{props.headers.map((header, index) => <th key={index} scope="col">{header}</th>)}</tr></thead>
  <tbody>{(Array.isArray(props.rows) ? props.rows : []).map((row, index) => Array.isArray(row) &&
   <tr key={index}>{props.headers.map((_, column) => <td key={column}>{fieldText(row[column])}</td>)}</tr>)}</tbody>
 </table></div>);

const timeline = createComponentImplementation(chatTimeline, ({props}) =>
 <figure className="chat-a2ui-timeline">
  {props.title && <figcaption>{props.title}</figcaption>}
  <ol>{props.events.map((event, i) => <li key={i}>
   <span className="chat-a2ui-date">{event.date}</span>
   <div><strong>{event.title}</strong>{event.detail && <div>{event.detail}</div>}</div>
  </li>)}</ol>
 </figure>);

const flowChart = createComponentImplementation(chatFlowChart, ({props}) => <ChatA2uiFlow {...props}/>);
const lineChart = createComponentImplementation(chatLineChart, ({props}) => <ChatLineChartView {...props}/>);
const barChart = createComponentImplementation(chatBarChart, ({props}) => <ChatBarChartView {...props}/>);
const pieChart = createComponentImplementation(chatPieChart, ({props}) => <ChatPieChartView {...props}/>);

// Tabs and the option filter are local presentation state outside the SDK
// model. The data path isolates repeated instances in a List template.
function useControlValue<T extends string | number>(context: {componentModel: {id: string}; dataContext: {path: string}}, initial: T) {
 const draft = useContext(ChatCardDraft);
 const key = JSON.stringify([useContext(InstancePath), context.componentModel.id, context.dataContext.path]);
 const [value, setValue] = useState<T>(() => (draft?.controls?.get(key) as T | undefined) ?? initial);
 return [value, (next: T) => {
  if (draft) (draft.controls ??= new Map()).set(key, next);
  setValue(next);
 }] as const;
}

const flashcard = createComponentImplementation(chatFlashcard, ({props, context}) => {
 const [back, flip] = useControlValue<number>(context, 0);
 const {t} = useI18n();
 return <button type="button" className="a2ui-flashcard" aria-pressed={!!back} onClick={() => flip(back ? 0 : 1)}>
  <strong>{back ? props.back : props.front}</strong><small>{t('chat.a2uiFlip')}</small>
 </button>;
});

type Attempt = {answers: string[][]; graded: boolean};
const quiz = createComponentImplementation(chatQuiz, ({props: {questions}, context}) => {
 const id = useId();
 const {t} = useI18n();
 const [saved, save] = useControlValue<string>(context, '');
 const {answers, graded}: Attempt = saved ? JSON.parse(saved) : {answers:questions.map(() => []), graded:false};
 const count = answers.filter(values => values.some(value => value.trim())).length;
 const results = questions.map((q, i) => correct(q, answers[i]));
 function update(index: number, values: string[]) {
  save(JSON.stringify({answers:answers.map((old, i) => i === index ? values : old), graded:false}));
 }
 return <div className="a2ui-quiz">
  <div role="status">{graded ? t('chat.a2uiScore') : t('chat.a2uiProgress')} {graded ? results.filter(Boolean).length : count} / {questions.length}</div>
  {questions.map((q, i) => <fieldset key={i} disabled={graded}>
   <legend id={id+i}>{i+1}. {q.prompt}</legend>
   {q.options ? q.options.map(option => {
    const selected = answers[i].includes(option);
    return <label key={option}><input type={q.multiple ? 'checkbox' : 'radio'} name={id+i} checked={selected}
     onChange={() => update(i, !q.multiple ? [option] : selected ? answers[i].filter(v => v !== option) : [...answers[i], option])}/>{option}</label>;
   }) : <input className="chat-a2ui-input" aria-labelledby={id+i} maxLength={160} value={answers[i][0] ?? ''}
    onChange={event => update(i, [event.currentTarget.value])}/>}
   {graded && <div><strong>{results[i] ? '✓' : '✗'} {q.answer.join(' / ')}</strong> {q.explanation}</div>}
  </fieldset>)}
  <button type="button" className="chat-a2ui-button" disabled={count !== questions.length}
   onClick={() => save(graded ? '' : JSON.stringify({answers, graded:true}))}>
   {graded ? t('chat.a2uiRetryQuiz') : t('chat.a2uiGrade')}
  </button>
 </div>;
});

const toolbar = createComponentImplementation(chatToolbar, ({props, buildChild}) =>
 <div className="a2ui-toolbar"><strong>{props.title}</strong>{buildChild(props.child)}</div>);

const setting = createComponentImplementation(chatSetting, ({props, buildChild}) =>
 <div className="a2ui-setting">
  <div>{props.label}{props.description && <small>{props.description}</small>}</div>
  {buildChild(props.child)}
 </div>);

const status = createComponentImplementation(chatStatus, ({props}) => {
 const {t} = useI18n();
 return <div className="a2ui-status" role="list">
  {props.rows.map(([state, label], i) => <div key={i} role="listitem">
   <span data-state={state}>{t(`chat.a2uiStatus.${state as StatusState}`)}</span>
   <span>{label}</span>
  </div>)}
 </div>;
});

const metrics = createComponentImplementation(chatMetrics, ({props}) =>
 <dl className="a2ui-metrics">
  {props.rows.map(([label, value], i) => <div key={i}><dt>{label}</dt><dd>{value}</dd></div>)}
 </dl>);

function Disclosure({title, context, initial, children, compact}: {
 title: string; context: Parameters<typeof useControlValue>[0]; initial?: boolean; children: ReactNode; compact?: boolean;
}) {
 const [open, setOpen] = useControlValue<number>(context, initial ? 1 : 0);
 const id = useId();
 return <div className="a2ui-disclosure" data-compact={compact || undefined}>
  <button type="button" aria-expanded={!!open} aria-controls={id} onClick={() => setOpen(open ? 0 : 1)}>{title}</button>
  <div hidden={!open} id={id}>{children}</div>
 </div>;
}

const disclosure = createComponentImplementation(chatDisclosure, ({props, context, buildChild}) =>
 <Disclosure title={props.title} context={context} initial={props.open}>{buildChild(props.child)}</Disclosure>);
const details = createComponentImplementation(chatDetails, ({props, context}) =>
 <Disclosure title={props.title} context={context} compact>{props.body}</Disclosure>);

const codeBlock = createComponentImplementation(chatCodeBlock, ({props}) =>
 <pre className="a2ui-code"><code>{props.code}</code></pre>);

const tabs = createComponentImplementation(TabsApi, ({props, buildChild, context}) => {
 const id = useId();
 const [active, setActive] = useControlValue<number>(context, 0);
 const selected = Math.min(active, props.tabs.length - 1);
 return <div className="chat-a2ui-tabs" style={{flex: props.weight}}>
  <div role="tablist" onKeyDown={event => {
   if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
   event.preventDefault();
   const buttons = Array.from(event.currentTarget.querySelectorAll('button'));
   const index = buttons.indexOf(event.target as HTMLButtonElement);
   const backwards = (event.key === 'ArrowLeft') !== (getComputedStyle(event.currentTarget).direction === 'rtl');
   const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 :
    (index + (backwards ? -1 : 1) + buttons.length) % buttons.length;
   buttons[next]?.focus();
   setActive(next);
  }}>
   {props.tabs.map(({title}, index) => <button key={index} type="button" role="tab" id={`${id}-tab-${index}`}
    aria-selected={selected === index} tabIndex={selected === index ? 0 : -1} aria-controls={`${id}-panel-${index}`} onClick={() => setActive(index)}>{title}</button>)}
  </div>
  {props.tabs.map(({child}, index) => <div key={index} role="tabpanel" id={`${id}-panel-${index}`}
   aria-labelledby={`${id}-tab-${index}`} hidden={selected !== index} tabIndex={selected === index ? 0 : undefined}>
   {selected === index && <ChildInstance segment={`tab:${index}`}>{buildChild(child)}</ChildInstance>}
  </div>)}
 </div>;
});

function useField(label: string, value: string, invalid: boolean) {
 const id = useId();
 const answer = useAnswer(label, value, invalid);
 const [touched, setTouched] = useState(false);
 const showInvalid = invalid && (!answer.inForm || answer.checked || touched);
 return {
  id, disabled: answer.frozen, showInvalid,
  field: {ref: answer.root, 'data-a2ui-answer': '', className: 'chat-a2ui-field', onBlur: (event: React.FocusEvent<HTMLDivElement>) => {
   if (!event.currentTarget.contains(event.relatedTarget)) setTouched(true);
  }},
  aria: {'aria-invalid': showInvalid || undefined, 'aria-describedby': showInvalid ? `${id}-error` : undefined},
 };
}

function FieldError({id, messages}: {id: string; messages?: string[]}) {
 const {t} = useI18n();
 return <div className="a2ui-error-message" id={`${id}-error`}>
  <span aria-hidden="true">!</span><div>{(messages?.length ? messages : [t('chat.a2uiInvalid')]).map((message, index) => <div key={index}>{message}</div>)}</div>
 </div>;
}

const textField = createComponentImplementation(TextFieldApi, ({props}) => {
 const value = props.value ?? '';
 const field = useField(props.label, value, props.isValid === false);
 const shared = {id: field.id, className: 'chat-a2ui-input', placeholder: props.placeholder, value, readOnly: !props.setValue,
  disabled: field.disabled, ...field.aria};
 return <div {...field.field} style={{flex: props.weight}}>
  <label className="chat-a2ui-label" htmlFor={field.id}>{props.label}</label>
  {props.variant === 'longText'
   ? <textarea {...shared} rows={3} onChange={event => props.setValue?.(event.currentTarget.value)}/>
   : <input {...shared} type={props.variant === 'obscured' ? 'password' : 'text'}
    inputMode={props.variant === 'number' ? 'decimal' : undefined} onChange={event => props.setValue?.(event.currentTarget.value)}/>}
  {field.showInvalid && <FieldError id={field.id} messages={props.validationErrors}/>}
 </div>;
});

const checkBox = createComponentImplementation(CheckBoxApi, ({props}) => {
 const {t} = useI18n();
 const field = useField(props.label, t(props.value ? 'chat.a2uiYes' : 'chat.a2uiNo'), props.isValid === false);
 return <div {...field.field} style={{flex: props.weight}}>
  <label className="chat-a2ui-option">
   <input type="checkbox" checked={!!props.value} disabled={field.disabled || !props.setValue} {...field.aria}
    onChange={event => props.setValue?.(event.currentTarget.checked)}/>
   <span>{props.label}</span>
  </label>
  {field.showInvalid && <FieldError id={field.id} messages={props.validationErrors}/>}
 </div>;
});

const choice = createComponentImplementation(ChoicePickerApi, ({props, context}) => {
 const {t} = useI18n();
 const [filter, setFilter] = useControlValue<string>(context, '');
 const values = Array.isArray(props.value) ? props.value : typeof props.value === 'string' ? [props.value] : [];
 const multi = props.variant === 'multipleSelection';
 const selected = multi ? values : values.slice(0, 1);
 const label = props.label || t('chat.a2uiOptions');
 const answer = props.options.filter(option => selected.includes(option.value)).map(option => option.label).join('\n');
 const field = useField(label, answer, props.isValid === false);
 const options = props.options.filter(option => !props.filterable || option.label.toLocaleLowerCase().includes(filter.toLocaleLowerCase()));
 return <div {...field.field} style={{flex: props.weight}}>
  <span className="chat-a2ui-label" id={field.id}>{label}</span>
  {props.filterable && <input className="chat-a2ui-input" type="search" aria-label={t('chat.a2uiFilter')} placeholder={t('chat.a2uiFilter')}
   value={filter} disabled={field.disabled} onChange={event => setFilter(event.currentTarget.value)}/>}
  <div role={multi ? 'group' : 'radiogroup'} aria-labelledby={field.id} {...field.aria}
   className={`chat-a2ui-options${props.displayStyle === 'chips' ? ' inline' : ''}`}>
   {options.map(({label, value}, index) => <label className="chat-a2ui-option" key={`${value}:${index}`}>
    <input type={multi ? 'checkbox' : 'radio'} name={multi ? undefined : field.id} checked={selected.includes(value)}
     disabled={field.disabled || !props.setValue} onChange={event => props.setValue?.(multi
      ? event.currentTarget.checked ? [...selected, value] : selected.filter(item => item !== value)
      : [value])}/>
    <span>{label}</span>
   </label>)}
  </div>
  {field.showInvalid && <FieldError id={field.id} messages={props.validationErrors}/>}
 </div>;
});

const slider = createComponentImplementation(SliderApi, ({props}) => {
 const {t} = useI18n();
 const label = props.label || t('chat.a2uiValue');
 const min = props.min ?? 0;
 const max = Math.max(props.max, min);
 const raw = Math.min(max, Math.max(min, props.value ?? min));
 const step = props.steps && max > min ? (max - min) / props.steps : undefined;
 const value = step ? Number((min + Math.round((raw - min) / step) * step).toPrecision(12)) : raw;
 const field = useField(label, String(value), props.isValid === false);
 const fill = max > min ? ((value - min) / (max - min)) * 100 : 0;
 return <div {...field.field} style={{flex: props.weight}}>
  <label className="chat-a2ui-label" htmlFor={field.id}>{label}</label>
  <div className="chat-a2ui-range">
   <input type="range" id={field.id} min={min} max={max} step={step ?? 'any'} value={value}
    disabled={field.disabled || !props.setValue || max === min} {...field.aria} style={{'--range-fill': `${fill}%`} as CSSProperties}
    onChange={event => props.setValue?.(event.currentTarget.valueAsNumber)}/>
   <span className="a2ui-slider-value" aria-hidden="true">{value}</span>
  </div>
  {field.showInvalid && <FieldError id={field.id} messages={props.validationErrors}/>}
 </div>;
});

export const chatControls = [quiz, flashcard, toolbar, setting, disclosure, codeBlock, chatImageView, chatIconView, text, row, column, list, card, divider, tabs, textField, checkBox, choice, slider, form, button, grid, cell, show, status, metrics, details, table, timeline, flowChart, lineChart, barChart, pieChart];
