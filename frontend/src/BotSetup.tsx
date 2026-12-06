import {useCallback, useEffect, useRef, useState} from 'react';
import {backend, desktop} from './desktop';
import type {SetupOverview} from './backend/contract';
import {useI18n} from './i18n';
import {recoverRead} from './read-recovery';
import {RuntimeSettings} from './RuntimeSettings';
import {SetupExtras} from './SetupExtras';
import {SetupLoading} from './SetupLoading';
import {Recovery} from './SurfaceBoundary';

export function BotSetup({onDone, active = true}: {onDone?: () => void; active?: boolean}) {
  const {t} = useI18n();
  const [setup, setSetup] = useState<{connected: boolean; featuresPending: boolean}>();
  const [loadFailed, setLoadFailed] = useState(false);
  const [openFailed, setOpenFailed] = useState(false);
  const [readAttempt, setReadAttempt] = useState(0);
  const opening = useRef(false);
  const done = useRef(onDone);
  done.current = onDone;

  useEffect(() => {
    if (!active || setup) return;
    const controller = new AbortController();
    void recoverRead(() => Promise.all([
      backend<SetupOverview>('SetupOverview'),
      desktop<boolean>('FeatureGuidePending'),
    ]), controller.signal).then(([overview, featuresPending]) => {
      if (!controller.signal.aborted) setSetup({connected: overview.hasRuntimeChoice, featuresPending});
    }).catch(() => {
      if (!controller.signal.aborted) setLoadFailed(true);
    });
    return () => controller.abort();
  }, [active, setup, readAttempt]);

  const openChat = useCallback(async () => {
    if (opening.current) return;
    opening.current = true;
    setOpenFailed(false);
    try {
      if (await desktop<boolean | void>('OpenHistory') !== false) {
        done.current?.();
        return;
      }
    } catch {
      // Navigation is safe to retry without repeating activation.
    }
    opening.current = false;
    setOpenFailed(true);
  }, []);

  const ready = setup?.connected && !setup.featuresPending;
  useEffect(() => {
    if (active && ready) void openChat();
  }, [active, ready, openChat]);

  if (!setup) return loadFailed ? <Recovery message={t('chat.setupLoadFailed')} onRetry={() => {
    setLoadFailed(false);
    setReadAttempt(value => value + 1);
  }}/> : <SetupLoading/>;
  if (!setup.connected) return <div className="setup-flow">
    <RuntimeSettings onboarding active={active} onDone={() => setSetup({...setup, connected: true})}/>
  </div>;
  if (setup.featuresPending) return <div className="setup-flow">
    <SetupExtras onBack={() => setSetup({...setup, connected: false})} onDone={() => setSetup({...setup, featuresPending: false})}/>
  </div>;
  return openFailed ? <Recovery message={t('chat.setupOpenFailed')} onRetry={() => void openChat()}/> : <SetupLoading/>;
}
