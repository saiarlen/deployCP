<script setup lang="ts">
import {computed,ref,onMounted,watch} from 'vue'
import {DialogContent,DialogTitle,DialogClose,ComboboxRoot,ComboboxInput,ComboboxContent,ComboboxItem,ComboboxGroup,ComboboxLabel} from 'reka-ui'
import {admin,config,directory,directoryState,list,runtimeNames} from './client'

const props=defineProps<{pages:string[][]}>()
const emit=defineEmits<{close:[]}>()
const query=ref('')
const picker=ref<{highlightFirstItem:()=>void}>()
const settings=[
 ['General','sliders-horizontal','/settings?tab=general'],
 ['Security','lock-keyhole','/settings?tab=security'],
 ['Users','users','/settings?tab=users'],
 ['Server backup status','archive','/settings?tab=security#security-overview'],
 ['Ports','scan-search','/settings?tab=ports'],
 ['Runtime management','package','/settings?tab=services#runtime-management'],
 ...(config.managed==='true'?[['Docker engine','container','/settings?tab=services#docker']]:[]),
 ['Installation','download','/settings?tab=services#installation']
]
// Only offer platform sections the server actually rendered for this role.
const site=document.querySelector('.pm-title h1')?.textContent?.trim()
const sections=Array.from(document.querySelectorAll<HTMLElement>('#manage-tabs [data-tab],.manage-panel [data-pane][data-section]')).map(el=>{
 const key=el.dataset.tab||el.dataset.section!
 const label=el.dataset.pane||el.textContent!.trim()
 return [(key.startsWith('docker-')?'Docker ':'')+label,'arrow-right','#'+key]
})
if(document.querySelector('[data-panel=runtime] a[href="#runtime-logs"]')&&document.querySelector('#log-file')){
 sections.push(['Runtime logs','file-text','#runtime-logs'])
}
// Away from a platform, exact tool searches link to authorized directory rows.
const tools:Record<string,string[]>={
 'file manager':['File Manager','file-manager'],logs:['Logs','logs'],ssl:['Domains & SSL','ssl'],
 certificates:['Domains & SSL','ssl'],ssh:['SSH & FTP','ssh'],databases:['Databases','databases'],
 'cron jobs':['Cron jobs','cron-jobs'],'docker containers':['Containers','docker-containers']
}
if(admin)tools.backups=['Backups','backups']
const aliases:Record<string,string>={
 '#ssl':'certificate certificates tls domains','#file-manager':'files editor upload',
 '#databases':'database mysql mariadb postgres redis','#ssh':'ssh ftp users','#vhost':'nginx configuration',
 '#operations':'health', '#backups':'restore recovery', '#cron-jobs':'schedules',
 '/settings?tab=security#security-overview':'backups',
 '/settings?tab=general#panel-branding':'favicon icon',
 '/settings?tab=general#dc-appearance':'accent color colour theme',
 '/profile#appearance':'theme accent color colour dark mode', '/profile#two-factor':'2fa authenticator',
 '/settings?tab=events':'audit logs', '/settings?tab=services#runtime-management':'runtimes versions'
}
const account=[
 ['Appearance','palette','/profile#appearance'],['Sessions','monitor','/profile#active-sessions'],
 ['Two-factor authentication','shield','/profile#two-factor']
]
const extra=[
 ['Panel branding','flag','/settings?tab=general#panel-branding'],
 ['Panel appearance','palette','/settings?tab=general#dc-appearance'],
 ['Installation log','file-text','/updates#installation-log']
]
const groups=computed(()=>{
 const term=query.value.trim().toLowerCase()
 const tool=!site&&Object.hasOwn(tools,term)?tools[term]:undefined
 const platforms=directory.value.map(item=>{
   if(tool&&(tool[1]!=='docker-containers'||item.kind==='docker')){
     return [item.name+' · '+tool[0],'globe',item.link+'#'+tool[1],item.kind]
   }
   const match=term&&!item.name.toLowerCase().includes(term)&&item.domains?.find(d=>d.name.toLowerCase().includes(term))
   return [match?match.name+' · '+item.name:item.name,'globe',item.link,item.kind]
 })
 return [
  {label:site||'Current platform',items:term?sections:[]},
  {label:'Pages',items:[...props.pages,['Profile','user','/profile'],...(term?account:[])]},
  {label:'Platforms',items:platforms},
  {label:'Settings',items:admin?[...settings,...(term?extra:[])]:[]}
 ].map(group=>({...group,items:group.items.filter(([name,,href,kind])=>
    name.toLowerCase().includes(term)||aliases[href]?.includes(term)||(term==='logo'&&href.endsWith('#panel-branding'))||
    (tool&&href.endsWith('#'+tool[1]))||(kind&&runtimeNames[kind]?.toLowerCase().includes(term))
 )})).filter(group=>group.items.length)
})
// A directory refresh must not move an existing keyboard selection.
watch([query,groups],([term],[before],cleanup)=>{
 if(term!==before)picker.value?.highlightFirstItem()
 const frame=requestAnimationFrame(()=>{
   if(!document.querySelector('.finder-box [data-highlighted]'))picker.value?.highlightFirstItem()
 })
 cleanup(()=>cancelAnimationFrame(frame))
},{flush:'post'})
function openSection(e:MouseEvent,href:string){
 if(!href.startsWith('#')||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return
 e.preventDefault()
 document.dispatchEvent(new CustomEvent('platform-navigate',{detail:href.slice(1)}))
}
onMounted(list)
</script>
<template>
 <DialogContent class="dc shell-dialog finder-box" :aria-describedby="undefined">
  <DialogTitle class="sr-only">Search</DialogTitle>
  <ComboboxRoot ref="picker" open ignore-filter :reset-search-term-on-blur="false">
   <div class="shell-dialog-head">
    <Icon name="search"/>
    <ComboboxInput v-model="query" placeholder="Search pages, platforms and settings" aria-label="Search platforms and pages" autocomplete="off" spellcheck="false"/>
    <DialogClose class="plain" aria-label="Close search"><Icon name="x"/></DialogClose>
   </div>
   <ComboboxContent class="shell-scroll" @escape-key-down.prevent="emit('close')">
    <ComboboxGroup v-for="group in groups" :key="group.label">
     <ComboboxLabel class="shell-group">{{group.label}}</ComboboxLabel>
     <ComboboxItem v-for="[name,icon,href,kind] in group.items" :key="href" :value="href" as-child @select.prevent="emit('close')">
      <a :href="href" class="shell-result" :aria-label="name" @click="openSection($event,href)">
       <i v-if="kind!=='binary'&&Object.hasOwn(runtimeNames,kind)" class="shell-runtime"><span class="runtime-logo" :data-logo="kind"/></i>
       <Icon v-else :name="icon"/>
       <span>{{name}}</span><small v-if="kind">{{runtimeNames[kind]||kind}}</small><Icon name="corner-down-left"/>
      </a>
     </ComboboxItem>
    </ComboboxGroup>
    <p v-if="directoryState==='unavailable'" class="shell-empty" role="status">Platform search unavailable. Reopen search to retry.</p>
    <p v-else-if="!groups.length" class="shell-empty" role="status">{{directoryState==='loading'?'Loading…':'No matches'}}</p>
   </ComboboxContent>
  </ComboboxRoot>
  <div class="shell-dialog-foot"><span>↑ ↓ Navigate</span><span>↵ Open</span><span>Esc Close</span></div>
 </DialogContent>
</template>
