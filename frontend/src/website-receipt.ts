import type {WorkURLReceipt} from './backend/contract';

// The page and its original operation can be read concurrently after reload.
// A slower read cannot reopen a settled submission or release another ID.
export function websiteReceipt(previous:WorkURLReceipt|null,id:string,next?:WorkURLReceipt):WorkURLReceipt{
 const prior=previous?.requestId===id ? previous : null;
 if(prior?.outcome==='accepted'||prior?.outcome==='rejected')return prior;
 if(next?.requestId===id && (!prior?.fingerprint||prior.fingerprint===next.fingerprint))return next;
 return prior??{requestId:id,fingerprint:'',outcome:'unknown'};
}
