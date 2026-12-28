<script setup lang="ts">
import {computed,ref,nextTick,onMounted} from 'vue'
import {config,admin,directory,directoryState,list,dark,preference,saving,request} from './client'
const nav=[
  {label:'Workspace',items:[
    ['Dashboard','layout-dashboard','/'],
    ['Platforms','globe','/platforms'],
    ['Docker','container','/platforms?type=docker'],
  ]},
  ...(admin?[{label:'System',items:[
    ['Services','server','/settings?tab=services'],
    ['Firewall','shield','/settings?tab=firewall'],
    ['Activity','activity','/settings?tab=events'],
    ['Settings','settings','/settings'],
    ['Updates','arrow-up-circle','/updates']
  ]}]:[])
]
const user=config.user||'Account'
const initials=user.trim().split(/\s+/).map(s=>s[0]).slice(0,2).join('').toUpperCase()
const search=ref<HTMLDialogElement>(),jobs=ref<HTMLDialogElement>()
const query=ref(''),mobile=ref(false)
const current=ref(location.pathname+location.search)
const links=computed(()=>[
 ...nav.flatMap(group=>group.items),
 ['Profile','user','/profile'],
 ...directory.value.map(item=>[item.name,'globe',item.link])
].filter(([name])=>name.toLowerCase().includes(query.value.trim().toLowerCase())))
function updatePath(){
  const url=new URL(location.href)
  let path=url.pathname
  if(path==='/settings' && ['events','firewall','services'].includes(url.searchParams.get('tab')!))path+='?tab='+url.searchParams.get('tab')
  else if(path==='/platforms'&&url.searchParams.get('type')==='docker') path+='?type=docker'
  else if(path.startsWith('/platforms/'))path='/platforms'
  current.value=path
}
function fold(){
  if(matchMedia('(max-width:900px)').matches){mobile.value=!mobile.value;return}
  const flag=document.body.classList.toggle('folded')
  try{localStorage.setItem('dc.fold',String(flag))}catch{}
}
function openSearch(){
  mobile.value=false;query.value=''
  if(jobs.value?.open)jobs.value.close()
  search.value?.showModal()
  search.value?.querySelector('input')?.focus()
  list()
}
const recent=ref<any[]>([]),loading=ref('')
async function showJobs(){
  jobs.value?.showModal()
  loading.value='Loading activity…'
  try{recent.value=await request<any[]>('/settings/jobs');loading.value=recent.value.length?'':'No jobs yet.'}
  catch{loading.value='Activity is unavailable. Refresh the page to check your session.'}
}
onMounted(()=>{
  updatePath()
  try{document.body.classList.toggle('folded',localStorage.getItem('dc.fold')==='true')}catch{}
  addEventListener('keydown',e=>{
    if(e.key==='Escape')mobile.value=false
    if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'&&!document.querySelector('dialog[open],.confirm-modal-open,.monaco-editor:focus-within')){e.preventDefault();openSearch()}
  })
  addEventListener('dc-page',updatePath)
  addEventListener('popstate',updatePath)
})
</script>
<template>
 <div class="dc" :class="{expanded:mobile}">
 <button v-if="mobile" class="scrim" aria-label="Close navigation" @click="mobile=false"></button>
 <aside>
   <a class="brand" href="/" :aria-label="config.name">
    <svg width="28" height="30" viewBox="0 0 30 32" fill="currentColor"><path d="M14 1h13L15 15H2z"/><path d="M13 12h15L8 32l5-14H1l2-3h8z"/></svg><span>{{config.name}}</span>
   </a>
   <nav v-for="group in nav" :key="group.label" :aria-label="group.label">
    <p>{{group.label}}</p>
    <a v-for="[label,icon,href] in group.items" :key="href" :href="href" :title="label" :aria-current="current===href?'page':undefined"><Icon :name="icon"/><span>{{label}}</span></a>
   </nav>
   <div class="foot">
     <div class="version">{{config.version}}</div>
     <a href="/profile" class="user" title="Profile and appearance"><b class="avatar">{{initials}}</b><span>{{user}}<small>{{config.role?.replace('_',' ')}}</small></span><Icon name="chevrons-up-down"/></a>
     <form action="/logout" method="post"><input type="hidden" name="_csrf" :value="config.token"><button class="logout" title="Sign out"><Icon name="log-out"/><span>Sign out</span></button></form>
   </div>
 </aside>
 <header class="between">
  <div class="row path">
    <button class="plain" @click="fold" aria-label="Toggle sidebar" :aria-expanded="mobile"><Icon name="panel-left"/></button>
    <span class="divider"></span><a href="/" class="plain hostname"><Icon name="server"/>{{config.host}}</a><Icon class="crumb" name="chevron-right"/><span class="current">{{config.title}}</span>
  </div>
  <div class="row tools">
    <button class="finder" aria-label="Search" @click="openSearch"><Icon name="search"/><span>Search…</span><kbd>⌘ K</kbd></button>
    <button class="plain" :disabled="saving" @click="preference('theme',dark?'light':'dark')" title="Toggle theme" aria-label="Toggle theme"><Icon :name="dark?'sun':'moon'"/></button>
    <button v-if="admin" class="plain" @click="showJobs" aria-label="Recent jobs" title="Recent jobs"><Icon name="bell"/></button>
  </div>
 </header>
 <dialog ref="search" aria-label="Search" @click.self="search?.close()"><div class="popup">
   <div class="row"><input v-model="query" placeholder="Search platforms and pages" aria-label="Search platforms and pages" @keydown.enter="links.length&&search?.querySelector('a')?.click()"/><button class="plain" @click="search?.close()" aria-label="Close search"><Icon name="x"/></button></div>
   <div class="scroll"><a v-for="[name,icon,href] in links" :key="href" class="simple" :href="href" @click="search?.close()"><Icon :name="icon"/><span>{{name}}</span><Icon name="chevron-right"/></a>
    <p v-if="directoryState==='unavailable'">Platform search unavailable</p><p v-else-if="!links.length">{{directoryState==='loading'?'Loading…':'No matches'}}</p>
   </div>
 </div></dialog>
 <dialog ref="jobs" aria-label="Recent jobs" @click.self="jobs?.close()"><div class="popup">
   <div class="between"><h2>Recent jobs</h2><button class="plain" @click="jobs?.close()" aria-label="Close"><Icon name="x"/></button></div>
   <p v-if="loading">{{loading}}</p>
   <div class="scroll"><div v-for="job in recent" :key="job.id" class="job"><b>#{{job.id}} · {{job.kind}} · {{job.state}}</b><p>{{job.stage}}</p><p>{{job.detail}}</p></div></div>
 </div></dialog>
 </div>
</template>
