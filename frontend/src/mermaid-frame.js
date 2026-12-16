const lock = document.createElement("meta");
lock.httpEquiv = "Content-Security-Policy";
lock.content = "script-src 'none'";
document.head.append(lock);
// Classic script in an opaque-origin sandbox. No app bridge, HTML from
// the parent, icon loaders or interaction bindings.
addEventListener('message', async event => {
 if (event.source !== parent) return;
 const {source, dark, id} = event.data;
 try {
  const ink = dark ? '#f0f0f4' : '#1f1f24';
  const line = dark ? '#a9aaf0' : '#5b5da8';
  const fill = dark ? '#34354a' : '#e8e8f5';
  const paper = dark ? '#212127' : '#ffffff';
  mermaid.initialize({
   startOnLoad:false, securityLevel:'strict', suppressErrorRendering:true,
   maxTextSize:6000, maxEdges:90, htmlLabels:false, theme:'base',
   architecture:{fontSize:18, iconSize:60},
   fontFamily:'system-ui, sans-serif',
   themeVariables:{
    archGroupBorderColor:line, archEdgeColor:line, archEdgeArrowColor:line,
    darkMode:dark, background:paper, primaryColor:fill, primaryTextColor:ink,
    primaryBorderColor:line, lineColor:line, textColor:ink, edgeLabelBackground:paper,
    clusterBkg:paper, clusterBorder:line, actorBkg:fill, actorTextColor:ink,
    actorBorder:line, actorLineColor:line, signalColor:line, signalTextColor:ink,
    labelBoxBkgColor:fill, labelTextColor:ink, loopTextColor:ink,
    noteBkgColor:fill, noteTextColor:ink, noteBorderColor:line,
   },
  });
  const {svg} = await mermaid.render('diagram'+id,source);
  if (svg.length > 600000) throw Error();
  const root = new DOMParser().parseFromString(svg,'image/svg+xml').documentElement;
  const {width,height} = root.viewBox.baseVal;
  if (!(width>0 && height>0 && width<=8192 && height<=8192 && width*height<=12000000)
    || root.querySelector('script,a,image,iframe,animate,set,object,embed')
    || /\son\w+\s*=|@import|url\(\s*["']?[^#"'\s]/i.test(svg)) throw Error();
  root.setAttribute('width',Math.ceil(width));
  root.setAttribute('height',Math.ceil(height));
  parent.postMessage({id,svg:new XMLSerializer().serializeToString(root)},'*');
 } catch {
  parent.postMessage({id},'*');
 }
});
