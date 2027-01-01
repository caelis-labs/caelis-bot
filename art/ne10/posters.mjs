// Run offline from the repository root, after exporting the assembled GLB.
import {mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {build} from 'vite';

const {chromium} = await import(process.env.PLAYWRIGHT_MODULE || 'playwright');
const [model='frontend/public/models/ne10-prism-v1.glb',
       destination='frontend/public/portraits/ne10-prism-v1'] = process.argv.slice(2);
const [bundle] = await build({
  publicDir:false, configFile:false, logLevel:'error',
  build:{write:false, lib:{entry:'art/ne10/thumbnail.js', name:'Ne10', formats:['iife']}},
});
const browser = await chromium.launch({
  executablePath:process.env.HEADLESS_SHELL,
  args:['--use-gl=angle','--use-angle=swiftshader','--enable-unsafe-swiftshader'],
});
try {
  const page = await browser.newPage({offline:true});
  await page.addScriptTag({content:bundle.output.find(f=>f.isEntry).code});
  const tiles = await page.evaluate(data=>Ne10.frames(Uint8Array.fromBase64(data).buffer),
                                    readFileSync(model).toString('base64'));
  mkdirSync(destination,{recursive:true});
  for (const [name,data] of Object.entries(tiles))
    writeFileSync(destination+'/'+name+'.png',Buffer.from(data,'base64'));
} finally {
  await browser.close();
}
