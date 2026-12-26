// Transparent, test-only HTTP fault relay. All product responses originate at B.
import http from 'node:http';
export async function faultRelay(address){
 const target=new URL(address);let armed,held;const effects=[];
 const server=http.createServer((incoming,outgoing)=>{
  if(incoming.url==='/worker/v1/pair'&&armed?.kind==='pair-before'){
   effects.push({kind:'pair-before',action:'pair',forwarded:0});armed=undefined;
   incoming.resume();incoming.once('end',()=>outgoing.destroy());return;
  }
  if(incoming.url==='/worker/v1/pair'&&armed?.kind==='pair-after'){
   const effect={kind:'pair-after',action:'pair',responseLost:false};effects.push(effect);armed=undefined;
   const request=http.request({hostname:target.hostname,port:target.port,path:incoming.url,method:incoming.method,headers:{...incoming.headers,host:target.host}},response=>{
    effect.status=response.statusCode;response.resume();response.once('end',()=>{effect.responseLost=true;outgoing.destroy()});
   });request.on('error',()=>outgoing.destroy());incoming.pipe(request);return;
  }
  let selected,prefix='',upstream,startChunks;
  upstream=http.request({hostname:target.hostname,port:target.port,path:incoming.url,method:incoming.method,headers:{...incoming.headers,host:target.host}},response=>{
   if(incoming.url==='/worker/v1/pair')effects.push({kind:'pair-http-status',status:response.statusCode});
   if(selected?.kind==='drop'){
    response.resume();response.once('end',()=>{selected.responseLost=true;outgoing.destroy();});return;
   }
   outgoing.writeHead(response.statusCode,response.headers);response.pipe(outgoing);
  });
  upstream.on('error',error=>{effects.push({kind:'relay-upstream-error',code:error.code});outgoing.destroy()});
  incoming.on('data',chunk=>{
   if(!prefix){prefix=chunk.subarray(0,8192).toString();const action=prefix.match(/"action":"([^"]+)"/)?.[1];
    if(incoming.url==='/worker/v1/call'&&action&&armed?.action===action){
     selected={kind:armed.kind,action,received:+incoming.headers['content-length'],forwarded:0,cancelled:false};effects.push(selected);armed=undefined;
     // The wire start comes after the files. Capture only the armed synthetic
     // start and keep large bodies out of diagnostic evidence.
     if(action==='start'){
      if(selected.received<=4*1024*1024)startChunks=[];
     }else{
      selected.requestId=prefix.match(/"requestId":"([^"]+)"/)?.[1];
      selected.task=prefix.match(/"ID":"([^"]+)"/)?.[1];
     }
    }
   }
   if(startChunks)startChunks.push(chunk);
   if(selected?.kind==='hold'){
    if(!selected.forwarded){const part=chunk.subarray(0,1024);upstream.write(part);selected.forwarded=part.length;}return;
   }
   upstream.write(chunk);
   if(startChunks)selected.forwarded+=chunk.length;
  });
  // Drain A while delaying the rest on B. Pausing the incoming socket would
  // also hide the client's FIN, making cancellation itself unobservable.
  incoming.on('end',()=>{
   if(startChunks){
    try{
     const {start}=JSON.parse(Buffer.concat(startChunks).toString());
     selected.requestId=start.requestId;selected.task=start.ID;
    }catch{selected.invalidStart=true;} // Missing IDs must fail the journey without dumping payloads.
    startChunks=undefined;
   }
   if(selected?.kind==='hold')held=selected;
   else upstream.end();
  });
  const abort=()=>{if(selected?.kind==='hold')selected.cancelled=true;upstream.destroy();};
  incoming.on('aborted',abort);outgoing.on('close',()=>{if(!outgoing.writableEnded)abort();});
 });
 await new Promise(r=>server.listen(0,'127.0.0.1',r));
 return {url:'http://127.0.0.1:'+server.address().port,effects,
  dropPairBefore(){armed={kind:'pair-before'};},dropPairResponse(){armed={kind:'pair-after'};},
  drop(action){armed={kind:'drop',action};},holdStart(){held=undefined;armed={kind:'hold',action:'start'};},held:()=>held,
  async close(){server.closeAllConnections();await new Promise(r=>server.close(r));},
 };
}
