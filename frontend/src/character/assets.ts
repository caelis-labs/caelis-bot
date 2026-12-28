import pack from '../../../resources/character-pack.json';
import type { ClipMapping } from './animation';

export type PointerBinding={head:string;chest:string;eyes?:string;tail?:[string,string,string];hair?:string[];origin?:[number,number];inertia?:number};
export type Presentation = ClipMapping & {turn?:number;pointer?:PointerBinding};
export type CharacterSource = {url:string;presentation:Presentation;bundled:boolean;poster?:string;headURL?:string};
const publicURL = (path:string) => '/' + path.replace(/^frontend\/public\//, '');
export const defaultCharacterKey = `builtin:${pack.defaultCharacter}`;
export const starWitchKey = 'builtin:caelis/star-witch';
export const berryWinterKey = 'builtin:caelis/berry-winter';
export const sakuraTeaKey = 'builtin:caelis/sakura-tea';
export const fallbackCharacter:CharacterSource = {
 url:publicURL(pack.fallbackModel),presentation:{idle:[]},bundled:true,
};
// Older built-in manifests and community packages keep their original clip contract.
export const legacyClips:ClipMapping = {
 idle:['idle'], activities:{working:'working'},
 feedback:{waiting:'attention',attention:'attention',nod:'nod',celebrate:'celebrate'},
};
function shippedPresentation(variant:{capabilities:string[];presentation?:unknown}):Presentation {
 if(variant.presentation)return variant.presentation as Presentation;
 return variant.capabilities.includes('body-v1')?{...legacyClips,rig:'desktop-pet-v1'}:legacyClips;
}
const bundled = new Map<string,CharacterSource>(pack.characters.flatMap(character=>character.variants.map(variant=>{
 const isDefault=character.id===pack.defaultCharacter&&variant.id===pack.defaultVariant;
 return [isDefault?defaultCharacterKey:`builtin:${character.id}/${variant.id}`,{
  url:publicURL(variant.model),poster:publicURL('portrait' in variant?variant.portrait.poster:variant.avatar),
  presentation:shippedPresentation(variant),bundled:true,
 }];
})));
// Mixed looks are catalog aliases. Never infer resources from an arbitrary key.
export const outfits=[defaultCharacterKey,starWitchKey,berryWinterKey,sakuraTeaKey];
export const lookKey=(body:string,head:string)=>body===head?body:body+'+'+head;
export const wardrobe=new Map<string,{body:string;head:string}>();
for(const body of outfits)for(const head of outfits){
 const clothing=bundled.get(body),accessories=bundled.get(head);
 if(!clothing||!accessories)continue;
 const key=lookKey(body,head);
 wardrobe.set(key,{body,head});
 if(body!==head){
  const donor=accessories.poster?.split('/').at(-2);
  const poster=clothing.poster?.replace('poster.png','with-'+donor+'.png');
  bundled.set(key,{...clothing,headURL:accessories.url,poster});
 }
}
export const isCostume=(key:string)=>
 wardrobe.has(key)&&bundled.get(key)?.presentation.rig==='desktop-pet-v1';
export const characterAssets = {
 paperPlane:publicURL(pack.props.paperPlane), avatar:publicURL(pack.branding.avatar),
};

/** The native catalog controls selection. The shipped configuration also serves developer previews. */
export function characterSource(key:string,model:string):CharacterSource {
 return bundled.get(key)??{url:model,presentation:legacyClips,bundled:false};
}
