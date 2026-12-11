import { useLayoutEffect, useRef, useState } from 'react';
import { AmbientPlaceholder, type AmbientRule, type AmbientTask } from './ambient-placeholder';
import { useI18n } from './i18n';

type Selection = { rule: AmbientRule; scope: string };
type Display = { selection: Selection | null; animate: boolean };

export function ComposerPlaceholder({ active, empty, focused, composing, rotate, fallback, task }: {
 active: boolean;
 empty: boolean;
 focused: boolean;
 composing: boolean;
 rotate: boolean;
 fallback: string;
 task: AmbientTask;
}) {
 const { locale, t, failed } = useI18n();
 const [picker] = useState(() => new AmbientPlaceholder());
 const selected = useRef<Selection | null>(null);
 const suspended = useRef(false);
 const lastKey = useRef<AmbientRule['key'] | undefined>(undefined);
 const [display, setDisplay] = useState<Display>({ selection: null, animate: false });
 const { active: taskActive, completedUntil } = task;

 useLayoutEffect(() => {
  let timer: number | undefined;
  const publish = (selection: Selection | null, animate = false) =>
   setDisplay(previous => previous.selection === selection && previous.animate === animate ? previous : { selection, animate });
  const sync = (advance = false) => {
   window.clearTimeout(timer);
   if (!active || document.hidden || suspended.current) {
    setDisplay(previous => previous.animate ? { ...previous, animate: false } : previous);
    return;
   }
   if (!rotate || failed || !empty || composing) {
    publish(null);
    return;
   }

   const match = picker.match(locale, { active: taskActive, completedUntil });
   if (!match) {
    publish(null);
    if (!focused) timer = window.setTimeout(sync, picker.dwell());
    return;
   }
   const previous = selected.current;
   const valid = previous?.scope === match.scope && match.candidates.includes(previous.rule);
   if (!valid) selected.current = null;
   if (!focused && (advance || !selected.current)) {
    const rule = picker.select(match, lastKey.current);
    if (rule) {
     selected.current = { rule, scope: match.scope };
     lastKey.current = rule.key;
    }
   }
   publish(selected.current, advance && valid && previous?.rule !== selected.current?.rule);
   const expires = selected.current?.rule.expires ? match.expiry : undefined;
   const untilExpiry = expires === undefined ? Infinity : Math.ceil(expires - match.now);
   const dwell = focused ? Infinity : picker.dwell();
   const delay = Math.min(untilExpiry, dwell);
   if (Number.isFinite(delay)) timer = window.setTimeout(() => sync(dwell <= untilExpiry), delay);
  };

  const resume = () => { suspended.current = false; sync(); };
  const resync = () => sync();
  const suspend = () => { suspended.current = true; sync(); };
  document.addEventListener('visibilitychange', resync);
  window.addEventListener('focus', resync);
  window.addEventListener('pageshow', resume);
  window.addEventListener('pagehide', suspend);
  sync();
  return () => {
   window.clearTimeout(timer);
   document.removeEventListener('visibilitychange', resync);
   window.removeEventListener('focus', resync);
   window.removeEventListener('pageshow', resume);
   window.removeEventListener('pagehide', suspend);
  };
 }, [active, empty, composing, rotate, focused, locale, picker, failed, taskActive, completedUntil]);

 if (!empty || composing) return null;
 const key = display.selection?.rule.key;
 return <span className="composer-placeholder" aria-hidden="true">
  <span key={key ?? 'fallback'} className={display.animate ? 'composer-placeholder-enter' : undefined}>{key ? t(key) : fallback}</span>
 </span>;
}
