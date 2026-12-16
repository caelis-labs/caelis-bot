import {parseChatSurface} from './chat-a2ui-compile.ts';

// Read only literal content reachable through unconditional layout nodes.
// Never resolve a binding, evaluate a function, follow an action or scan
// quoted strings from arbitrary source (which can include hidden form data).
function literal(value: unknown): string {
 if (typeof value === 'number' && Number.isFinite(value)) return String(value);
 if (typeof value !== 'string' || value.length > 1024 ||
     /[\x00-\x1f<>]|(?:https?|file|data|javascript):|(?:^|\s)(?:\/|[A-Za-z]:[\\/])|\$\/|\broot\s*=|\w+\s*\(|#sha256=/i.test(value)) return '';
 return value.trim();
}

export function recoverChatText(body: string): string {
 try {
  const {message} = parseChatSurface(body);
  const components = message?.createSurface.components;
  if (!components) return '';
  const nodes = new Map(components.map(node => [node.id, node]));
  if (nodes.size !== components.length) return '';
  const visited = new Set<string>();
  const lines: string[] = [];
  function visit(id: unknown) {
   if (typeof id !== 'string' || visited.has(id)) return;
   visited.add(id);
   const node = nodes.get(id);
   if (!node) return;
   switch (node.component) {
    case 'Card':
    case 'Cell': visit(node.child); break;
    case 'Column':
    case 'List':
    case 'Row':
    case 'Grid':
     if (Array.isArray(node.children)) node.children.forEach(visit);
     break;
    case 'Text': {
     const text = literal(node.text);
     if (text) lines.push(text);
     break;
    }
    case 'Table': {
     if (!Array.isArray(node.headers) || !Array.isArray(node.rows) ||
         node.headers.length > 12 || node.rows.length > 12) break;
     const labels = node.headers.map(literal);
     if (!labels.length || labels.includes('')) break;
     for (const row of node.rows) {
      if (!Array.isArray(row) || row.length !== labels.length) continue;
      const cells = row.map(literal);
      if (!cells.includes('')) lines.push(cells.map((cell, i) => labels[i] + ' ' + cell).join(' · '));
     }
    }
   }
  }
  visit('root');
  const result = lines.join('\n');
  return result.length <= 4096 ? result : '';
 } catch {
  return '';
 }
}
