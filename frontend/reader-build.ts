import {build,type Plugin} from 'vite';
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';

// A self-contained trusted frame. Only this exact bundle can execute as
// browser JavaScript. The document arrives separately, after load.
async function readerPage(){
 const result=await build({
  configFile:false,publicDir:false,logLevel:'warn',
  define:{'import.meta.url':'"about:blank"','process.env.NODE_ENV':'"production"'},
  build:{write:false,target:'es2022',minify:true,
   lib:{entry:'frontend/src/html-reader/runtime.ts',name:'Reader',formats:['iife']},
   rollupOptions:{output:{codeSplitting:false}},
  },
 });
 const outputs=Array.isArray(result)?result:'output' in result?[result]:[];
 const chunk=outputs.flatMap(r=>r.output).find(file=>file.type==='chunk');
 if(!chunk)throw Error('Missing HTML reader bundle');
 const license=readFileSync('node_modules/@jitl/quickjs-singlefile-browser-release-sync/LICENSE','utf8');
 const js=('/*'+license+'*/\n'+chunk.code).replace(/<\/script/gi,'<\\/script').replace(/\r\n?/g,'\n');
 const hash=createHash('sha256').update(js).digest('base64');
 const policy=`default-src 'none'; script-src 'sha256-${hash}' 'wasm-unsafe-eval'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; connect-src 'none'`;
 return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${policy}"><meta name="referrer" content="no-referrer"></head><body><script>${js}</script></body></html>`;
}

export function htmlReader():Plugin{
 return {
  name:'isolated-html-reader',
  async generateBundle(){
   this.emitFile({type:'asset',fileName:'reader.html',source:await readerPage()});
  },
  configureServer(server){
   server.middlewares.use('/reader.html',async(_req,res)=>{
    res.setHeader('Content-Type','text/html; charset=utf-8');
    res.end(await readerPage());
   });
  },
 };
}
