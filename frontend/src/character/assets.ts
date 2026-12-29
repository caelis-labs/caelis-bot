import catalog from '../../../resources/wardrobe.json';
import pack from '../../../resources/character-pack.json';
import type { ClipMapping } from './animation';

export type PointerBinding={head:string;chest:string;eyes?:string;tail?:[string,string,string];hair?:string[];origin?:[number,number];inertia?:number};
export type Presentation = ClipMapping & {turn?:number;pointer?:PointerBinding};
export type CharacterSource = {url:string;presentation:Presentation;bundled:boolean;poster?:string;headURL?:string;clothingURL?:string;rigid?:boolean};
const publicURL = (path:string) => '/' + path.replace(/^frontend\/public\//, '');
export const defaultCharacterKey = `builtin:${pack.defaultCharacter}`;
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
export const sets:Record<string,{label?:string;frame?:number[];clothing:{model:string};headwear:{model:string}}>=catalog.sets;
export const outfits=Object.keys(sets);
export const lookKey=(body:string,head:string)=>body===head?body:body+'+'+head;
export const wardrobe=new Map<string,{body:string;head:string}>();
for(const body of outfits)for(const head of outfits){
 const clothing=bundled.get(body),accessories=bundled.get(head);
 if(!clothing||!accessories)continue;
 const key=lookKey(body,head);
 wardrobe.set(key,{body,head});
 const donor=accessories.poster?.split('/').at(-2);
 const poster=body===head?clothing.poster:clothing.poster?.replace('poster.png','with-'+donor+'.png');
 bundled.set(key,{...clothing,headURL:sets[head].headwear.model,clothingURL:sets[body].clothing.model,poster});
}
export const isCostume=(key:string)=>
 wardrobe.has(key)||key.includes('+');
export const baseModel=catalog.base.model;
export const characterAssets = {
 paperPlane:publicURL(pack.props.paperPlane), avatar:publicURL(pack.branding.avatar),
};

/** The native catalog controls selection. The shipped configuration also serves developer previews. */
type Parts={clothing?:{id:string;model?:string};headwear?:{id:string;model?:string;type?:string}};
export function characterSource(key:string,model:string,parts?:Parts):CharacterSource {
 if(!bundled.has(key)&&parts?.clothing?.id&&parts.headwear?.id){
  const body=bundled.get(parts.clothing.id),head=bundled.get(parts.headwear.id);
  const clothingURL=body?.clothingURL||parts.clothing.model,headURL=head?.headURL||parts.headwear.model;
  if(!clothingURL||!headURL)throw Error('Unresolved wearable');
  return {...bundled.get(defaultCharacterKey)!,poster:undefined,clothingURL,headURL,rigid:parts.headwear.type==='rigid'};
 }
 return bundled.get(key)??{url:model,presentation:legacyClips,bundled:false};
}
