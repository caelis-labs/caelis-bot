import {Component, createContext, lazy, Suspense, useContext, useEffect, useState, type ReactNode} from 'react';

import type {ChatA2uiDiagnostic} from './chat-a2ui-compile';
import {useI18n} from './i18n';
import {canRenderChatA2ui} from './chat-a2ui-capabilities';

// A hidden native history window retains its React tree. The Express surface
// releases temporary card state and retains saved root Forms.
export const ChatA2uiMount = createContext(true);

const ExpressSurface = lazy(() => import('./ExpressChatSurface'));

export function A2uiSource({source}: {source: string}) {
 return <pre className="chat-a2ui-source"><code>{source}</code></pre>;
}

export function A2uiFailure({source, diagnostic, authoring, attachment}: {
 source?: string; diagnostic?: ChatA2uiDiagnostic; authoring?: boolean; attachment?: boolean;
}) {
 const {t} = useI18n();
 const location = diagnostic && [diagnostic.component ?? diagnostic.componentType, diagnostic.property].filter(Boolean).join(' · ');
 const reason = diagnostic?.code === 'expression-depth' ? t('chat.a2uiExpressionDepth') :
  diagnostic?.code === 'graph-cycle' ? t('chat.a2uiGraphCycle') :
  diagnostic?.limit ? t('chat.a2uiCardLimit') :
  attachment ? t('chat.a2uiFileUnavailable') : t('chat.a2uiInvalidDefinition');
 return <div className="chat-a2ui-failure">
  <span>{t('chat.a2uiUnavailable')}</span>
  {(diagnostic || source || attachment) && <details>
   <summary>{t('chat.a2uiDetails')}</summary>
   <div>{location && <code>{location} </code>}{authoring && diagnostic ? diagnostic.reason : reason}</div>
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
 const visible = useContext(ChatA2uiMount);
 const [seen, setSeen] = useState(visible);
 useEffect(() => { if (visible) setSeen(true); }, [visible]);
 if ((!seen && !visible) || !closed && receiving) return null;
 const fallback = <A2uiFailure source={source}/>;
 if (!closed || !body || !permitted || !canRenderChatA2ui(globalThis)) return visible ? fallback : null;
 return <BlockBoundary key={source} fallback={visible ? fallback : null}>
  <Suspense fallback={null}><ExpressSurface body={body} source={source} authoring={authoring} fallback={fallback} replyKey={replyKey} receiving={receiving} visible={visible}/></Suspense>
 </BlockBoundary>;
}
