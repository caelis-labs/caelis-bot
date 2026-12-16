import {useContext, useEffect, useState, type CSSProperties} from 'react';
import {createComponentImplementation} from '@a2ui/react';
import {IconApi, ImageApi} from '@a2ui/web_core/catalogs/basic/v1';
import {ArrowLeftIcon} from '@phosphor-icons/react/dist/csr/ArrowLeft';
import {ArrowRightIcon} from '@phosphor-icons/react/dist/csr/ArrowRight';
import {BellIcon} from '@phosphor-icons/react/dist/csr/Bell';
import {BellSlashIcon} from '@phosphor-icons/react/dist/csr/BellSlash';
import {CalendarBlankIcon} from '@phosphor-icons/react/dist/csr/CalendarBlank';
import {CalendarDotsIcon} from '@phosphor-icons/react/dist/csr/CalendarDots';
import {CameraIcon} from '@phosphor-icons/react/dist/csr/Camera';
import {CheckCircleIcon} from '@phosphor-icons/react/dist/csr/CheckCircle';
import {CircleNotchIcon} from '@phosphor-icons/react/dist/csr/CircleNotch';
import {CreditCardIcon} from '@phosphor-icons/react/dist/csr/CreditCard';
import {DotsThreeIcon} from '@phosphor-icons/react/dist/csr/DotsThree';
import {DotsThreeVerticalIcon} from '@phosphor-icons/react/dist/csr/DotsThreeVertical';
import {DownloadSimpleIcon} from '@phosphor-icons/react/dist/csr/DownloadSimple';
import {EnvelopeSimpleIcon} from '@phosphor-icons/react/dist/csr/EnvelopeSimple';
import {EyeIcon} from '@phosphor-icons/react/dist/csr/Eye';
import {EyeSlashIcon} from '@phosphor-icons/react/dist/csr/EyeSlash';
import {FastForwardIcon} from '@phosphor-icons/react/dist/csr/FastForward';
import {FolderSimpleIcon} from '@phosphor-icons/react/dist/csr/FolderSimple';
import {GearIcon} from '@phosphor-icons/react/dist/csr/Gear';
import {HeartIcon} from '@phosphor-icons/react/dist/csr/Heart';
import {HeartBreakIcon} from '@phosphor-icons/react/dist/csr/HeartBreak';
import {HouseIcon} from '@phosphor-icons/react/dist/csr/House';
import {ImageIcon} from '@phosphor-icons/react/dist/csr/Image';
import {InfoIcon} from '@phosphor-icons/react/dist/csr/Info';
import {ListIcon} from '@phosphor-icons/react/dist/csr/List';
import {LockSimpleIcon} from '@phosphor-icons/react/dist/csr/LockSimple';
import {LockSimpleOpenIcon} from '@phosphor-icons/react/dist/csr/LockSimpleOpen';
import {MagnifyingGlassIcon} from '@phosphor-icons/react/dist/csr/MagnifyingGlass';
import {MapPinIcon} from '@phosphor-icons/react/dist/csr/MapPin';
import {PaperPlaneTiltIcon} from '@phosphor-icons/react/dist/csr/PaperPlaneTilt';
import {PaperclipIcon} from '@phosphor-icons/react/dist/csr/Paperclip';
import {PauseIcon} from '@phosphor-icons/react/dist/csr/Pause';
import {PencilSimpleIcon} from '@phosphor-icons/react/dist/csr/PencilSimple';
import {PhoneIcon} from '@phosphor-icons/react/dist/csr/Phone';
import {PlayIcon} from '@phosphor-icons/react/dist/csr/Play';
import {PlusIcon} from '@phosphor-icons/react/dist/csr/Plus';
import {PrinterIcon} from '@phosphor-icons/react/dist/csr/Printer';
import {QuestionIcon} from '@phosphor-icons/react/dist/csr/Question';
import {RewindIcon} from '@phosphor-icons/react/dist/csr/Rewind';
import {ShareNetworkIcon} from '@phosphor-icons/react/dist/csr/ShareNetwork';
import {ShoppingCartIcon} from '@phosphor-icons/react/dist/csr/ShoppingCart';
import {SkipBackIcon} from '@phosphor-icons/react/dist/csr/SkipBack';
import {SkipForwardIcon} from '@phosphor-icons/react/dist/csr/SkipForward';
import {SpeakerHighIcon} from '@phosphor-icons/react/dist/csr/SpeakerHigh';
import {SpeakerLowIcon} from '@phosphor-icons/react/dist/csr/SpeakerLow';
import {SpeakerNoneIcon} from '@phosphor-icons/react/dist/csr/SpeakerNone';
import {SpeakerXIcon} from '@phosphor-icons/react/dist/csr/SpeakerX';
import {StarIcon} from '@phosphor-icons/react/dist/csr/Star';
import {StarHalfIcon} from '@phosphor-icons/react/dist/csr/StarHalf';
import {StopIcon} from '@phosphor-icons/react/dist/csr/Stop';
import {TrashIcon} from '@phosphor-icons/react/dist/csr/Trash';
import {UploadSimpleIcon} from '@phosphor-icons/react/dist/csr/UploadSimple';
import {UserIcon} from '@phosphor-icons/react/dist/csr/User';
import {UserCircleIcon} from '@phosphor-icons/react/dist/csr/UserCircle';
import {WarningIcon} from '@phosphor-icons/react/dist/csr/Warning';
import {WarningCircleIcon} from '@phosphor-icons/react/dist/csr/WarningCircle';
import {XIcon} from '@phosphor-icons/react/dist/csr/X';
import avatar from '../assets/caelis-avatar-v1.svg?inline';
import {chatIcon} from './chat-a2ui-catalog';
import {ChatA2uiMediaScope} from './ChatA2uiMediaScope';
import {mediaReference, resolveMediaURL, retainedChatImage, selectedPreviewImage} from './chat-a2ui-media';
import {useImageURL} from './MediaMessage';
import {useI18n} from './i18n';

