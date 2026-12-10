import type { SetupState } from '../../backend/contract';
import { SetupButton } from '../../SetupLoading';
import {ModelRows,ModelParameters} from './ModelPicker';
import type {ModelSelection} from './types';
import { useI18n } from '../../i18n';

// Both runtimes confirm a model after installation and authentication.
export function ExistingSetupModels({models, selectedModel, parameters, disabled, busy=false, onSelect, onParameters, onContinue}: {
 models: SetupState['models']; selectedModel: string; parameters?:ModelSelection; disabled: boolean; busy?:boolean;
 onSelect: (model: string) => void; onParameters:(patch:Partial<ModelSelection>)=>void; onContinue: () => void;
}) {
 const {t}=useI18n();
 const available=models.filter(m=>!m.noAuth);
 return <>
  <ModelRows models={available.map(m=>({model:m.value,name:m.label}))} value={selectedModel} disabled={disabled} onSelect={onSelect}/>
  {parameters&&<ModelParameters key={selectedModel} model={available.find(m=>m.value===selectedModel)?.parameters??undefined} value={parameters} disabled={disabled} onChange={onParameters}/>}
  <div className="setup-end"><SetupButton className="primary" busy={busy} disabled={disabled||!available.some(m=>m.value===selectedModel)} onClick={onContinue}>{t('settings.setupNext')}</SetupButton></div>
 </>;
}
