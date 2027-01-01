import catalog from '../../../resources/wardrobe.json';
import pack from '../../../resources/character-pack.json';
import type { ClipMapping } from './animation';

export type PointerBinding={head:string;chest:string;eyes?:string;tail?:[string,string,string];hair?:string[];origin?:[number,number];inertia?:number};
export type Presentation = ClipMapping & {turn?:number;pointer?:PointerBinding};
export type CharacterSource = {url:string;presentation:Presentation;bundled:boolean;poster?:string;base?:string;baseURL?:string;headURL?:string;clothingURL?:string;accessoriesURL?:string;rigid?:boolean};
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
type Part={model:string;base:string};
export const sets:Record<string,{label?:string;frame?:number[];clothing:Part;headwear:Part;accessories?:Part}>=catalog.sets;
// A single-actor v8 catalog carries only its primary base.
type Actor={base:Part};
const primary:Actor&{actors?:Record<string,Actor>}=catalog;
const bases=new Map([primary,...Object.values(primary.actors??{})].map(actor=>[actor.base.base,actor.base.model]));
export const outfits=Object.keys(sets);
export const lookKey=(body:string,head:string)=>body===head?body:body+'+'+head;
// Keep all valid saved pairs readable. The picker offers a shared headpiece
// once and saves the complete outfit when its own headpiece is selected.
export const headwearKey=(key:string)=>outfits.find(k=>sets[k].headwear.model===sets[key]?.headwear.model)??key;
export const outfitKey=(body:string,head:string)=>headwearKey(body)===headwearKey(head)?body:lookKey(body,head);
export const wardrobe=new Map<string,{body:string;head:string}>();
for(const body of outfits)for(const head of outfits){
 const clothing=bundled.get(body),accessories=bundled.get(head);
 const {base}=sets[body].clothing;
 if(!clothing||!accessories||base!==sets[head].headwear.base)continue;
 const baseURL=bases.get(base);
 if(!baseURL)throw Error('Missing wardrobe actor');
 const key=lookKey(body,head);
 wardrobe.set(key,{body,head});
 const donor=accessories.poster?.split('/').at(-2);
 // Static tiles include the shoulders, even when the clip is identical.
 const poster=sets[body].headwear.model===sets[head].headwear.model?clothing.poster
  :base!==catalog.base.base?accessories.poster
  :clothing.poster?.replace('poster.png','with-'+donor+'.png');
 bundled.set(key,{...clothing,base,baseURL,poster,headURL:sets[head].headwear.model,
  clothingURL:sets[body].clothing.model,accessoriesURL:sets[body].accessories?.model});
}
export const isCostume=(key:string)=>
 wardrobe.has(key)||key.includes('+');
export const characterAssets = {
 paperPlane:publicURL(pack.props.paperPlane), avatar:publicURL(pack.branding.avatar),
};

/** The native catalog controls selection. The shipped configuration also serves developer previews. */
type SelectionPart={id:string;model?:string;base?:string;type?:string};
type Parts={clothing?:SelectionPart;headwear?:SelectionPart};
export function characterSource(key:string,model:string,parts?:Parts):CharacterSource {
 if(!bundled.has(key)&&parts?.clothing?.id&&parts.headwear?.id){
  const body=bundled.get(parts.clothing.id),head=bundled.get(parts.headwear.id);
  // Only the default actor accepts locally imported v1 garments.
  for(const base of [body?.base,head?.base,parts.clothing.base,parts.headwear.base])
   if(base&&base!==catalog.base.base)throw Error('Incompatible wardrobe actor');
  const clothingURL=body?.clothingURL||parts.clothing.model,headURL=head?.headURL||parts.headwear.model;
  if(!clothingURL||!headURL)throw Error('Unresolved wearable');
  return {...bundled.get(defaultCharacterKey)!,poster:undefined,clothingURL,headURL,rigid:parts.headwear.type==='rigid'};
 }
 return bundled.get(key)??{url:model,presentation:legacyClips,bundled:false};
}
