import {Component, createContext, lazy, Suspense, useContext, useLayoutEffect, useState, type ReactNode} from 'react';

import type {ChatA2uiDiagnostic} from './chat-a2ui-compile';
import {useI18n} from './i18n';
import {canRenderChatA2ui} from './chat-a2ui-capabilities';
import {previewRows} from './chat-a2ui-stream';
import {CardSlot} from './ChatA2uiViewport';

// Native window visibility is independent of a card's position in history.
export const ChatA2uiMount = createContext(true);

const ExpressSurface = lazy(() => import('./ExpressChatSurface'));
const StreamingRows = lazy(async () => ({default: (await import('./ExpressChatSurface')).StreamingRows}));
const Recover = lazy(async () => {
 const {recoverChatText} = await import('./chat-a2ui-recovery');
 return {default: ({body}: {body: string}) => <StaticCard text={recoverChatText(body)}/>};
});

export function A2uiSource({source}: {source: string}) {
 return <pre className="chat-a2ui-source"><code>{source}</code></pre>;
}

export function A2uiFailure({source, diagnostic, authoring, attachment, notice}: {
 source?: string; diagnostic?: ChatA2uiDiagnostic; authoring?: boolean; attachment?: boolean; notice?: string;
}) {
 const {t} = useI18n();
 const location = diagnostic && [diagnostic.line && t('chat.a2uiLine', {line:diagnostic.line, column:diagnostic.column ?? 1}),
  diagnostic.component ?? diagnostic.componentType, diagnostic.property].filter(Boolean).join(' · ');
 const reason = diagnostic?.code === 'expression-depth' ? t('chat.a2uiExpressionDepth') :
  diagnostic?.code === 'graph-cycle' ? t('chat.a2uiGraphCycle') :
  diagnostic?.limit ? t('chat.a2uiCardLimit') :
  diagnostic?.code === 'chart-data' ? t('chat.a2uiChartData') :
  diagnostic?.code === 'flow-links' ? t('chat.a2uiFlowLinks') :
  attachment ? t('chat.a2uiFileUnavailable') : t('chat.a2uiInvalidDefinition');
 return <div className="chat-a2ui-failure">
  <span>{notice ?? t('chat.a2uiUnavailable')}</span>
  {(diagnostic || source || attachment) && <details open={authoring}>
   <summary>{t('chat.a2uiDetails')}</summary>
   {!notice && <div>{location && <code>{location} </code>}{authoring && diagnostic ? diagnostic.reason : reason}</div>}
   {source && <A2uiSource source={source}/>}
  </details>}
 </div>;
}

// Replace the entire source-keyed slot on failure. Leaving an empty slot
// would reserve space and retry the failed renderer on every scroll.
const ReplaceCard = createContext<((text: string) => void) | null>(null);

function StaticCard({text = ''}: {text?: string}) {
 const replace = useContext(ReplaceCard);
 useLayoutEffect(() => replace?.(text), [replace, text]);
 return null;
}

export function ChatA2uiSlot({children, file}: {children: ReactNode; file?: boolean}) {
 const visible = useContext(ChatA2uiMount);
 const [text, replace] = useState<string>();
 if (text !== undefined) return text ? <p className="chat-a2ui-static">{text}</p> : null;
 const slot = <CardSlot active={visible}><ReplaceCard.Provider value={replace}>{children}</ReplaceCard.Provider></CardSlot>;
 return file ? <div className="chat-a2ui-file markdown-body">{slot}</div> : slot;
}

class BlockBoundary extends Component<{fallback: ReactNode; children: ReactNode}, {failed: boolean}> {
 state = {failed: false};
 static getDerivedStateFromError() { return {failed: true}; }
 render() { return this.state.failed ? this.props.fallback : this.props.children; }
}

type ContentProps = {source: string; body: string; receiving: boolean; replyKey?: string; authoring?: boolean};

export function ChatA2uiBlock({closed, permitted, ...props}: ContentProps & {closed: boolean; permitted: boolean}) {
 if (!permitted) return null;
 if (!closed && props.receiving) {
  const prefix = previewRows(props.source);
  return prefix && canRenderChatA2ui(globalThis) ? <BlockBoundary fallback={null}>
   <Suspense fallback={null}><StreamingRows prefix={prefix}/></Suspense>
  </BlockBoundary> : null;
 }
 if (!closed) return props.authoring ? <A2uiFailure authoring source={props.source}/> : null;
 return <ChatA2uiSlot key={props.source}><ChatA2uiContent {...props}/></ChatA2uiSlot>;
}

export function ChatA2uiContent(props: ContentProps) {
 const {t} = useI18n();
 const notice = !props.body ? t('chat.a2uiIncomplete') : !canRenderChatA2ui(globalThis) ? t('chat.a2uiUnsupported') : undefined;
 const fallback = props.authoring ? <A2uiFailure authoring source={props.source} notice={notice}/> :
  <BlockBoundary fallback={<StaticCard/>}>
   <Suspense fallback={null}><Recover body={props.body}/></Suspense>
  </BlockBoundary>;
 if (notice) return fallback;
 return <BlockBoundary fallback={fallback}>
  <Suspense fallback={null}><ExpressSurface {...props} fallback={fallback}/></Suspense>
 </BlockBoundary>;
}
