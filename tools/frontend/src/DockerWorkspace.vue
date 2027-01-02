<script setup lang="ts">
import {timeZone} from './timezone'
import {computed,ref,shallowRef,watch,onMounted,onUnmounted} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent,DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem,CheckboxRoot,CheckboxIndicator} from 'reka-ui'
import {admin,config,request,tell,report,ResponseError,type Item} from './client'
import PanelSelect from './PanelSelect.vue'
import {rememberList} from './listNavigation'
import PlatformDialogs from './PlatformDialogs.vue'
import DockerRows from './DockerRows.vue'
import DockerCharts from './DockerCharts.vue'

type App=Item & {id:number}
const {data}=defineProps<{data:DOMStringMap}>()
const managed=data.managed==='true'
const apps=shallowRef<App[]>(JSON.parse(data.items!))
const engine=ref(''),busy=ref(false),selected=ref<number[]>([])
const tabs={applications:'Applications',containers:'Containers',resources:'Resources'}
function currentTab(){
 const key=location.hash.slice(1)
 return Object.hasOwn(tabs,key)?key:'applications'
}
const tab=ref(currentTab())
const healthOptions={'':'All states',healthy:'Healthy or running',attention:'Needs attention',stopped:'Stopped',starting:'Starting',stale:'Stale','awaiting sample':'Awaiting sample','awaiting deployment':'Awaiting deployment'}
const sortOptions={name:'Name',cpu:'CPU usage',memory:'Memory'}
const term=ref(''),status=ref(''),sort=ref('name'),page=ref(0),project=ref(String(apps.value[0]?.id||''))
const now=ref(Date.now())
const latest=(a:App)=>a.docker?.Status&&!a.docker_historical&&Date.parse(a.docker.At)>=now.value-180000?a.docker:undefined
const label=(a:App)=>latest(a)?.Status||(a.docker?.Status?'Stale':'Awaiting sample')
function tone(a:App){
 const state=label(a).toLowerCase()
 if(['healthy','running'].includes(state))return 'healthy'
 if(['stopped','stale','awaiting sample','awaiting deployment','starting'].includes(state))return state
 return 'attention'
}
const stats=computed(()=>{
 const samples=apps.value.flatMap(a=>latest(a)||[])
 const measured=samples.filter(s=>s.Available)
 return [
  ['Applications',apps.value.length,'container'],
  ['Running containers',samples.length?samples.reduce((n,s)=>n+s.Running,0)+' / '+samples.reduce((n,s)=>n+s.Total,0):'—','boxes'],
  ['CPU usage', measured.length?measured.reduce((n,s)=>n+s.CPU,0).toFixed(1)+'%':'—','cpu'],
  ['Memory', measured.length?measured.reduce((n,s)=>n+s.Memory,0).toFixed(1)+' MiB':'—','memory-stick']
 ]
})
const filtered=computed(()=>apps.value.filter(a=>(!status.value||tone(a)===status.value)&&
 [a.name,...(a.domains||[]).map(d=>d.name)].join(' ').toLowerCase().includes(term.value.trim().toLowerCase()))
 .sort((a,b)=>(sort.value==='cpu'?(latest(b)?.CPU||0)-(latest(a)?.CPU||0):sort.value==='memory'?(latest(b)?.Memory||0)-(latest(a)?.Memory||0):0)||a.name.localeCompare(b.name)))
