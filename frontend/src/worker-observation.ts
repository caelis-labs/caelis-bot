import type {Item, WorkerTaskChanges, WorkerTaskObservation} from './backend/contract';

// WorkerTaskUpdates in internal/backend/worker_view.go limits the caller's
// checkpoint, not the returned window. Native rows precede archived notices.
const checkpointLimit = 512;
type CachedRow = {revision: string; item: Item};

// Create one cache per mounted task. Only advertise revisions whose complete
// rows we can reuse. The host supplies all other rows on the same delta route.
export function createWorkerObservationReader(
 taskID: string,
 readChanges: (known: Record<string, string>) => Promise<WorkerTaskChanges>,
 readFull: () => Promise<WorkerTaskObservation>,
) {
 let cache = new Map<string, CachedRow>();
 let incremental = true;
 return async (): Promise<WorkerTaskObservation> => {
  if (!incremental) return readFull();
  const known = Object.fromEntries(Array.from(cache, ([key, row]) => [key, row.revision]));
  const changes = await readChanges(known);
  if (!changes?.observation) {
   incremental = false;
   cache.clear();
   return readFull();
  }
  const {observation, rows} = changes;
  if (observation.task?.id !== taskID) throw new Error('worker_observation_identity_changed');
  const updated = new Map(observation.items.map(item => [item.id, item]));
  const next = new Map<string, CachedRow>();
  const items: Item[] = [];
  for (const {id, revision} of rows) {
   const cached = cache.get(id);
   const item = updated.get(id) ?? (cached?.revision === revision ? cached.item : undefined);
   if (!item) {
    // An incomplete delta must not publish an old row under a new revision.
    cache.clear();
    return readFull();
   }
   items.push(item);
   if (next.size < checkpointLimit) next.set(id, {item, revision});
  }
  cache = next;
  return {...observation, items};
 };
}
