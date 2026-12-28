import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { cpSync, mkdirSync } from 'node:fs';
import { resolve } from 'node:path';

import { buildWardrobe, costumes, previewCostume } from './frontend/wardrobe.ts';
import pack from './resources/character-pack.json' with { type: 'json' };
const runtimeFiles = pack.files.filter(f => f.path.startsWith('frontend/public/models/')||f.path.startsWith('frontend/public/portraits/')).map(f => f.path.replace('frontend/public/',''));

export default defineConfig({
  root: 'frontend',
  plugins: [react(), {
    name: 'preview-character-resources',
    configurePreviewServer(server) {
      server.middlewares.use((req,res,next)=>{
        const data=previewCostume(req.url??'');
        if(!data)return next();
        res.setHeader('Content-Type','model/gltf-binary');
        res.end(data);
      });
    },
  }, {
    name: 'current-character-resources',
    apply: 'build',
    closeBundle() {
      const output = resolve('frontend/dist');
      mkdirSync(resolve(output, 'models'), { recursive: true });
      cpSync(resolve('frontend/public/icons'), resolve(output, 'icons'), { recursive: true });
      cpSync('ASSET-LICENSE.md', resolve(output, 'ASSET-LICENSE.md'));
      buildWardrobe(output);
      for (const file of runtimeFiles) {
        if (costumes.has('frontend/public/'+file)) continue;
        mkdirSync(resolve(output,file,'..'),{recursive:true});
        cpSync(resolve('frontend/public', file), resolve(output, file));
      }
    },
  }],
  base: './',
  server: { host: '127.0.0.1', port: 9246, strictPort: true },
  preview: { host: '127.0.0.1', port: 9246, strictPort: true },
  build: {
    // Even the smallest KaTeX font must satisfy the Web surface's font-src 'self'.
    assetsInlineLimit: file => file.includes('KaTeX_') ? false : undefined,
    outDir: 'dist', emptyOutDir: true, copyPublicDir: false,
    rollupOptions: {input: {desktop:resolve('frontend/index.html'),web:resolve('frontend/web.html')}},
  },
});
