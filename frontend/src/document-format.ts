// Keep in sync with desktop.documentKind. This only chooses a UI. File
// ownership, type and launch checks are repeated on the resolved host file.
export const documentText=(name:string)=>/\.(a2ui|txt|md|markdown|json|jsonl|sql|log|csv|tsv|ya?ml|xml|toml|ini|sh|py|go|swift|js|ts|tsx|css|html?|mdx|rst|conf|cfg|properties|env|lock|rs|c|cpp|h|hpp|m|mm|java|kt|rb|php|cs|lua|r|vue|svelte|jsx|mjs|cjs|scss|less|zsh|bash|bat|ps1|jsonc|json5|mod|sum|graphql|proto|gradle|dockerfile|gitignore|editorconfig)$/i.test(name)
 ||/^(makefile|dockerfile|license|readme|gemfile|procfile|justfile)$/i.test(name);
export const isHTMLDocument=(name:string)=>/\.html?$/i.test(name);
export const documentAction=(name:string,web:boolean)=>isHTMLDocument(name)?(web?'SaveArtifactAs':'OpenHTMLDocument'):'ShowArtifactPreview';
export const canPreview=(name:string)=>documentText(name)&&!isHTMLDocument(name)||/\.(docx|xlsx|pptx|pdf|png|jpe?g|gif|webp)$/i.test(name);
export const canOpenExternally=(name:string)=>/\.(md|markdown|txt|log|json|csv|tsv|ya?ml|toml|pdf|rtf|docx?|xlsx?|pptx?|odt|ods|odp|pages|numbers|key|epub|png|gif|jpe?g|webp|heic|bmp|tiff?|mp4|mov|m4v|wav|mp3|m4a|ogg|flac)$/i.test(name);

export type DocumentPreview={text:string;truncated:boolean;kind?:string;data?:string;size?:number};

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
