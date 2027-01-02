<script setup lang="ts">
import {timeZone} from './timezone'
import {computed,ref,onMounted,onUnmounted,watch} from 'vue'
import {DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuContent,DropdownMenuPortal,DropdownMenuItem} from 'reka-ui'
import PanelSelect from './PanelSelect.vue'
import {rememberList} from './listNavigation'
import {runtimeNames as types,admin,sslNames,sslIssues,directory,directoryState,type Item} from './client'

type Platform=Item & {id:number,created:number,proxy?:boolean,runtime_setup?:boolean,expiry_days?:number}
const {data}=defineProps<{data:DOMStringMap}>()
const create=data.create==='true'
const states:Record<string,string>={healthy:'Healthy',running:'Running',degraded:'Degraded',stopped:'Stopped',unhealthy:'Unhealthy',critical:'Critical',interrupted:'Interrupted',setup:'Setup needed',starting:'Starting',maintenance:'Maintenance',unverified:'Unverified'}
const statuses:Record<string,string>={healthy:'Healthy',running:'Running',attention:'Needs attention',maintenance:'Maintenance',unverified:'Unverified'}
const attention=['critical','unhealthy','interrupted','stopped','degraded','setup']
const rows=(JSON.parse(data.items!) as Platform[]).map(site=>{
 const domains=site.domains||[],primary=domains.find(d=>d.primary)
 const runtime=types[site.kind]||site.kind
 const status=!site.enabled?'maintenance':site.health||'unverified'
 const ssl=site.ssl||'unknown'
 const needs=attention.includes(status)||sslIssues.includes(ssl)
 const search=[site.name,runtime,site.version,site.kind,site.proxy?'proxy':'',...domains.map(d=>d.name)].join(' ').toLowerCase()
 return {...site,runtime,status,ssl,needs,primary,aliases:domains.filter(d=>!d.primary),search}
})
directory.value=rows
directoryState.value='ready'
const term=ref(''),kind=ref(''),status=ref(''),sort=ref('name'),expanded=ref<number>()
const menu=ref<number>()
function closeDetachedMenu(){
 if(menu.value===undefined)return
 const rect=document.querySelector('.pl-actions[aria-expanded=true]')?.getBoundingClientRect()
 if(!rect||rect.bottom<=0||rect.top>=innerHeight)menu.value=undefined
}
function restore(){
 const params=new URLSearchParams(location.search)
 const type=params.get('type')||'',state=params.get('status')||'',order=params.get('sort')||''
 term.value=params.get('q')||''
 kind.value=Object.hasOwn(types,type)?type:''
 status.value=Object.hasOwn(statuses,state)?state:''
 sort.value=['newest','oldest','health'].includes(order)?order:'name'
}
restore()
function clear(){term.value=kind.value=status.value=''}
watch([kind,status,term,sort],()=>{
 expanded.value=undefined
 menu.value=undefined
 const url=new URL(location.href)
 for(const [key,value] of Object.entries({type:kind.value,status:status.value,q:term.value,sort:sort.value==='name'?'':sort.value})){
  if(value)url.searchParams.set(key,value)
  else url.searchParams.delete(key)
 }
 history.replaceState(history.state,'',url)
 window.dispatchEvent(new Event('dc-page'))
})
type Row=typeof rows[number]
function matches(r:Row,key:string){
 if(key==='attention')return r.needs
 if(key==='unverified')return r.status==='unverified'||r.status==='starting'
 return !key||r.status===key
}
const matching=computed(()=>{
 const q=term.value.trim().toLowerCase()
 return rows.filter(r=>(!kind.value||r.kind===kind.value||kind.value==='proxy'&&r.proxy)&&r.search.includes(q))
})
const summary=computed(()=>['','healthy','attention','maintenance'].map(key=>({
 key,label:statuses[key]||'All',count:matching.value.filter(r=>matches(r,key)).length
})))
const rank=(r:Row)=>r.needs?0:r.status==='maintenance'?3:matches(r,'unverified')?1:2
function sslLabel(r:Row){
 return r.expiry_days?r.expiry_days+(r.expiry_days===1?' day':' days'):sslNames[r.ssl]
}
const visible=computed(()=>matching.value.filter(r=>matches(r,status.value)).sort((a,b)=>{
 if(sort.value==='newest'||sort.value==='oldest')return (a.created-b.created||a.id-b.id)*(sort.value==='newest'?-1:1)
 if(sort.value==='health'&&rank(a)!==rank(b))return rank(a)-rank(b)
 return a.name.localeCompare(b.name,undefined,{numeric:true,sensitivity:'base'})
}))
function shortcuts(r:Row){
 const links=[['Manage platform','settings-2','settings'],['File Manager','folder-open','file-manager']]
 if(r.kind==='docker')links.push(['Docker','container','docker'])
 else if(r.runtime_setup)links.push(['Runtime','terminal','runtime'])
 links.push(['SSL/TLS','shield-check','ssl'])
 if(admin)links.push(['Backups','archive','backups'])
 links.push(['Logs','file-text','logs'])
 return links
}
rememberList()
onMounted(()=>{
 window.addEventListener('popstate',restore)
 window.addEventListener('scroll',closeDetachedMenu)
 window.addEventListener('resize',closeDetachedMenu)
})
onUnmounted(()=>{
 window.removeEventListener('popstate',restore)
 window.removeEventListener('scroll',closeDetachedMenu)
 window.removeEventListener('resize',closeDetachedMenu)
})
</script>
<template>
 <div class="dc pl">
  <div class="between pagehead">
   <h1>Platforms</h1>
   <a v-if="create&&rows.length" class="primary" href="/platforms/new"><Icon name="plus"/>New platform</a>
  </div>
  <div v-if="!rows.length" class="card pl-empty">
   <Icon name="layers"/>
   <h2>{{create?'Create your first platform':'No platforms assigned'}}</h2>
   <p>{{create?'Host a website, runtime application or Docker project.':'Your assigned platforms will appear here.'}}</p>
   <a v-if="create" href="/platforms/new" class="primary"><Icon name="plus"/>New platform</a>
  </div>
  <template v-else>
   <div class="pl-tabs" role="group" aria-label="Platform counts">
    <button v-for="tab in summary" :key="tab.key" type="button" :aria-pressed="status===tab.key" @click="status=tab.key">
     {{tab.label}}<span :class="{flag:tab.key==='attention'&&tab.count}">{{tab.count}}</span>
    </button>
   </div>
   <div class="pl-tools">
    <label class="pl-search"><Icon name="search"/><input v-model="term" type="search" id="dc-find" aria-label="Search platforms" placeholder="Search platforms or domains" autocomplete="off"/></label>
    <PanelSelect v-model="kind" label="Runtime" icon="layers" :options="{'':'All runtimes',...types}"/>
    <PanelSelect v-model="status" label="Status" icon="circle-dot" :options="{'':'All statuses',...statuses,attention:'Attention'}"/>
    <PanelSelect v-model="sort" label="Sort platforms" icon="arrow-down-up" :options="{name:'Name',newest:'Newest',oldest:'Oldest',health:'Health'}"/>
   </div>
   <div v-if="!visible.length" class="card pl-empty">
    <Icon name="search"/><h2>No matching platforms</h2><p>Try a different name, domain or runtime.</p>
    <button @click="clear">Clear filters</button>
   </div>
   <div v-else class="card pl-list">
    <table aria-label="Platforms">
     <thead><tr><th>Platform</th><th>Runtime</th><th>Health</th><th>SSL</th><th><span class="sr-only">Actions</span></th></tr></thead>
     <tbody>
      <tr v-for="r in visible" :key="r.id">
       <td>
        <div class="pl-identity">
         <span class="pl-symbol" aria-hidden="true">
          <span v-if="r.kind!=='binary'&&Object.hasOwn(types,r.kind)" class="runtime-logo" :data-logo="r.kind"/>
          <Icon v-else :name="r.kind==='binary'?'binary':'globe'"/>
         </span>
         <div>
          <div class="pl-name">
           <a :href="r.link">{{r.name}}</a>
           <a v-if="r.primary?.url&&r.primary.name===r.name" :href="r.primary.url" :aria-label="'Open '+r.name" target="_blank" rel="noopener noreferrer"><Icon name="arrow-up-right"/></a>
          </div>
          <div v-if="r.primary?.name!==r.name||r.aliases.length" class="pl-sub">
           <span v-if="!r.primary">No primary domain</span>
           <span v-else-if="!r.primary.url&&r.primary.name!==r.name">{{r.primary.name}}</span>
           <a v-else-if="r.primary.name!==r.name" :href="r.primary.url" target="_blank" rel="noopener noreferrer">{{r.primary.name}}<Icon name="arrow-up-right"/></a>
           <button v-if="r.aliases.length" class="plain" :aria-expanded="expanded===r.id" @click="expanded=expanded===r.id?undefined:r.id">{{expanded===r.id?'Hide':'+'+r.aliases.length}} {{r.aliases.length===1?'alias':'aliases'}}</button>
          </div>
          <div v-if="expanded===r.id" class="pl-aliases">
           <template v-for="d in r.aliases" :key="d.name">
            <a v-if="d.url" :href="d.url" target="_blank" rel="noopener noreferrer">{{d.name}}<Icon name="arrow-up-right"/></a>
            <span v-else>{{d.name}}</span>
           </template>
          </div>
         </div>
        </div>
       </td>
       <td><span class="pl-runtime">{{r.runtime}} {{r.version}}</span><small v-if="r.proxy&&r.kind!=='proxy'">Proxy</small></td>
       <td><span class="pl-state" :class="r.status" :title="r.checked?'Checked '+new Date(r.checked*1000).toLocaleString(undefined,{timeZone}):'No recent check'"><i class="dot"/>{{states[r.status]||'Unverified'}}</span></td>
       <td><a class="pl-ssl" :class="r.ssl" :href="r.link+'#ssl'" :aria-label="'SSL for '+r.name+': '+(r.expiry_days?'expires in ':'')+sslLabel(r)">
        <Icon :name="r.ssl==='valid'?'shield-check':sslIssues.includes(r.ssl)?'shield-alert':'shield'"/>{{sslLabel(r)}}
       </a></td>
       <td>
        <DropdownMenuRoot :modal="false" :open="menu===r.id" @update:open="menu=$event?r.id:undefined">
         <DropdownMenuTrigger class="plain pl-actions" :aria-label="'Actions for '+r.name"><Icon name="ellipsis"/></DropdownMenuTrigger>
         <DropdownMenuPortal>
          <DropdownMenuContent class="panel-popup pl-menu" align="end" :side-offset="4" :collision-padding="8" hide-when-detached>
           <DropdownMenuItem v-if="r.primary?.url" as-child>
            <a :href="r.primary.url" target="_blank" rel="noopener noreferrer"><Icon name="arrow-up-right"/>Open website</a>
           </DropdownMenuItem>
           <DropdownMenuItem v-for="[label,icon,tab] in shortcuts(r)" :key="tab" as-child>
            <a :href="r.link+'#'+tab"><Icon :name="icon"/>{{label}}</a>
           </DropdownMenuItem>
          </DropdownMenuContent>
         </DropdownMenuPortal>
        </DropdownMenuRoot>
       </td>
      </tr>
     </tbody>
    </table>
   </div>
   <div class="between pl-count"><span role="status">Showing {{visible.length}} of {{rows.length}} {{rows.length===1?'platform':'platforms'}}</span><button v-if="visible.length&&(kind||status||term)" class="plain" @click="clear">Clear filters</button></div>
  </template>
 </div>
</template>
