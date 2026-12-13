import {Component, createContext, lazy, Suspense, useContext, type ReactNode} from 'react';

import type {ChatA2uiDiagnostic} from './chat-a2ui-compile';
import {useI18n} from './i18n';
import {canRenderChatA2ui} from './chat-a2ui-capabilities';
import {CardSlot} from './ChatA2uiViewport';

// Native window visibility is independent of a card's position in history.
export const ChatA2uiMount = createContext(true);

const ExpressSurface = lazy(() => import('./ExpressChatSurface'));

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

class BlockBoundary extends Component<{fallback: ReactNode; children: ReactNode}, {failed: boolean}> {
 state = {failed: false};
 static getDerivedStateFromError() { return {failed: true}; }
 render() { return this.state.failed ? this.props.fallback : this.props.children; }
}

export function ChatA2uiBlock({source, body, closed, receiving, permitted, replyKey, authoring}: {
 source: string; body: string; closed: boolean; receiving: boolean; permitted: boolean; replyKey?: string; authoring?: boolean;
}) {
 const {t} = useI18n();
 const visible = useContext(ChatA2uiMount);
 if (!permitted || !closed && receiving) return null;
 const notice = !closed || !body ? t('chat.a2uiIncomplete') : !canRenderChatA2ui(globalThis) ? t('chat.a2uiUnsupported') : undefined;
 const fallback = <A2uiFailure source={source}/>;
 return <CardSlot key={source} active={visible}>
  {notice ? <A2uiFailure source={source} notice={notice}/> : <BlockBoundary fallback={fallback}>
   <Suspense fallback={null}><ExpressSurface body={body} source={source} authoring={authoring} fallback={fallback} replyKey={replyKey} receiving={receiving}/></Suspense>
  </BlockBoundary>}
 </CardSlot>;
}
