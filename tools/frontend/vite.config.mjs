import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath } from 'node:url'

export default defineConfig(({mode})=>{
 const auth=mode==='auth'
 const entry=auth?'auth':'panel'
 return {
  root:fileURLToPath(new URL('.',import.meta.url)),
  base:'./',
  plugins:[vue()],
  build:{
    // Each entry gets one versioned stylesheet.
    cssCodeSplit:false,
    emptyOutDir:false, assetsInlineLimit:0,
    rollupOptions:{
      input:fileURLToPath(new URL('./src/'+entry+'.ts',import.meta.url)),
      output:{entryFileNames:entry+'.js',chunkFileNames:'[name]-[hash].js',
        // Keep shared Vue state out of the versioned panel.js?v= entry.
        // Importing that entry again without its query would bootstrap twice.
        manualChunks(id){
          if(auth)return
          if(id.endsWith('/src/workspace.ts'))return 'workspace'
          if(id.includes('vite/preload-helper')||id.endsWith('/src/client.ts')||id.includes('/node_modules/vue/')||id.includes('/node_modules/@vue/'))return 'client'
        },
        assetFileNames:asset=>asset.names[0]?.endsWith('.css')?entry+'.css':'[name]-[hash][extname]'}
    }
  }
 }
})