type StandardIconName = typeof IconApi.schema.shape.name.options[0]['_output'];
const icons = {
 accountCircle: UserCircleIcon,
 add: PlusIcon,
 arrowBack: ArrowLeftIcon,
 arrowForward: ArrowRightIcon,
 attachFile: PaperclipIcon,
 calendarToday: CalendarBlankIcon,
 call: PhoneIcon,
 camera: CameraIcon,
 check: CheckCircleIcon,
 close: XIcon,
 delete: TrashIcon,
 download: DownloadSimpleIcon,
 edit: PencilSimpleIcon,
 event: CalendarDotsIcon,
 error: WarningCircleIcon,
 fastForward: FastForwardIcon,
 favorite: HeartIcon,
 favoriteOff: HeartBreakIcon,
 folder: FolderSimpleIcon,
 help: QuestionIcon,
 home: HouseIcon,
 info: InfoIcon,
 locationOn: MapPinIcon,
 lock: LockSimpleIcon,
 lockOpen: LockSimpleOpenIcon,
 mail: EnvelopeSimpleIcon,
 menu: ListIcon,
 moreVert: DotsThreeVerticalIcon,
 moreHoriz: DotsThreeIcon,
 notificationsOff: BellSlashIcon,
 notifications: BellIcon,
 pause: PauseIcon,
 payment: CreditCardIcon,
 person: UserIcon,
 phone: PhoneIcon,
 photo: ImageIcon,
 play: PlayIcon,
 print: PrinterIcon,
 refresh: CircleNotchIcon,
 rewind: RewindIcon,
 search: MagnifyingGlassIcon,
 send: PaperPlaneTiltIcon,
 settings: GearIcon,
 share: ShareNetworkIcon,
 shoppingCart: ShoppingCartIcon,
 skipNext: SkipForwardIcon,
 skipPrevious: SkipBackIcon,
 star: StarIcon,
 starHalf: StarHalfIcon,
 starOff: StarIcon,
 stop: StopIcon,
 upload: UploadSimpleIcon,
 visibility: EyeIcon,
 visibilityOff: EyeSlashIcon,
 volumeDown: SpeakerLowIcon,
 volumeMute: SpeakerXIcon,
 volumeOff: SpeakerNoneIcon,
 volumeUp: SpeakerHighIcon,
 warning: WarningIcon,
} satisfies Record<StandardIconName, typeof ArrowRightIcon>;

