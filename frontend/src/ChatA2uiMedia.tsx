import {createComponentImplementation} from '@a2ui/react';
import {ArrowRightIcon} from '@phosphor-icons/react/dist/csr/ArrowRight';
import {CheckCircleIcon} from '@phosphor-icons/react/dist/csr/CheckCircle';
import {CircleNotchIcon} from '@phosphor-icons/react/dist/csr/CircleNotch';
import {EnvelopeSimpleIcon} from '@phosphor-icons/react/dist/csr/EnvelopeSimple';
import {FolderSimpleIcon} from '@phosphor-icons/react/dist/csr/FolderSimple';
import {GearIcon} from '@phosphor-icons/react/dist/csr/Gear';
import {InfoIcon} from '@phosphor-icons/react/dist/csr/Info';
import {LockSimpleIcon} from '@phosphor-icons/react/dist/csr/LockSimple';
import {PaperPlaneTiltIcon} from '@phosphor-icons/react/dist/csr/PaperPlaneTilt';
import {QuestionIcon} from '@phosphor-icons/react/dist/csr/Question';
import avatar from '../assets/caelis-avatar-v1.svg?inline';
import {chatIcon, chatImage} from './chat-a2ui-catalog';

const icons = {
 arrowForward: ArrowRightIcon,
 check: CheckCircleIcon,
 folder: FolderSimpleIcon,
 help: QuestionIcon,
 info: InfoIcon,
 lock: LockSimpleIcon,
 mail: EnvelopeSimpleIcon,
 refresh: CircleNotchIcon,
 send: PaperPlaneTiltIcon,
 settings: GearIcon,
};

export const chatIconView = createComponentImplementation(chatIcon, ({props}) => {
 const Icon = icons[props.name];
 return <span className="chat-a2ui-icon" data-variant={props.variant} data-tone={props.tone} style={{flex: props.weight}} aria-hidden="true"><Icon/></span>;
});

const objectFit = {contain: 'contain', cover: 'cover', fill: 'fill', none: 'none', scaleDown: 'scale-down'} as const;

export const chatImageView = createComponentImplementation(chatImage, ({props}) =>
 <img className="chat-a2ui-image" data-variant={props.variant} src={avatar} alt={props.description ?? ''}
  style={{flex: props.weight, objectFit: objectFit[props.fit ?? 'fill']}}/>);
