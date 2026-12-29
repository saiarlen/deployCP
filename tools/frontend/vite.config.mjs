import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath } from 'node:url'

export default defineConfig({
  root:fileURLToPath(new URL('.',import.meta.url)),
  base:'./',
  plugins:[vue()],
  build:{
    // The server links one versioned panel.css on every page.
    cssCodeSplit:false,
    emptyOutDir:false, assetsInlineLimit:0,
    rollupOptions:{
      input:fileURLToPath(new URL('./src/panel.ts',import.meta.url)),
      output:{entryFileNames:'panel.js',chunkFileNames:'[name]-[hash].js',
        // Keep shared Vue state out of the versioned panel.js?v= entry.
        // Importing that entry again without its query would bootstrap twice.
        manualChunks(id){
          if(id.includes('vite/preload-helper')||id.endsWith('/src/client.ts')||id.includes('/node_modules/vue/')||id.includes('/node_modules/@vue/'))return 'client'
        },
        assetFileNames:asset=>asset.names[0]?.endsWith('.css')?'panel.css':'[name]-[hash][extname]'}
    }
  }
})
