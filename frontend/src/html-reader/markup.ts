// Only detached template content is parsed. The same rules apply to the
// initial document and every piece of markup produced by a guest script.
const tags=new Set(('main header footer section article aside nav div span p a h1 h2 h3 h4 h5 h6 em i strong b u s code pre kbd blockquote cite small sup sub mark time abbr ul ol li dl dt dd table thead tbody tfoot tr th td caption colgroup col figure figcaption img br hr details summary style address q del ins samp var wbr ruby rt bdi bdo '+
 'button input textarea select option label dialog').split(' '));
const attributes=new Set('class id title lang dir style width height alt colspan rowspan scope span start open role for value placeholder checked disabled selected readonly hidden min max step tabindex'.split(' '));
const svgTags=new Set('svg g path circle rect line polyline polygon ellipse title'.split(' '));
const svgAttributes=new Set('viewBox d x y x1 x2 y1 y2 cx cy r rx ry points transform stroke-width stroke-linejoin stroke-linecap'.split(' '));
const inlineRaster=/^data:image\/(?:png|jpeg|gif|webp);base64,[a-z\d+/=\s]+$/i;
const unsafeStyle=/@import|url\s*\(|image-set\s*\(|\\/i;
export const events=['click','input','change','keydown','keyup'];
export const maxElements=80000;
export const baseStyle='img{max-width:100%;height:auto}body{overflow-wrap:anywhere}';

function allowed(el:Element,svg:boolean,name:string,value:string){
 if(name==='style')return !unsafeStyle.test(value);
 if(svg&&(name==='stroke'||name==='fill'))return /^(?:#[\da-f]+|[a-z]+)$/i.test(value);
 if(svg&&svgAttributes.has(name))return true;
 if(name==='type'){
  if(el.localName==='input')return /^(?:search|text|number|range|radio|checkbox|button)$/i.test(value);
  return el.localName==='ol'||el.localName==='li'||el.localName==='button';
 }
 if(el.localName==='img'&&name==='src')return inlineRaster.test(value);
 return attributes.has(name)||/^aria-/.test(name);
}

export const handlers=new WeakMap<Element,Map<string,string>>();
export const dialogForms=new WeakSet<Element>();
export function parseMarkup(source:string,limit=maxElements){
 const template=document.createElement('template');
 template.innerHTML=source;
 const nodes=template.content.querySelectorAll('*');
 if(nodes.length>limit)return null;
 const scripts:string[]=[];
 let interactive=false;
 for(const el of nodes){
  // Named controls can shadow a form's own properties. Never use instance
  // methods on an untrusted form or attach a submittable form to the DOM.
  if(el instanceof HTMLFormElement){
   if(Element.prototype.getAttribute.call(el,'method')?.toLowerCase()==='dialog'){
    const group=template.content.ownerDocument.createElement('div');
    const range=template.content.ownerDocument.createRange();
    range.selectNodeContents(el);
    group.append(range.extractContents());
    dialogForms.add(group);
    Element.prototype.replaceWith.call(el,group);
    interactive=true;
   }else Element.prototype.remove.call(el);
   continue;
  }
  const html=el.namespaceURI==='http://www.w3.org/1999/xhtml';
  const svg=el.namespaceURI==='http://www.w3.org/2000/svg';
  const tag=el.localName;
  if(html&&tag==='script'&&!el.hasAttribute('src')&&/^(?:(?:application|text)\/javascript)?$/i.test(el.getAttribute('type')?.trim()??'')){
   scripts.push(el.textContent??'');
   interactive=true;
  }
  if(!(html&&tags.has(tag)||svg&&svgTags.has(tag))||tag==='style'&&unsafeStyle.test(el.textContent??'')){
   el.remove();continue;
  }
  for(const {name,value} of Array.from(el.attributes)){
   if(name.startsWith('on')&&events.includes(name.slice(2))){
    const map=handlers.get(el)??new Map<string,string>();
    map.set(name.slice(2),value);
    handlers.set(el,map);
    interactive=true;
   }
   if(!allowed(el,svg,name,value))el.removeAttribute(name);
  }
  if(html&&(tag==='input'||tag==='textarea'))el.setAttribute('autocomplete','off');
 }
 return {template,interactive,scripts};
}

const staticPolicy="default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; connect-src 'none'";
export function prepareReport(source:string){
 const report=parseMarkup(source);
 if(!report)return null;
 if(report.interactive)return {interactive:true as const};
 const page='<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="'+staticPolicy+'">'+
  '<meta name="referrer" content="no-referrer"><style>'+baseStyle+'</style></head><body>'+
  report.template.innerHTML+'</body></html>';
 return {interactive:false as const,page};
}
