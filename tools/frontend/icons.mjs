// Include literal icon names from both server templates and dynamic UI choices.
import {readFileSync,readdirSync} from 'node:fs'
import {build} from 'esbuild'
import lucide from 'lucide'

const files=[]
for(const dir of ['frontend/templates','frontend/assets','tools/frontend/src']){
  for(const file of readdirSync(dir))if(/\.(html|js|ts|vue)$/.test(file))files.push(dir+'/'+file)
}
async function bundle(name,sources){
  const used=new Set(['Info','CircleCheck','X'])
  for(const file of sources){
    const source=readFileSync(file,'utf8')
    const names=file.endsWith('.html')?/data-(?:lucide|icon)=["']([a-z][a-z0-9-]*)["']/g:/["']([a-z][a-z0-9-]*)["']/g
    for(const [,slug] of source.matchAll(names)){
      const key=slug.replace(/(^|-)(\w)/g,(_,sep,c)=>c.toUpperCase())
      if(Object.hasOwn(lucide.icons,key))used.add(key)
    }
  }
  const names=[...used].sort().join(',')
  await build({
    stdin:{contents:`import {createIcons as create,${names}} from 'lucide'
      export const icons={${names}}
      export function createIcons(){create({icons})}`,resolveDir:import.meta.dirname},
    bundle:true,format:'iife',globalName:'lucide',minify:true,mainFields:['module','main'],
    outfile:process.argv[2]+'/'+name
  })
  console.log(name,used.size,'icons')
}
await bundle('lucide.min.js',files)
await bundle('auth-icons.js',files.filter(f=>f.includes('/auth_')))
