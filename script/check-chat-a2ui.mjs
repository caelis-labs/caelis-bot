import {createHash} from 'node:crypto';
import {closeSync, openSync, readFileSync, readSync, writeFileSync} from 'node:fs';
import {inspectChatSurface, maxChatSourceBytes} from '../frontend/src/chat-a2ui-compile.ts';

// Reusing a component is valid. Point out a second placement of the same
// Text ID without resolving bindings, comparing strings or invoking actions.
function placementNotes(components) {
 const byId = new Map(components.map(c => [c.id, c]));
 const notes = [];
 for (const {component, id, children} of components) {
  if ((component !== 'Column' && component !== 'Row') || !Array.isArray(children)) continue;
  for (const child of children) {
   const button = byId.get(child);
   if (button?.component !== 'Button' || byId.get(button.child)?.component !== 'Text') continue;
   const index = children.indexOf(button.child);
   if (index >= 0) notes.push({
    component: id, property: `children.${index}`,
    reason: `Text '${button.child}' is also the label of Button '${child}'. Keep both references only if you want both placements.`,
   });
  }
 }
 return notes;
}

function check([file, option, output, ...rest]) {
 if (!file || !/\.a2ui$/i.test(file) || rest.length || (option !== undefined && (option !== '--preview' || !output || !/\.html$/i.test(output)))) {
  throw Error('Usage: node a2ui-check.mjs FILE.a2ui [--preview NEW.html]');
 }
 const data = Buffer.alloc(maxChatSourceBytes + 1);
 const fd = openSync(file, 'r');
 let length = 0;
 try {
  while (length < data.length) {
   const read = readSync(fd, data, length, data.length - length, null);
   if (read === 0) break;
   length += read;
  }
 } finally { closeSync(fd); }
 if (length > maxChatSourceBytes) {
  return {ok: false, diagnostic: {code: 'source-size', reason: 'Express source is too large.', limit: maxChatSourceBytes}};
 }
 const bytes = data.subarray(0, length);
 const source = new TextDecoder('utf-8', {fatal: true, ignoreBOM: true}).decode(bytes);
 const {message, diagnostic} = inspectChatSurface(source);
 if (diagnostic) return {ok: false, diagnostic};
 const notes = placementNotes(message.createSurface.components);
 const sha256 = createHash('sha256').update(bytes).digest('hex');
 if (output) {
  const template = readFileSync(new URL(/* @vite-ignore */ './a2ui-preview.html', import.meta.url), 'utf8');
  writeFileSync(output, template.replace('id="a2ui-source">', `id="a2ui-source">${bytes.toString('base64')}`), {flag: 'wx', mode: 0o600});
 }
 return {ok: true, sha256, fragment: `#sha256=${sha256}`, ...(notes.length && {notes}), ...(output && {preview: output})};
}

let result;
try { result = check(process.argv.slice(2)); }
catch (error) { result = {ok: false, diagnostic: {code: 'file', reason: error.message}}; }
console.log(JSON.stringify(result));
if (!result.ok) process.exitCode = 1;
