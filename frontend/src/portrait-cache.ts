// One origin-wide budget, including stale outfits and previous recipe versions.
// 128 raw RGBA frames = 8 MiB of payload, excluding database overhead.
const limit=128;
const recipe='portrait-3';
let database:Promise<IDBDatabase>|undefined;
function open(){
 return database??=new Promise<IDBDatabase>((resolve,reject)=>{
  const request=indexedDB.open('caelis-model-portraits',2);
  request.onupgradeneeded=()=>{
   // Drop the previous probe's larger cache on upgrade.
   const db=request.result;
   if(db.objectStoreNames.contains('frames'))db.deleteObjectStore('frames');
   db.createObjectStore('frames').createIndex('created','created');
  };
  request.onerror=request.onblocked=()=>reject();
  request.onsuccess=()=>{
   const db=request.result;
   db.onversionchange=()=>{db.close();database=undefined;};
   resolve(db);
  };
 });
}

export function frameCache(identity:string){
 let disabled=false;
 const prefix=recipe+'/'+identity+'/';
 return {
  async read(frame:number){
   if(disabled)return;
   let timer:ReturnType<typeof setTimeout>|undefined;
   try{
    // A blocked storage process must not strand the visible pose.
    return await new Promise<ImageData|undefined>((resolve,reject)=>{
     // A slow get on an open database ends the prefix scan. Keep
     // subsequent writes available to repair the missing suffix.
     let opened=false;
     timer=setTimeout(()=>opened?resolve(undefined):reject(),300);
     void open().then(db=>{
      if(disabled)return;
      opened=true;
      const request=db.transaction('frames').objectStore('frames').get(prefix+frame);
      request.onerror=()=>reject();
      request.onsuccess=()=>{
       const bytes=request.result?.bytes;
       resolve(bytes instanceof Uint8ClampedArray&&bytes.length===65536?new ImageData(bytes.slice(),128,128):undefined);
      };
     }).catch(reject);
    });
   }catch{disabled=true;}
   finally{clearTimeout(timer);}
  },
  async write(frame:number,image:ImageData){
   if(disabled)return;
   try{
    const db=await open();
    const tx=db.transaction('frames','readwrite');
    tx.onabort=()=>{disabled=true;};
    const store=tx.objectStore('frames');
    store.put({created:Date.now(),bytes:image.data},prefix+frame);
    const count=store.count();
    count.onsuccess=()=>{
     if(count.result<=limit)return;
     const oldest=store.index('created').openKeyCursor();
     // Evict a whole other clip. Evicting its frames one at a time
     // can punch holes in the very loop we are just completing.
     oldest.onsuccess=()=>{
      const cursor=oldest.result;
      if(!cursor)return;
      const key=String(cursor.primaryKey);
      if(key.startsWith(prefix)){cursor.continue();return;}
      const victim=key.slice(0,key.lastIndexOf('/')+1);
      store.delete(IDBKeyRange.bound(victim,victim+'\uffff'));
     };
    };
   }catch{disabled=true;}
  }
 };
}
