import {sanitizeMediaUrl} from '@a2ui/web_core';
import type {ChatLink, Item, MediaImage} from './backend/contract.ts';

export function mediaReference(value: string) {
 const trimmed = value.replace(/^[\s\x00-\x1f]+|[\s\x00-\x1f]+$/g, '');
 // Keep data payloads intact. Only the URL prefix needs inspection.
 if (/^data:/i.test(trimmed)) return /^data:image\/[\w.+-]+[;,]/i.test(trimmed) ? trimmed : undefined;
 const url = trimmed.replace(/[\t\r\n]/g, '').replaceAll('\\', '/');
 if (url.startsWith('//') || !url) return;
 if (/^[a-z][\w+.-]*:/i.test(url) && (!/^https?:\/\//i.test(trimmed) || !/^https?:\/\/[^/?#]/i.test(url))) return;
 return sanitizeMediaUrl(url);
}

export function resolveMediaURL(source: string, base: string, chat: boolean) {
 if (/^data:/i.test(source)) return source;
 try {
  const resolved = new URL(source, base);
  if (!['https:', 'http:'].includes(resolved.protocol)) return;
  if (chat && resolved.origin === new URL(base).origin) {
   // The chat page shares an origin with its authenticated RPC and artifact
   // routes. Images on that origin use published assets or retained handles.
   const decoded = decodeURIComponent(resolved.pathname).replace(/\\/g, '/').replace(/\/{2,}/g, '/');
   const path = new URL(resolved.origin + decoded).pathname;
   if (/^\/(?:api|content|wails)(?:\/|$)/i.test(path)) return;
  }
  return resolved.href;
 } catch { return; }
}

function referenceName(value: string) {
 try { return decodeURIComponent(value).replace(/^\.\//, ''); }
 catch { return value; }
}

// A path is only a lookup key. The bytes come from a handle already bound
// by the host to this message or exposed as a result of its original turn.
export function retainedChatImage(value: string, links?: ChatLink[], images?: MediaImage[]) {
 if (!links?.length && !images?.length) return;
 const exact = images?.find(image => image.id === value) ??
  links?.find(link => link.image?.id === value)?.image;
 if (exact) return exact;
 const relative = mediaReference(value);
 if (!relative || /^[a-z][\w+.-]*:/i.test(relative)) return;
 const name = referenceName(relative);
 const direct = links?.find(link => referenceName(link.destination) === name)?.image;
 if (direct) return direct;
 const matches = new Map((images ?? []).filter(image => image.name === name).map(image => [image.id, image]));
 if (matches.size === 1) return matches.values().next().value;
}

export function chatTurnImages(items: Item[]) {
 const turns = new Map<string, MediaImage[]>();
 for (const item of items) {
  if ((item.kind !== 'tool' && item.kind !== 'user') || !item.turnKey || item.status !== 'completed' || !item.media?.images.length) continue;
  turns.set(item.turnKey, [...(turns.get(item.turnKey) ?? []), ...item.media.images]);
 }
 return turns;
}

export function selectedPreviewImage(source: string, files?: readonly File[]) {
 if (!files?.length || /^[a-z][\w+.-]*:/i.test(source)) return;
 const name = referenceName(source.split(/[?#]/, 1)[0]);
 const exact = files.find(file => (file.webkitRelativePath || file.name) === name);
 if (exact) return exact;
 const matches = files.filter(file => file.name === name.split('/').at(-1));
 return matches.length === 1 ? matches[0] : undefined;
}
