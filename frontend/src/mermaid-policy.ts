// Keep configuration, HTML, resource-bearing shapes, links and user CSS
// outside the renderer. Count fan-out separately from explicit edge tokens.
export function acceptsDiagram(source: string) {
 if (source.length > 6000 || !/^\s*(?:sequenceDiagram|architecture-beta|flowchart|graph)(?=\s|$)/i.test(source)) return false;
 if (/%%\s*\{|@\s*\{|<\/?[a-z!]|[\\\u0000]|:\/\/|\/\/|\b(?:click|links?|href|callback|script|javascript|classDef|linkStyle|style)\b|\b(?:data:|(?:url|image)\s*\()/i.test(source)) return false;
 if (/&|#\w+;|:::|\$\$/.test(source)) return false;
 const lines = source.split(/[;\r\n]/);
 return lines.length <= 120 && lines.every(line => line.length <= 300)
  && (source.match(/--|==|~~|\.\.|->|=>/g)?.length ?? 0) <= 90
  && (source.match(/\b(?:subgraph|loop|alt|par|opt|rect|critical|break|group)\b/gi)?.length ?? 0) <= 20;
}