const visible=computed(()=>filtered.value.slice(page.value*8,page.value*8+8))
const links=(a:App)=>[
 ['Manage application',a.link],['Containers',a.link+'#docker-containers'],
 ...(config.role!=='user'?[['Logs',a.link+'#docker-logs']]:[]),
 ...(admin?[['Deployment',a.link+'#docker-deployment'],['Networking',a.link+'#docker-networking'],['Recovery',a.link+'#docker-recovery']]:[])
]
const operations=['Start','Restart','Stop']
const readings=ref<Record<number,any>>({})
const reload=ref(0)
function syncTab(){
 const params=new URLSearchParams(location.search)
 const health=params.get('status')||'',order=params.get('sort')||''
 const id=params.get('app')
 tab.value=currentTab()
 term.value=params.get('q')||''
 status.value=Object.hasOwn(healthOptions,health)?health:''
 sort.value=Object.hasOwn(sortOptions,order)?order:'name'
 project.value=id===null?String(apps.value[0]?.id||''):apps.value.some(a=>String(a.id)===id)?id:''
 const index=Number(params.get('page'))-1
 page.value=tab.value==='containers'&&Number.isInteger(index)&&index>0&&index*8<filtered.value.length?index:0
 selected.value=[]
 if(tab.value==='resources'&&id===null&&project.value)history.replaceState(history.state,'',address())
 document.dispatchEvent(new Event('platform-section'))
}
function address(){
 const url=new URL(location.href)
 for(const [key,value] of Object.entries({q:term.value,status:status.value,sort:sort.value==='name'?'':sort.value,
   app:project.value,page:page.value?String(page.value+1):''})){
   if(value)url.searchParams.set(key,value)
   else if(key!=='app')url.searchParams.delete(key)
 }
 return url
}
function chooseTab(key:string){
 if(key===tab.value||!Object.hasOwn(tabs,key))return
 const url=address()
 url.hash=key
 url.searchParams.delete('page')
 history.pushState(history.state,'',url)
 syncTab()
}
watch([term,status,sort],()=>{page.value=0;selected.value=[]},{flush:'sync'})
syncTab()
watch([term,status,sort,page,project],()=>history.replaceState(history.state,'',address()))
// A sample can age out of a filtered view without any user input.
watch(filtered,rows=>{
 if(page.value*8>=rows.length)page.value=0
 if(selected.value.length)selected.value=selected.value.filter(id=>rows.some(a=>a.id===id))
})
// Only load the visible page, with at most two engine reads at once.
const pageIDs=computed(()=>visible.value.map(a=>a.id).join(','))
watch([pageIDs,tab,reload],([,current],_,cleanup)=>{
 const rows=visible.value
 if(current!=='containers'||!managed)return
 const controller=new AbortController()
 const signal=controller.signal
 cleanup(()=>{clearTimeout(timer);controller.abort()})
 readings.value={}
 let next=0
 async function read(){
  while(!signal.aborted&&next<rows.length){
   const app=rows[next++]
   try{
    const result=await request('/websites/'+app.id+'/docker?view=status',{signal:AbortSignal.any([signal,AbortSignal.timeout(25000)])})
    if(!signal.aborted)readings.value[app.id]=result
   }catch(e){if(!signal.aborted)readings.value[app.id]={error:(e as Error).message}}
  }
 }
 const timer=window.setTimeout(()=>{read();read()},220)
},{immediate:true})
async function checkEngine(){
 if(!admin||!managed)return
 try{
  const result=await request<{Version:string}>('/settings/docker?view=engine')
  engine.value=result.Version?'Engine '+result.Version+' running':'Check installation'
 }catch{engine.value='Check installation'}
}
async function refresh(){
 const rows=await request<App[]>('/docker?view=apps')
 apps.value=rows
 now.value=Date.now()
 selected.value=[]
 if(!rows.some(a=>String(a.id)===project.value))project.value=''
 reload.value++
}
async function update(){
 if(busy.value)return
 busy.value=true
 try{await Promise.all([refresh(),checkEngine()])}catch(e){report(e)}finally{busy.value=false}
}
async function run(action:string,ids:number[],service=''){
 if(busy.value||!ids.length||ids.length>50)return
 const chosen=filtered.value.filter(a=>ids.includes(a.id))
 if(chosen.length!==ids.length)return
 const names=chosen.map(a=>a.name).join(', ')
 const target=service?service+' on '+names:names
 const ok=await window.panel.ask?.(target+(action==='Start'?'.':' may experience downtime.'),{title:action+' '+(service?'container':ids.length===1?'application':ids.length+' applications')+'?',cta:action})
 if(!ok||busy.value)return
 if(!chosen.every(a=>filtered.value.includes(a))){
  tell({kind:'warning',title:'The application list changed. Review your selection before retrying.'})
  return
 }
 const bulk=ids.length>1
 const body=new URLSearchParams({_csrf:config.token!,action:action.toLowerCase()})
 if(bulk){body.set('confirm','BULK');body.set('ids',ids.join(','))}
 if(service)body.set('service',service)
 busy.value=true
 try{
  const url=bulk?'/settings/docker':'/websites/'+ids[0]+'/docker'
  const submit=async()=>{
   const result=await request<{ok:boolean}>(url,{method:'POST',body})
   if(result?.ok!==true)throw Error()
  }
  try{
   await submit()
  }catch(e){
   if(!admin||bulk||action!=='Stop'||!service||!(e instanceof ResponseError)||e.status!==422||e.notice.code!=='DOCKER_DEPENDENCY')throw e
   if(!await window.panel.ask?.(e.message,{title:'Stop '+target+' anyway?',cta:'Override and stop'}))return
   body.set('override','yes')
   await submit()
  }
  tell({kind:'success',title:action+' completed',resource:bulk?ids.length+' applications':target,hint:'Recorded metrics update on the next sample.'})
 }catch(e){report(e,bulk?undefined:target)}
 finally{
  try{await refresh()}catch{tell({kind:'warning',title:'Refresh the page to verify the latest status.'})}
  busy.value=false
 }
}
let timer:number
rememberList(()=>tab.value!=='containers'||!managed||visible.value.every(a=>!!readings.value[a.id]))
onMounted(()=>{
 window.addEventListener('hashchange',syncTab)
 window.addEventListener('popstate',syncTab)
 checkEngine()
 timer=window.setInterval(()=>{if(!document.hidden&&!busy.value)now.value=Date.now()},30000)
})
onUnmounted(()=>{
 window.removeEventListener('hashchange',syncTab)
 window.removeEventListener('popstate',syncTab)
 clearInterval(timer)
})
</script>
<template>
 <div class="dc pl dk">
 <PlatformDialogs/>
 <div class="between pagehead">
  <h1>Docker</h1>
  <div class="dk-actions">
   <button class="btn" :disabled="busy" aria-label="Refresh Docker" @click="update"><Icon name="refresh-cw"/></button>
   <a v-if="admin&&managed&&apps.length" href="/platforms/new?type=docker" class="primary"><Icon name="plus"/>New Docker app</a>
  </div>
 </div>
 <div class="dk-intro">
  <span>{{apps.length?'Totals use recent samples only. Missing measurements are excluded.':'Applications and container health'}}</span>
  <a v-if="admin&&managed" href="/settings?tab=services#docker" class="pm-link"><Icon name="server"/>{{engine||'Checking engine…'}}<Icon name="arrow-up-right"/></a>
 </div>
 <div v-if="!apps.length||!managed" class="card pl-empty">
  <Icon name="container"/><h2>{{!managed?'Docker hosting unavailable':admin?'Deploy your first Docker app':'No Docker applications'}}</h2>
  <p>{{!managed?'Docker hosting requires a managed Linux installation.':admin?'Choose a Compose project, Dockerfile or public image.':'Applications available to your account will appear here.'}}</p>
  <a v-if="admin&&managed" href="/platforms/new?type=docker" class="primary"><Icon name="plus"/>New Docker app</a>
 </div>
 <template v-else>
 <div class="card dk-stats">
  <div v-for="[name,value,icon] in stats" :key="name"><span><Icon :name="icon"/>{{name}}</span><strong>{{value}}</strong></div>
 </div>
 <TabsRoot :model-value="tab" @update:model-value="v=>chooseTab(String(v))">
  <TabsList class="pm-subnav" aria-label="Docker workspace">
   <TabsTrigger v-for="(name,key) in tabs" :key="key" :value="key">{{name}}</TabsTrigger>
  </TabsList>
  <div v-if="tab!=='resources'" :key="tab" class="pl-tools">
   <label class="pl-search"><Icon name="search"/><input v-model="term" type="search" aria-label="Search Docker applications" placeholder="Search applications or domains"></label>
   <PanelSelect v-model="status" label="Health" icon="activity" :options="healthOptions"/>
   <PanelSelect v-model="sort" label="Sort applications" icon="arrow-down-up" :options="sortOptions"/>
  </div>
  <p v-if="tab!=='resources'&&!filtered.length" class="card dk-pad">No matching applications. <button class="pm-link" @click="term=status=''">Clear filters</button></p>
  <TabsContent value="applications">
   <div v-if="selected.length" class="dk-actions dk-bulk" aria-live="polite">
    <strong>{{selected.length}} selected{{selected.length===50?' (limit reached)':''}}</strong>
    <button v-for="action in operations" :key="action" class="btn" :disabled="busy" @click="run(action,selected)">{{action}}</button>
    <button class="pm-link" @click="selected=[]">Clear</button>
   </div>
   <div v-if="filtered.length" class="card dk-list" :class="{'dk-admin':admin}">
    <div class="dk-app dk-head"><span v-if="admin"/><span>Application</span><span>Docker status</span><span>Running</span><span>CPU</span><span>Memory</span></div>
    <div v-for="a in filtered" :key="a.id" class="dk-app">
     <CheckboxRoot v-if="admin" class="dk-check" :aria-label="'Select '+a.name" :model-value="selected.includes(a.id)" :disabled="busy||(selected.length>=50&&!selected.includes(a.id))" @update:model-value="v=>selected=v?[...selected,a.id]:selected.filter(i=>i!==a.id)">
      <CheckboxIndicator><Icon name="check"/></CheckboxIndicator>
     </CheckboxRoot>
     <div class="dk-name">
      <span class="pl-symbol"><span class="runtime-logo" data-logo="docker"/></span>
      <div><a :href="a.link+'#docker'">{{a.name}}</a><small>Site {{a.enabled?a.health:'in maintenance'}} · SSL {{a.ssl?.replaceAll('_',' ')}}</small></div>
     </div>
     <div><span class="dk-state" :class="tone(a)">{{label(a)}}</span><small v-if="a.docker?.Status">{{latest(a)?'':'Last recorded '+a.docker.Status+' · '}}{{new Date(a.docker.At).toLocaleString(undefined,{timeZone})}}</small></div>
     <span><b>Running </b>{{latest(a)?a.docker!.Running+' / '+a.docker!.Total:'—'}}</span>
     <span><b>CPU </b>{{latest(a)?.Available?a.docker!.CPU.toFixed(1)+'%':'—'}}</span>
     <span><b>RAM </b>{{latest(a)?.Available?a.docker!.Memory.toFixed(1)+' MiB':'—'}}</span>
     <DropdownMenuRoot>
      <DropdownMenuTrigger class="pm-more" :aria-label="'Actions for '+a.name" :disabled="busy"><Icon name="ellipsis"/></DropdownMenuTrigger>
      <DropdownMenuPortal><DropdownMenuContent class="panel-popup pl-menu" align="end" :collision-padding="8">
       <DropdownMenuItem v-for="[name,url] in links(a)" :key="name" as-child><a :href="url">{{name}}</a></DropdownMenuItem>
       <template v-for="d in a.domains" :key="d.name"><DropdownMenuItem v-if="d.primary&&d.url" as-child><a :href="d.url" target="_blank" rel="noopener noreferrer">Open website</a></DropdownMenuItem></template>
       <DropdownMenuItem v-if="admin||config.role==='site_manager'" v-for="action in operations" :key="action" :class="{'pm-destructive':action==='Stop'}" @select="run(action,[a.id])">{{action}}</DropdownMenuItem>
      </DropdownMenuContent></DropdownMenuPortal>
     </DropdownMenuRoot>
    </div>
   </div>
  </TabsContent>
  <TabsContent value="containers">
   <section class="card dk-pad" v-for="a in visible" :key="a.id">
    <div class="between"><a :href="a.link+'#docker-containers'"><strong>{{a.name}}</strong> ↗</a><small>{{readings[a.id]?.Stage||readings[a.id]?.Status}}</small></div>
    <p v-if="!readings[a.id]">Loading containers…</p>
    <p v-else-if="readings[a.id].error" role="alert">{{readings[a.id].error}}</p>
    <DockerRows v-else :snapshot="readings[a.id]" :link="a.link" :busy="busy" @action="(action,service)=>run(action,[a.id],service)"/>
   </section>
   <div v-if="filtered.length>8" class="between">
    <button class="btn" :disabled="page===0" @click="page--">Previous</button>
    <span>{{page+1}} / {{Math.ceil(filtered.length/8)}}</span>
    <button class="btn" :disabled="(page+1)*8>=filtered.length" @click="page++">Next</button>
   </div>
  </TabsContent>
  <TabsContent value="resources" class="card dk-pad">
   <div class="pl-tools"><PanelSelect v-model="project" label="Application" icon="container" :options="Object.fromEntries(apps.map(a=>[a.id,a.name]))"/></div>
   <DockerCharts v-if="project" :key="project+'-'+reload" :id="project"/>
   <p v-else role="status">Application unavailable. Select an accessible application to view its resources.</p>
  </TabsContent>
 </TabsRoot>
 </template>
 </div>
</template>
