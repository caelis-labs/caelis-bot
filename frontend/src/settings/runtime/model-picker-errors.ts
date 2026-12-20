import type {MessageKey} from "../../i18n/catalogs";


const blocked:Record<string,MessageKey>={
 setup_blocked_worker_catalog_unavailable:'runtime.modelSaveCatalog',
 setup_blocked_worker_model_unavailable:'runtime.modelUnavailable',
 setup_blocked_worker_effort_unsupported:'runtime.modelSaveEffort',
 setup_blocked_worker_tier_unsupported:'runtime.modelSaveSpeed',
 setup_blocked_worker_model_parameters_unavailable:'runtime.modelSaveParameters',
 setup_blocked_worker_selection_persistence_failed:'runtime.modelSavePersistence',
 setup_blocked_worker_configuration_changed:'runtime.modelSaveChanged',
 setup_blocked_worker_runtime_unavailable:'settings.pairRuntimeUnavailable',
 setup_blocked_runtime_not_ready:'settings.pairRuntimeUnavailable',
 setup_blocked_conversation_selection_superseded:'runtime.modelSaveSuperseded',
};

export function modelPickerErrorKey(error:unknown):MessageKey {
 if(error instanceof Error){
  const code='code' in error&&typeof error.code==='string'?error.code:error.message;
  if(Object.hasOwn(blocked,code))return blocked[code];
  if('receipt' in error&&error.receipt&&typeof error.receipt==='object'&&'outcome' in error.receipt&&error.receipt.outcome==='conflicted')
   return 'runtime.modelSaveChanged';
 }
 return 'runtime.modelSaveUnconfirmed';
}
