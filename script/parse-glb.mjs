// Offline asset checks use the same GLTFLoader as the renderer. Node has
// blob URLs but no ImageBitmap decoder. Decode the actual embedded bytes.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {loadImage} from '@napi-rs/canvas';
import {GLTFLoader} from 'three/addons/loaders/GLTFLoader.js';

globalThis.self??=globalThis;
globalThis.createImageBitmap??=async blob=>loadImage(Buffer.from(await blob.arrayBuffer()));

export async function parseGLB(file){
 const bytes=readFileSync(file);
 const gltf=await new GLTFLoader().parseAsync(bytes.buffer.slice(bytes.byteOffset,bytes.byteOffset+bytes.byteLength),'');
 for(const [index] of (gltf.parser.json.textures??[]).entries()){
  const texture=await gltf.parser.getDependency('texture',index);
  assert.ok(texture?.image?.width>0&&texture.image.height>0,`${file} texture ${index} failed to decode`);
 }
 return gltf;
}
