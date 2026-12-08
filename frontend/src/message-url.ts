// Match the native service's deliberately narrow external-link policy.
export function messageURL(value: string): string {
 try {
  const url=new URL(value);
  if(!['https:','http:'].includes(url.protocol)||!url.hostname||url.username||url.password)return '';
  return url.href;
 } catch { return ''; }
}

export function isLocalChatFile(id: string) {
 return id.startsWith('local-chat-file:');
}

export function isPreviewImageName(name: string) {
 return /\.(png|jpe?g|gif|webp)$/i.test(name);
}

// Preserve meaningful business labels while stripping raw filesystem paths or
// file:// URIs if a fallback label would otherwise expose host paths.
export function cleanMediaLabel(label: string, fallback = ''): string {
 const trimmed = label.trim();
 const looksLikePath = /^file:\/\//i.test(trimmed) || /^(\/|\\\\|[a-z]:[/\\])/i.test(trimmed);
 if (!trimmed || looksLikePath) {
  const candidate = trimmed || fallback.trim();
  if (!candidate) return '';
  let normalized = candidate.replace(/^file:\/\//i, '');
  try { normalized = decodeURIComponent(normalized); } catch {}
  normalized = normalized.replaceAll('\\', '/').replace(/\/+$/, '');
  const base = normalized.split('/').at(-1) || fallback.trim();
  return base && base !== '.' && base !== '..' ? base : fallback.trim();
 }
 return trimmed;
}
