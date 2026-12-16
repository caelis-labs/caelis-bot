/// <reference types="vite/client" />
import {getDocument,GlobalWorkerOptions,type PDFPageProxy} from 'pdfjs-dist/legacy/build/pdf.mjs';
import worker from 'pdfjs-dist/legacy/build/pdf.worker.min.mjs?url';

GlobalWorkerOptions.workerSrc=worker;
export function loadPDF(data:string){
 const bytes=Uint8Array.from(atob(data.slice(data.indexOf(',')+1)),c=>c.charCodeAt(0));
 return getDocument({data:bytes,enableXfa:false,useWasm:false,disableAutoFetch:true,maxImageSize:24_000_000});
}

// Draw a single raster page. No PDF viewer chrome, actions, scripting,
// annotation links or remote document URL enter the host WebView.
export async function paintPDF(sheet:PDFPageProxy,canvas:HTMLCanvasElement){
 const base=sheet.getViewport({scale:1});
 const viewport=sheet.getViewport({scale:Math.min(3,3500/Math.max(base.width,base.height))});
 canvas.width=Math.ceil(viewport.width);
 canvas.height=Math.ceil(viewport.height);
 await sheet.render({canvas,viewport}).promise;
}
