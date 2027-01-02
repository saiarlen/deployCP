<script setup lang="ts">
import {computed,ref,nextTick,onMounted,onUnmounted} from 'vue'
import {DialogRoot,DialogPortal,DialogOverlay,DialogContent,DialogTitle,DialogTrigger,TooltipProvider,
 DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuRadioGroup,DropdownMenuRadioItem} from 'reka-ui'
import {config,admin,theme,preference,saving,settingsTab} from './client'
import ShellNav from './ShellNav.vue'
import {listOrigin} from './listNavigation'
import ShellSearch from './ShellSearch.vue'
import ShellJobs from './ShellJobs.vue'
import PlatformHint from './PlatformHint.vue'

const nav=[
 {label:'Workspace',items:[
  ['Dashboard','layout-dashboard','/'],['Platforms','globe','/platforms'],['Docker','container','/docker']
 ]},
 ...(admin?[{label:'System',items:[
  ['Services','server','/settings?tab=services'],['Firewall','shield','/settings?tab=firewall'],
  ['Activity','activity','/settings?tab=events'],['Settings','settings','/settings'],['Updates','arrow-up-circle','/updates']
 ]}]:[])
]
const pages=nav.flatMap(group=>group.items)
const modes=[['light','sun','Light'],['dark','moon','Dark'],['system','monitor','System']]
const shortcut=/Mac|iPhone|iPad/.test(navigator.platform)?'⌘ K':'Ctrl K'
const breakpoint=matchMedia('(max-width:900px)')
const compact=ref(breakpoint.matches),folded=ref(document.body.classList.contains('folded'))
const mobile=ref(false),search=ref(false),jobs=ref(false)
const url=ref(new URL(location.href))
const page=document.body.dataset.page
const platform=page==='platforms_show'||page==='platforms_new'||!!document.getElementById('dc-database')
const dockerPage=(page==='platforms_new'&&url.value.searchParams.get('type')==='docker')||!!document.querySelector('[data-docker=site],#dc-database,.pm-back[href="/docker"]')
const back=platform?listOrigin(dockerPage):''
const docker=back.split(/[?#]/)[0]==='/docker'
const siteName=document.querySelector('.pm-title h1')?.textContent?.trim()
const section=ref('')
function currentSection(){
 section.value=document.querySelector('.manage-tab-active')?.textContent?.trim()||''
}
const settings:Record<string,string>={general:'General',events:'Activity',ports:'Ports',firewall:'Firewall',services:'Services',users:'Users',security:'Security'}
const profile:Record<string,string>={security:'Security','two-factor':'Two-factor authentication',appearance:'Appearance','active-sessions':'Sessions',sessions:'Sessions'}
const tab=computed(()=>settingsTab(url.value))
const current=computed(()=>{
 if(platform)return docker?'/docker':'/platforms'
 if(page==='settings_index')return ['events','firewall','services'].includes(tab.value)?'/settings?tab='+tab.value:'/settings'
 if(page==='profile_index')return '/profile'
 return pages.find(([name])=>name===config.title)?.[2]||url.value.pathname
})
const parent=computed(()=>{
 if(platform)return [docker?'Docker applications':'Platforms',back]
 if(page==='settings_index')return ['Settings','/settings']
 if(page==='profile_index')return ['Profile','/profile#account']
})
const title=computed(()=>{
 if(page==='settings_index')return Object.hasOwn(settings,tab.value)?settings[tab.value]:'General'
 if(page==='profile_index'){
   const key=url.value.hash.slice(1)
   return Object.hasOwn(profile,key)?profile[key]:'Account'
 }
 return config.title
})
function updatePath(){url.value=new URL(location.href)}
function resize(){mobile.value=false;compact.value=breakpoint.matches}
function fold(){
 folded.value=!folded.value
 document.body.classList.toggle('folded',folded.value)
 try{localStorage.setItem('dc.fold',String(folded.value))}catch{}
}
function keydown(e:KeyboardEvent){
 if(!(e.metaKey||e.ctrlKey)||e.key.toLowerCase()!=='k'||e.isComposing||document.querySelector('.monaco-editor:focus-within'))return
 e.preventDefault()
 if(mobile.value&&!document.querySelector('.panel-popup')){
   mobile.value=false
   nextTick(()=>search.value=true)
   return
 }
 if(!document.querySelector('dialog[open],[role=dialog],[role=alertdialog],.confirm-modal-open,.panel-popup'))search.value=true
}
function showJobs(){if(admin&&!mobile.value&&!search.value)jobs.value=true}
onMounted(()=>{
 currentSection()
 document.addEventListener('platform-section',currentSection)
 if(page==='platforms_new'){
   const cancel=document.querySelector<HTMLAnchorElement>('.pc-actions a')
   if(cancel)cancel.href=back
 }
 breakpoint.addEventListener('change',resize)
 addEventListener('keydown',keydown)
 if(admin)addEventListener('dc-jobs',showJobs)
 addEventListener('dc-page',updatePath)
 addEventListener('popstate',updatePath)
 addEventListener('hashchange',updatePath)
})
onUnmounted(()=>{
 document.removeEventListener('platform-section',currentSection)
 breakpoint.removeEventListener('change',resize)
 removeEventListener('keydown',keydown)
 removeEventListener('dc-jobs',showJobs)
 removeEventListener('dc-page',updatePath)
 removeEventListener('popstate',updatePath)
 removeEventListener('hashchange',updatePath)
})
</script>

<template>
 <TooltipProvider :delay-duration="300">
  <ShellNav v-if="!compact" :groups="nav" :current="current" :folded="folded" @fold="fold"/>
  <header class="dc shell-bar">
   <div class="shell-inner">
    <DialogRoot v-if="compact" v-model:open="mobile">
     <DialogTrigger class="plain" aria-label="Toggle sidebar"><Icon name="menu"/></DialogTrigger>
     <DialogPortal>
      <DialogOverlay class="pm-shade"/>
      <DialogContent class="shell-drawer" :aria-describedby="undefined">
       <DialogTitle class="sr-only">Navigation</DialogTitle>
       <ShellNav :groups="nav" :current="current" drawer @navigate="mobile=false"/>
      </DialogContent>
     </DialogPortal>
    </DialogRoot>
    <nav class="shell-path" aria-label="Breadcrumb">
     <template v-if="parent&&platform">
      <a class="shell-back" :href="parent[1]" :aria-label="'Back to '+parent[0]" :title="'Back to '+parent[0]">
       <Icon name="arrow-left"/><span>{{parent[0]}}</span>
      </a>
      <template v-if="siteName">
       <Icon name="chevron-right"/><span class="shell-site" :title="siteName">{{siteName}}</span>
       <template v-if="section"><Icon name="chevron-right"/><span class="shell-section" aria-current="page">{{section}}</span></template>
      </template>
     </template>
     <template v-else>
      <template v-if="parent"><a :href="parent[1]">{{parent[0]}}</a><Icon name="chevron-right"/></template>
      <span aria-current="page" :title="title">{{title}}</span>
     </template>
    </nav>
    <div class="shell-tools">
     <DialogRoot v-model:open="search">
      <DialogTrigger class="finder" aria-label="Search" aria-keyshortcuts="Control+K Meta+K"><Icon name="search"/><span>Search DeployCP</span><kbd>{{shortcut}}</kbd></DialogTrigger>
      <DialogPortal>
       <DialogOverlay class="pm-shade"/>
       <ShellSearch v-if="search" :pages="pages" @close="search=false"/>
      </DialogPortal>
     </DialogRoot>
     <DropdownMenuRoot>
      <PlatformHint label="Theme">
       <DropdownMenuTrigger class="plain" aria-label="Theme" :aria-busy="saving"><Icon :name="modes.find(m=>m[0]===theme)?.[1]||'monitor'"/></DropdownMenuTrigger>
      </PlatformHint>
      <DropdownMenuPortal>
       <DropdownMenuContent class="panel-popup pl-menu shell-menu" align="end" :side-offset="7" :collision-padding="10">
        <DropdownMenuRadioGroup :model-value="theme" @update:model-value="value=>preference('theme',String(value))">
         <DropdownMenuRadioItem v-for="[value,icon,label] in modes" :key="value" :value="value" :disabled="saving">
          <Icon :name="icon"/>{{label}}<Icon v-if="theme===value" name="check"/>
         </DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
       </DropdownMenuContent>
      </DropdownMenuPortal>
     </DropdownMenuRoot>
     <DialogRoot v-if="admin" v-model:open="jobs">
      <PlatformHint label="Recent jobs"><DialogTrigger class="plain" aria-label="Recent jobs"><Icon name="bell"/></DialogTrigger></PlatformHint>
      <DialogPortal>
       <DialogOverlay class="pm-shade"/>
       <ShellJobs v-if="jobs" @navigate="jobs=false"/>
      </DialogPortal>
     </DialogRoot>
    </div>
   </div>
  </header>
 </TooltipProvider>
</template>
