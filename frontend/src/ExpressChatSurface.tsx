import {useContext, useLayoutEffect, useId, useMemo, useState, type ReactNode} from 'react';
import {ChatCardDraft} from './ChatA2uiViewport';
import {A2uiSurface, type ReactCatalogComponent} from '@a2ui/react';
import {MessageProcessor, type SurfaceModel} from '@a2ui/web_core';
import {chatCatalog, formComponents} from './chat-a2ui-catalog';
import {chatValidation, inspectChatSurface, streamChatRows} from './chat-a2ui-compile';
import {A2uiFailure, ChatA2uiMount, ChatA2uiSlot} from './ChatA2uiBlock';
import {ChatA2uiFormOrigin} from './ChatA2uiForm';
import {ChatA2uiActions} from './ChatA2uiActions';
import {chatControls} from './ChatA2uiControls';
import {useI18n} from './i18n';
import './chat-a2ui.css';

const catalog = chatCatalog.withEntries<ReactCatalogComponent>(
 chatControls,
 [...chatCatalog.functions.values()],
);

export default function ExpressChatSurface({body, source, fallback, replyKey, receiving, authoring}: {
 body: string; source: string; authoring?: boolean; fallback: ReactNode; replyKey?: string; receiving: boolean;
}) {
 const {message, diagnostic} = useMemo(() => inspectChatSurface(body), [body]);
 if (!message) return authoring ? <A2uiFailure source={source} diagnostic={diagnostic} authoring/> : fallback;
 const components = message.createSurface.components ?? [];
 const submitForm = components.some(component => component.component === 'Form');
 const hasActions = components.some(component => component.component === 'Button');
 return <ResolvedSurface message={message} fallback={fallback} replyKey={replyKey} receiving={receiving} submitForm={submitForm}
  localForm={!hasActions && !submitForm && components.some(component => formComponents.includes(component.component))}/>;
}

export function StreamingRows({prefix}: {prefix: string}) {
 const message = useMemo(() => streamChatRows(prefix), [prefix]);
 return message ? <ChatA2uiSlot><ResolvedSurface message={message} fallback={null} receiving submitForm={false} localForm={false}/></ChatA2uiSlot> : null;
}

function ResolvedSurface({message, fallback, replyKey, receiving, submitForm, localForm}: {
 message: NonNullable<ReturnType<typeof inspectChatSurface>['message']>; fallback: ReactNode; replyKey?: string;
 receiving: boolean; submitForm: boolean; localForm: boolean;
}) {
 const {t} = useI18n();
 const id = `chat-${useId()}`;
 const [view, setView] = useState<SurfaceModel<ReactCatalogComponent> | null>();
 const draft = useContext(ChatCardDraft);
 const visible = useContext(ChatA2uiMount);
 useLayoutEffect(() => {
  const processor = new MessageProcessor<ReactCatalogComponent>([catalog], undefined, {version: 'v1.0', validationConfig: chatValidation});
  let active = true, failed = false;
  let errors: ReturnType<SurfaceModel['onError']['subscribe']> | undefined;
  try {
   processor.processMessages({...message, createSurface: {...message.createSurface, surfaceId: id}});
   const surface = processor.model.surfacesMap.get(id);
   if (surface && draft) {
    if (submitForm) draft.form ??= {};
    // Rebuild only from validated source. Restore input data after validation,
    // before React creates controls. Disposal removes this model subscription.
    if (draft.data !== undefined) surface.dataModel.set('/', draft.data, true);
    surface.dataModel.subscribe('/', data => { draft.data = data; });
   }
   // Resolver errors can be raised while React is building the child
   // tree. Fail this block after that render, and ignore a disposed view.
   errors = surface?.onError.subscribe(() => {
    if (failed) return;
    failed = true;
    queueMicrotask(() => { if (active) setView(null); });
   });
   setView(surface ?? null);
  } catch {
   setView(null);
  }
  return () => { active = false; errors?.unsubscribe(); processor.dispose(); };
 }, [message, id, draft, submitForm]);
 if (view === undefined) return null;
 if (!view) return fallback;
 return <div className="chat-a2ui-surface" hidden={!visible}>
  {localForm && <p className="chat-a2ui-local">{t('chat.a2uiLocalDraft')}</p>}
  <ChatA2uiFormOrigin.Provider value={{replyKey, receiving}}>
   <ChatA2uiActions view={view} replyKey={replyKey} receiving={receiving} visible={visible}>
    <A2uiSurface surface={view}/>
   </ChatA2uiActions>
  </ChatA2uiFormOrigin.Provider>
 </div>;
}
