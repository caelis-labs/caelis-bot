import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { cpSync } from 'node:fs';
import { resolve } from 'node:path';

import { previewCostume } from './frontend/wardrobe.ts';
import { distribution } from './script/asset-pack.mjs';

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
    async closeBundle() {
      const output = resolve('frontend/dist');
      await distribution('.', {output});
      cpSync(resolve('frontend/public/icons/provider-logos'), resolve(output, 'icons/provider-logos'), { recursive: true });
      cpSync('ASSET-LICENSE.md', resolve(output, 'ASSET-LICENSE.md'));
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
