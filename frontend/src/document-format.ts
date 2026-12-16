// Keep in sync with desktop.documentKind. This only chooses a UI. File
// ownership, type and launch checks are repeated on the resolved host file.
export const documentText=(name:string)=>/\.(a2ui|txt|md|markdown|json|jsonl|sql|log|csv|tsv|ya?ml|xml|toml|ini|sh|py|go|swift|js|ts|tsx|css|html?|mdx|rst|conf|cfg|properties|env|lock|rs|c|cpp|h|hpp|m|mm|java|kt|rb|php|cs|lua|r|vue|svelte|jsx|mjs|cjs|scss|less|zsh|bash|bat|ps1|jsonc|json5|mod|sum|graphql|proto|gradle|dockerfile|gitignore|editorconfig)$/i.test(name)
 ||/^(makefile|dockerfile|license|readme|gemfile|procfile|justfile)$/i.test(name);
export const canPreview=(name:string)=>documentText(name)||/\.(docx|xlsx|pptx|pdf|png|jpe?g|gif|webp)$/i.test(name);
export const canOpenExternally=(name:string)=>/\.(md|markdown|txt|log|json|csv|tsv|ya?ml|toml|pdf|rtf|docx?|xlsx?|pptx?|odt|ods|odp|pages|numbers|key|epub|png|gif|jpe?g|webp|heic|bmp|tiff?|mp4|mov|m4v|wav|mp3|m4a|ogg|flac)$/i.test(name);

export type DocumentPreview={text:string;truncated:boolean;kind?:string;data?:string;size?:number};

// Parse in inert template content. Never attach source nodes to the host
// document. Only static HTML and inline raster images enter the opaque frame.
const tags=new Set('main header footer section article aside nav div span p a h1 h2 h3 h4 h5 h6 em i strong b u s code pre kbd blockquote cite small sup sub mark time abbr ul ol li dl dt dd table thead tbody tfoot tr th td caption colgroup col figure figcaption img br hr details summary style address q del ins samp var wbr ruby rt bdi bdo'.split(' '));
const attributes=new Set('class id title lang dir style width height alt colspan rowspan scope span start type open role'.split(' '));
const inlineRaster=/^data:image\/(?:png|jpeg|gif|webp);base64,[a-z\d+\/=\s]+$/i;
const unsafeStyle=/@import|url\s*\(|image-set\s*\(|\\/i;
const policy="default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; connect-src 'none'";
export function staticReport(source:string) {
 const template=document.createElement('template');
 template.innerHTML=source;
 const elements=template.content.querySelectorAll('*');
 if(elements.length>80000)return '';
 for(const el of elements){
  if(el.namespaceURI!=='http://www.w3.org/1999/xhtml'||!tags.has(el.localName)){
   el.remove();continue;
  }
  if(el.localName==='style'&&unsafeStyle.test(el.textContent??'')){el.remove();continue;}
  for(const {name,value} of Array.from(el.attributes)){
   if(el.localName==='img'&&name==='src'&&inlineRaster.test(value))continue;
   if(!attributes.has(name)||name==='style'&&unsafeStyle.test(value))el.removeAttribute(name);
  }
 }
 return '<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="'+policy+'">'+
  '<meta name="referrer" content="no-referrer"><style>img{max-width:100%;height:auto}body{overflow-wrap:anywhere}</style></head><body>'+
  template.innerHTML+'</body></html>';
}

// A bounded table preview. Quoted delimiters, CRLF, double quotes and
// embedded newlines stay in their own cell. The source remains selectable.
export function delimitedTable(source:string,delimiter:string) {
 const rows:string[][]=[];
 let row:string[]=[],field='',quoted=false,cells=0;
 const finish=()=>{row.push(field);field='';cells++;};
 const text=source.replace(/^\uFEFF/,'');
 for(let i=0;i<text.length;i++){
  if(rows.length>=500||row.length>=100||cells>=5000)return {rows,limited:true};
  const c=text[i];
  if(c==='"'&&quoted&&text[i+1]==='"'){field+='"';i++;}
  else if(c==='"'&&(quoted||!field))quoted=!quoted;
  else if(!quoted&&c===delimiter)finish();
  else if(!quoted&&(c==='\r'||c==='\n')){
   if(c==='\r'&&text[i+1]==='\n')i++;
   finish();rows.push(row);row=[];
  }else field+=c;
 }
 if(row.length||field||text.endsWith('"')){finish();rows.push(row);}
 return {rows,limited:quoted};
}
