import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath } from 'node:url'

export default defineConfig({
  root:fileURLToPath(new URL('.',import.meta.url)),
  base:'./',
  plugins:[vue()],
  build:{
    emptyOutDir:false, assetsInlineLimit:0,
    rollupOptions:{
      input:fileURLToPath(new URL('./src/panel.ts',import.meta.url)),
      output:{entryFileNames:'panel.js',chunkFileNames:'[name]-[hash].js',
        assetFileNames:asset=>asset.names[0]?.endsWith('.css')?'panel.css':'[name]-[hash][extname]'}
    }
  }
})
