import type {MessageKey} from '../../i18n/catalogs';
import {nativeMessageKey} from '../../presentation-errors.ts';

const blocked:Record<string,MessageKey>={
 setup_blocked_worker_catalog_unavailable:'runtime.modelSaveCatalog',
 setup_blocked_worker_model_unavailable:'runtime.modelUnavailable',
 setup_blocked_worker_effort_unsupported:'runtime.modelSaveEffort',
 setup_blocked_worker_tier_unsupported:'runtime.modelSaveSpeed',
 setup_blocked_worker_model_parameters_unavailable:'runtime.modelSaveParameters',
 setup_blocked_worker_selection_persistence_failed:'runtime.modelSavePersistence',
 setup_blocked_worker_configuration_changed:'runtime.modelSaveChanged',
 setup_blocked_runtime_recovery_required:'settings.codexInstallBlocked',
 setup_blocked_conversation_selection_superseded:'runtime.modelSaveSuperseded',
};

function setupCode(error:Error):string {
 if('code' in error&&typeof error.code==='string')return error.code;
 if(error.name!=='RuntimeError')return '';
 // Wails serializes SetupBlockedError in RuntimeError.cause. Require the
 // full shape to distinguish other rejections, and never render its Message.
 const cause=error.cause;
 if(cause&&typeof cause==='object'&&'Code' in cause&&typeof cause.Code==='string'&&'Message' in cause&&typeof cause.Message==='string')
  return 'setup_blocked_'+cause.Code;
 return '';
}

function setupErrorKey(error:unknown,context:'model'|'runtime'):MessageKey|undefined {
 if(error instanceof Error){
  const code=setupCode(error);
  if(code==='setup_blocked_runtime_not_ready'||code==='setup_blocked_worker_runtime_unavailable')
   return context==='model'?'settings.pairRuntimeUnavailable':'host.completeRuntimeConnectionFirst';
  if(Object.hasOwn(blocked,code))return blocked[code];
  if(context==='model'&&'receipt' in error&&error.receipt&&typeof error.receipt==='object'&&'outcome' in error.receipt&&error.receipt.outcome==='conflicted')
   return 'runtime.modelSaveChanged';
 }
}

export function modelPickerErrorKey(error:unknown):MessageKey {
 return setupErrorKey(error,'model')??'runtime.modelSaveUnconfirmed';
}

export function runtimeActionErrorKey(error:unknown):MessageKey {
 return setupErrorKey(error,'runtime')??nativeMessageKey(error,[
  'runtime.selectModel','runtime.modelUnavailable',
  'host.programLocationRequiresFullPath','host.dataDirectoryRequiresFullPath',
  'host.enterCaelisFullPath','host.caelisPathNotExecutable','host.caelisNotFoundInstallOrSelect',
  'host.caelisDataDirFullPath','host.installCodexFirst','host.cannotOpenBrowser',
  'host.changeBotModelBeforeRemove','host.changeBotModelBeforeDisconnect',
  'host.waitWorkEndReconcile','host.pendingWorkOrReviewRemaining','host.pendingRemindersRemaining',
  'host.workerCatalogUnavailable','host.selectAvailableModel','host.completeRuntimeConnectionFirst',
  'host.caelisBundledUpdate','host.autoInstallDefaultPathOnly','host.updateResultUnconfirmed',
 ])??'runtime.actionUnconfirmed';
}
