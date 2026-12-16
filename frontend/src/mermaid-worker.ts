import {register, render} from 'pele/core';
import architecture from 'pele/diagrams/architecture';
import flowchart from 'pele/diagrams/flowchart';
import sequence from 'pele/diagrams/sequence';
import {acceptsDiagram} from './mermaid-policy';

register(architecture, flowchart, sequence);

// No DOM, host bridge, custom icon loaders, markup callbacks or links.
// Only a standalone image crosses the worker boundary.
function draw(source:string, dark:boolean) {
 if (!acceptsDiagram(source)) return '';
 const {svg,width,height,links} = render(source,{
  limit:6000, maxEdges:90, outputLimit:600000, responsive:false,
  images:false, links:false, linkSchemes:[], imageSchemes:[],
  fontFamily:'system-ui, sans-serif',
 });
 if (links.length || svg.length>600000 || !(width>0 && height>0 &&
     width<=8192 && height<=8192 && width*height<=12000000)) return '';
 if (/<(?:script|a|image|iframe|animate\w*|set|object|embed|foreignObject|style)\b|\s(?:on\w+|(?:xlink:)?href|src)\s*=|@import|url\(\s*(?!#)/i.test(svg)) return '';
 const ink = dark ? '#f0f0f4' : '#1f1f24';
 const line = dark ? '#a9aaf0' : '#5b5da8';
 const fill = dark ? '#34354a' : '#e8e8f5';
 const paper = dark ? '#212127' : '#ffffff';
 const palette = `--pele-bg:${paper};--pele-fg:${ink};--pele-muted:${ink};--pele-line:${line};--pele-border:${line};--pele-accent:${line};--pele-surface:${fill};--pele-surface-alt:${paper};`;
 return 'data:image/svg+xml;charset=utf-8,'+encodeURIComponent(svg.replace('style="', 'style="'+palette));
}

self.onmessage = ({data})=>{
 try {
  self.postMessage(draw(data.source,data.dark));
 } catch {
  self.postMessage('');
 }
};
