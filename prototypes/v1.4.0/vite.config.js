import { readFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { viteSingleFile } from 'vite-plugin-singlefile'

const notices = ['vue','lucide-vue-next','@fontsource-variable/inter']
  .map(name => name+'\n'+readFileSync('node_modules/'+name+'/LICENSE','utf8'))
  .join('\n')
export default defineConfig({
  plugins: [vue(), viteSingleFile(), {
    name: 'preview-notices',
    transformIndexHtml(html) {
      return html.replace('</body>', '<script type="text/plain" id="licenses">'+notices+'</script></body>')
    }
  }]
})
