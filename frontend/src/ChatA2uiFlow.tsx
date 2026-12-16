import {Fragment} from 'react';
import type {FlowChart} from './chat-a2ui-catalog';

type Edge = NonNullable<FlowChart['edges']>[number];
type Slot = number | Edge;
type Link = {from: number; to: number; label?: string};

// The compiler guarantees forward links and a single root. Reserve a slot
// through every skipped row so a shortcut can never run through a node.
function layout(nodes: string[], edges: Edge[]) {
 const depth: number[] = [0];
 const rows: Slot[][] = [];
 nodes.forEach((_, i) => {
  const id = i + 1;
  const parents = edges.filter(edge => edge.to === id);
  depth[id] = Math.max(0, ...parents.map(edge => depth[edge.from] + 1));
  (rows[depth[id]] ??= []).push(id);
 });
 for (const edge of [...edges].sort((a, b) => a.from - b.from || a.to - b.to)) {
  for (let i = depth[edge.from] + 1; i < depth[edge.to]; i++) {
   // Keep shortcuts to opposite sides of a join on opposite sides of the row.
   const targets = rows[depth[edge.to]].filter(slot => typeof slot === 'number');
   if (targets.indexOf(edge.to) < (targets.length - 1) / 2) {
    const firstNode = rows[i].findIndex(slot => typeof slot === 'number');
    rows[i].splice(firstNode, 0, edge);
   } else rows[i].push(edge);
  }
 }
 return rows.map((slots, i) => {
  const links: Link[] = [];
  for (const edge of edges) {
   if (depth[edge.from] >= i || depth[edge.to] < i) continue;
   const start = depth[edge.from] === i - 1;
   links.push({
    from: rows[i - 1].indexOf(start ? edge.from : edge),
    to: slots.indexOf(depth[edge.to] === i ? edge.to : edge),
    label: start ? edge.label : undefined,
   });
  }
  links.sort((a, b) => a.from - b.from || a.to - b.to);
  return {slots, links};
 });
}

const center = (index: number, count: number) => 100 * (index + .5) / count;

// Split each connection around a normal-flow HTML label row. Grid tracks
// and SVG share the same fractional centers even after wrapping or zoom.
function Curves({lines}: {lines: [number, number][]}) {
 const bridges = lines.map(([x, y], i) => lines.slice(0, i).some(([a, b]) => a < x && b > y));
 return <svg viewBox="0 0 100 100" preserveAspectRatio="none" focusable="false"
  className={bridges.includes(true) ? 'chat-a2ui-crossing' : undefined}>
  {lines.map(([x, y], i) => {
   const d = `M${x} 0 C${x} 55 ${y} 45 ${y} 100`;
   // A small knockout distinguishes crossing paths from a join at a node.
   return <Fragment key={i}>
    {bridges[i] && <path className="chat-a2ui-bridge" vectorEffect="non-scaling-stroke" d={d}/>}
    <path vectorEffect="non-scaling-stroke" d={d}/>
   </Fragment>;
  })}
 </svg>;
}

function Connections({links, sources, targets}: {links: Link[]; sources: number; targets: number}) {
 const labeled = links.some(link => link.label);
 return <div className="chat-a2ui-connectors">
  {labeled && <>
   <Curves lines={links.map(({from}, i) => [center(from, sources), center(i, links.length)])}/>
   <div className="chat-a2ui-links">
    {links.map(({label}, i) => <div key={i}>{label && <span dir="auto">{label}</span>}</div>)}
   </div>
  </>}
  <Curves lines={links.map(({from, to}, i) => [
   labeled ? center(i, links.length) : center(from, sources), center(to, targets),
  ])}/>
 </div>;
}

export function ChatA2uiFlow({title, nodes, edges}: FlowChart) {
 const paths = edges ?? nodes.slice(1).map((_, i): Edge => ({from: i + 1, to: i + 2}));
 const rows = layout(nodes, paths);
 const lanes = Math.max(...rows.map(({slots, links}) => Math.max(slots.length, links.length)));
 return <figure className="chat-a2ui-flow" data-a2ui-width="fill">
  {title && <figcaption>{title}</figcaption>}
  <div className="chat-a2ui-flow-body" data-lanes={lanes}>
   <div aria-hidden="true" className="chat-a2ui-diagram">
    {rows.map(({slots, links}, i) => <Fragment key={i}>
     {i > 0 && <Connections links={links} sources={rows[i - 1].slots.length} targets={slots.length}/>}
     <div className="chat-a2ui-level">
      {slots.map((slot, j) => typeof slot === 'number' ?
       <div key={j} className="chat-a2ui-node"><b>{slot}</b><span dir="auto">{nodes[slot - 1]}</span></div> :
       <div key={j} className="chat-a2ui-through"/>)}
     </div>
    </Fragment>)}
   </div>
   <ol className="chat-a2ui-paths">
    {nodes.map((node, i) => <li key={i}>
     <strong>{node}</strong>
     {paths.filter(edge => edge.from === i + 1).map(({to, label}) =>
      <div key={to}>{label} → {to}. {nodes[to - 1]}</div>)}
    </li>)}
   </ol>
  </div>
 </figure>;
}
