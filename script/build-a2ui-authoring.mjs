import {mkdirSync, writeFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {build} from 'vite';
import react from '@vitejs/plugin-react';

const directory = 'frontend/dist/a2ui-authoring';
const bundle = async (entry, format, external = [], plugins = []) => {
 const result = await build({
  configFile: false, plugins,
  define: {'process.env.NODE_ENV': JSON.stringify('production')},
  ...((format === 'es' || entry.endsWith('chat-a2ui-channel.ts')) && {resolve: {conditions: ['node', 'module', 'production'], mainFields: ['module', 'main']}}),
  logLevel: 'warn', publicDir: false,
  build: {write: false, target: 'es2022', cssCodeSplit: false, minify: true,
   lib: {entry: resolve(entry), name: entry.endsWith('chat-a2ui-channel.ts') ? 'A2uiChannel' : 'A2uiPreview', formats: [format]},
   rollupOptions: {external, output: {codeSplitting: false}},
  },
 });
 return result.flatMap(item => item.output);
};

const [cli, preview, channel] = await Promise.all([
 bundle('script/check-chat-a2ui.mjs', 'es', ['node:fs', 'node:crypto', 'fs', 'path']),
 bundle('frontend/src/a2ui-author-preview.tsx', 'iife', [], [react()]),
 bundle('frontend/src/chat-a2ui-channel.ts', 'iife'),
]);
const js = preview.find(file => file.type === 'chunk').code.replace(/<\/script/gi, '<\\/script');
const css = preview.find(file => file.fileName.endsWith('.css')).source;
mkdirSync(directory, {recursive: true});
writeFileSync(resolve(directory, 'a2ui-check.mjs'), cli.find(file => file.type === 'chunk').code);
writeFileSync(resolve(directory, 'a2ui-preview.html'), `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>A2UI preview</title>
<style>${css}
body{margin:0;color:var(--ink);background:var(--caelis-content);font:15px system-ui,sans-serif}
main{max-width:min(1120px,100%);padding:20px;margin:auto;box-sizing:border-box;container:chat-content / inline-size}
label{display:block;margin:0 0 12px}
</style>
<div id="root"></div><script type="application/octet-stream" id="a2ui-source"></script><script>${js}</script></html>`);

writeFileSync('frontend/dist/a2ui-channel.js', channel.find(file => file.type === 'chunk').code);