export const chatIconView = createComponentImplementation(chatIcon, ({props, accessibilityRef}) => {
 const name = props.name;
 const Icon = typeof name === 'string' && Object.hasOwn(icons, name) ? icons[name as StandardIconName] : undefined;
 const path = typeof name === 'object' && name && 'svgPath' in name && typeof name.svgPath === 'string' ? name.svgPath : undefined;
 if (!Icon && !path) return null;
 const labelled = !!(props.label || props.accessibility?.label || props.accessibility?.description);
 return <span ref={accessibilityRef} className="chat-a2ui-icon" data-variant={props.variant} data-tone={props.tone}
  style={{flex: props.weight}} aria-label={props.label} role={labelled ? 'img' : undefined} aria-hidden={labelled ? undefined : true}>
  {Icon ? <Icon weight={name === 'favorite' || name === 'star' ? 'fill' : 'regular'}/> :
   <svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d={path}/></svg>}
 </span>;
});

const objectFit = {contain: 'contain', cover: 'cover', fill: 'fill', none: 'none', scaleDown: 'scale-down'} as const;
type PictureProps = {
 alt: string; variant?: string; style: CSSProperties; accessibilityRef?: (element: Element | null) => void;
};

function Picture({src, alt, variant, style, accessibilityRef, pending}: PictureProps & {src?: string; pending?: boolean}) {
 const {t} = useI18n();
 const {authoring} = useContext(ChatA2uiMediaScope);
 const [failed, setFailed] = useState(false);
 if (pending) return null;
 if (!src || failed) return !alt && !authoring ? null : <span ref={accessibilityRef} className="chat-a2ui-image-fallback" style={{flex:style.flex}}>
  {alt || t('chat.mediaUnavailable')}
 </span>;
 return <img ref={accessibilityRef} className="chat-a2ui-image" data-variant={variant} src={src} alt={alt}
  style={style} referrerPolicy="no-referrer" onError={() => setFailed(true)}/>;
}

function RetainedPicture({id, unavailable, ...picture}: PictureProps & {id: string; unavailable?: boolean}) {
 const {url, failed} = useImageURL('media', id, false, !unavailable);
 return <Picture key={url} {...picture} src={url} pending={!url && !failed}/>;
}

function SelectedPicture({file, ...picture}: PictureProps & {file: File}) {
 const [selected, setSelected] = useState<{file: File; url: string}>();
 useEffect(() => {
  const url = URL.createObjectURL(file);
  setSelected({file,url});
  return () => URL.revokeObjectURL(url);
 }, [file]);
 const url = selected?.file === file ? selected.url : undefined;
 return <Picture key={url} {...picture} src={url} pending={!url}/>;
}

export const chatImageView = createComponentImplementation(ImageApi, ({props, accessibilityRef}) => {
 const scope = useContext(ChatA2uiMediaScope);
 if (typeof props.url !== 'string') return null;
 const reference = props.url.trim();
 const source = mediaReference(reference);
 const picture: PictureProps = {alt: props.description ?? '', variant: props.variant, accessibilityRef,
  style: {flex: props.weight, objectFit: objectFit[props.fit ?? 'fill']}};
 if (reference === 'asset:caelis-avatar') return <Picture key={avatar} {...picture} src={avatar}/>;
 const retained = retainedChatImage(reference, scope.links, scope.images);
 if (retained) return <RetainedPicture key={retained.id} {...picture} id={retained.id}
  unavailable={retained.unavailable} alt={props.description ?? retained.name}/>;
 if (!source) return null;
 const selected = selectedPreviewImage(source, scope.files);
 if (selected) return <SelectedPicture {...picture} file={selected}/>;
 const url = resolveMediaURL(source, document.baseURI, !scope.authoring);
 return <Picture key={url ?? source} {...picture} src={url}/>;
});
