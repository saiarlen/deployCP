<script setup lang="ts">
import {timeZone} from './timezone'
import {computed,reactive,ref,shallowRef,onMounted,onUnmounted,watch} from 'vue'
import {admin,config,sslNames,directory,directoryState,request,tell,describeJob,type Job,type Item} from './client'
import {windows,seriesFor,networkScale,validSample,type Field,type Sample,type History} from './dashboardSeries'
import ServerHealth from './ServerHealth.vue'

const props=defineProps<{data:DOMStringMap}>()
const data=reactive<DOMStringMap>({websites:'—',apps:'—',services:'—',databases:'—',...props.data})
const cpu={label:'CPU',icon:'cpu',keys:['cpu_usage'],names:['CPU'],colors:['mint']}
const memory={label:'Memory',icon:'memory-stick',keys:['memory_used'],names:['Memory'],colors:['violet']}
const disk={label:'Disk',icon:'hard-drive',keys:['disk_used'],names:['Disk'],colors:['blue']}
const network={label:'Network',icon:'arrow-down-up',keys:['network_rx_bps','network_tx_bps'],names:['Inbound','Outbound'],colors:['mint','violet']}
const load={label:'Load',icon:'activity',keys:['load_1','load_5','load_15'],names:['1 min','5 min','15 min'],colors:['mint','blue','amber']}
const metrics=[cpu,memory,disk,network,load]
const range=ref<keyof typeof windows>('1h')
const metric=shallowRef(network)
const hidden=ref<string[]>([])
function toggleSeries(name:string){
 if(hidden.value.includes(name))hidden.value=hidden.value.filter(n=>n!==name)
 else if(hidden.value.length<metric.value.keys.length-1)hidden.value.push(name)
 else hidden.value=metric.value.names.filter(n=>n!==name)
 draw()
}
const graph=ref<HTMLElement>(),expanded=ref(false)
const current=shallowRef<Sample>(),saved=shallowRef<History>(),recent=shallowRef<Sample[]>([])
const chartError=ref(''),historyError=ref(''),liveError=ref(false),loading=ref(false)
const jobs=shallowRef<Job[]>([]),jobsError=ref(false),now=ref(Date.now())
const health=ref<InstanceType<typeof ServerHealth>>()
const lastSample=ref(0)
let lastHistory=0,lastOverview=0,lastJobs=0
const stale=computed(()=>liveError.value||!!current.value&&now.value-lastSample.value>10000)
const live=computed(()=>range.value==='Live')
const series=computed(()=>seriesFor(range.value,recent.value,saved.value))
const points=computed(()=>series.value.points)
const scale=computed(()=>networkScale(points.value,!hidden.value.includes('Inbound'),!hidden.value.includes('Outbound')))
function bytes(n?:number){
 if(n==null)return '—'
 const i=Math.max(0,Math.min(4,Math.floor(Math.log2(n||1)/10)))
 return +(n/1024**i).toFixed(1)+' '+['B','KiB','MiB','GiB','TiB'][i]
}
function speed(n:number){
 const bits=n*8
 if(!bits)return '0 Kbps'
 return bits>=1e9?(bits/1e9).toFixed(2)+' Gbps':bits>=1e6?(bits/1e6).toFixed(2)+' Mbps':bits>=1000?(bits/1000).toFixed(1)+' Kbps':Math.round(bits)+' bps'
}
function format(key:string,v?:number){
 if(v==null||!Number.isFinite(v))return '—'
 return key.startsWith('network')?speed(v):key.startsWith('load')?v.toFixed(2):v.toFixed(1)+'%'
}
const cards=computed(()=>metrics.slice(0,4).map((m,i)=>{
 const p=current.value,k=m.keys[0] as Field
 const n=p?.[k]??Number(data[k])
 const detail=[
  data.cpuSize+' vCPU',
  p?.memory_total?bytes(p.memory_bytes)+' / '+bytes(p.memory_total):data.ram+' RAM',
  p?.disk_total?bytes(p.disk_free)+' free of '+bytes(p.disk_total):data.free+' free of '+data.total,
  '↑ '+format('network',p?.network_tx_bps)
 ][i]
 const ink=m.colors[0]
 const v=points.value.slice(-75).map(p=>p[k])
 const top=m===network?Math.max(1,...v):100
 const path=v.length<2?'':v.map((val,j)=>(j?'L':'M')+(j*160/(v.length-1)).toFixed(1)+' '+(38-35*val/top).toFixed(1)).join(' ')
 return {m,detail,ink,path,value:m===network?format(k,n):n.toFixed(1),warn:m!==network&&n>=90&&!stale.value}
}))
// Include recent spikes even before the next persisted minute sample.
const stats=computed(()=>metric.value.keys.map((name,i)=>{
 const key=name as Field
 const readings=series.value.readings
 const average=live.value&&readings.length?readings.reduce((sum,p)=>sum+p[key],0)/readings.length:saved.value?.average?.[key]
 const peak=readings.reduce((max,p)=>Math.max(max,p[key]),live.value?-Infinity:saved.value?.peak?.[key]??-Infinity)
 return {name:metric.value.names[i],ink:metric.value.colors[i],values:[current.value?.[key],average,peak].map(v=>format(key,v))}
}))
let chart:ReturnType<typeof import('./charts').init>|undefined
function draw(){
 if(!chart||document.hidden)return
 const css=getComputedStyle(document.body)
 const color=(key:string)=>css.getPropertyValue('--'+key).trim()
 const m=metric.value, samples=points.value
 const end=(series.value.end||Date.now()/1000)*1000
 const span=live.value&&samples.length?Math.max(30,end/1000-samples[0].timestamp):windows[range.value]
 const traffic=m===network,percent=!traffic&&m!==load
 const factor=traffic?scale.value.factor:1
 const unit=percent?'%':''
 const gap=series.value.gap
 function line(key:Field){
  const data:[number,number|null][]=[]
  for(const [i,p] of samples.entries()){
   const prev=samples[i-1]
   if(prev&&p.timestamp-prev.timestamp>gap)data.push([(p.timestamp+prev.timestamp)*500,null])
   data.push([p.timestamp*1000,p[key]*factor])
  }
  return data
 }
 // Show dots on sparse charts so an isolated reading is still visible.
 const sparse=samples.length===1||samples.some((p,i)=>i>0&&p.timestamp-samples[i-1].timestamp>gap)
 const narrow=(graph.value?.clientWidth||0)<450
 chart.setOption({
  animation:false,textStyle:{fontFamily:css.fontFamily},color:m.colors.map(color),
  grid:{left:3,right:16,bottom:3,top:14,containLabel:true},
  tooltip:{trigger:'axis',confine:true,renderMode:'richText',valueFormatter:(v:number)=>v==null?'—':traffic?speed(v/factor):Number(v).toFixed(2)+unit},
  dataZoom:[{type:'inside',zoomOnMouseWheel:'ctrl',moveOnMouseMove:false}],
  xAxis:{type:'time',axisPointer:{label:{formatter:(p:{value:number})=>new Date(p.value).toLocaleString(undefined,{timeZone})}},min:end-span*1000,max:end,splitNumber:narrow?3:6,axisLabel:{color:color('muted'),fontSize:11,hideOverlap:true,formatter:(v:number)=>windows[range.value]>86400?new Date(v).toLocaleDateString(undefined,{timeZone,month:'short',day:'numeric'}):new Date(v).toLocaleTimeString(undefined,{timeZone,hour:'2-digit',minute:'2-digit',second:live.value?'2-digit':undefined,hourCycle:'h23'})},axisLine:{show:false},axisTick:{show:false}},
  yAxis:{type:'value',min:0,max:percent?100:undefined,splitNumber:4,axisLabel:{color:color('muted'),fontSize:11,formatter:'{value}'+(percent?'%':'')},splitLine:{lineStyle:{color:color('line'),type:'dashed'}}},
  series:m.keys.map((k,i)=>({name:m.names[i],type:'line',showSymbol:sparse,symbol:'circle',symbolSize:4,lineStyle:{width:2},areaStyle:{color:{type:'linear',x:0,y:0,x2:0,y2:1,colorStops:[{offset:0,color:color(m.colors[i])},{offset:1,color:color('surface')}]},opacity:.17},data:hidden.value.includes(m.names[i])?[]:line(k as Field)}))
 },{replaceMerge:['series']})
}
let historyRequest:AbortController|undefined
async function history(reset=false){
 historyRequest?.abort()
 if(reset){saved.value=undefined;historyError.value='';chart?.clear()}
 loading.value=false
 if(document.hidden)return
 if(live.value){draw();return}
 const own=historyRequest=new AbortController()
 loading.value=true
 lastHistory=Date.now()
 try{
  const result=await request<History>('/dashboard/history?range='+range.value,{signal:AbortSignal.any([own.signal,AbortSignal.timeout(20000)])})
  if(own.signal.aborted)return
  if(!Array.isArray(result?.points)||!Number.isInteger(result.count)||result.count<result.points.length||result.points.some((p,i)=>!validSample(p)||i>0&&p.timestamp<result.points[i-1].timestamp))throw Error()
  saved.value=result
  historyError.value=''
 }catch{
  if(!own.signal.aborted)historyError.value='History unavailable. Saved statistics may be out of date.'
 }finally{
  if(!own.signal.aborted){loading.value=false;draw()}
 }
}
function append(p:Sample){
 if(!validSample(p)){
  liveError.value=true
  return
 }
 if(p.timestamp<=(current.value?.timestamp||0))return
 lastSample.value=Date.now()
 liveError.value=false
 current.value=p
 // Bound memory while keeping an hour of original two-second readings for peaks.
 recent.value=[...recent.value.slice(-1800),p]
 draw()
}
let generation=0,stream:EventSource|undefined,timer=0,watchdog=0
function resume(e:PageTransitionEvent){if(e.persisted)visibility()}
function refresh(){
  const id=++generation
  stream?.close();clearTimeout(timer);clearTimeout(watchdog)
  if(document.hidden)return
  async function poll(){
    if(id!==generation)return
    try{const sample=await request<Sample>('/dashboard/live',{signal:AbortSignal.any([life.signal,AbortSignal.timeout(8000)])});if(id===generation)append(sample)}
    catch{if(id===generation)liveError.value=true}
    if(id===generation)timer=window.setTimeout(poll,liveError.value?10000:2500)
  }
  if(!window.EventSource)return void poll()
  const source=stream=new EventSource('/dashboard/stream')
  function fallback(){
    if(id!==generation||source!==stream)return
    source.close();stream=undefined;clearTimeout(watchdog)
    if(id===generation)void poll()
  }
  const guard=()=>{clearTimeout(watchdog);watchdog=window.setTimeout(fallback,7500)}
  guard()
  source.onmessage=e=>{if(id===generation&&source===stream){guard();try{append(JSON.parse(e.data))}catch{fallback()}}}
  source.onerror=fallback
  source.addEventListener('renew',()=>{source.close();if(id===generation)refresh()})
}
let life=new AbortController(),timerUI=0
async function summary(signal:AbortSignal){
 try{
  const result=await request<Record<string,string|number>>('/dashboard/summary',{signal:AbortSignal.any([signal,AbortSignal.timeout(20000)])})
  if(signal.aborted)return
  for(const key of ['host','ip','os','uptime','cpuSize','ram','free','total','websites','apps','services','databases']){
    data[key]=String(result[key]??'—')
  }
 }catch{
  if(signal.aborted)return
  data.ip='Unavailable'
  data.websites=data.apps=data.services=data.databases='—'
 }
}
async function overview(){
 const signal=life.signal
 lastOverview=Date.now()
 summary(signal)
 health.value?.refresh(signal)
 if(!directory.value.length)directoryState.value='loading'
 try{
  const rows=await request<Item[]>('/dashboard/platforms',{signal:AbortSignal.any([signal,AbortSignal.timeout(15000)])})
  if(!Array.isArray(rows))throw Error()
  if(!signal.aborted){directory.value=rows;directoryState.value='ready'}
 }catch{if(!signal.aborted){directory.value=[];directoryState.value='unavailable'}}
}
function openJobs(){window.dispatchEvent(new Event('dc-jobs'))}
async function activity(){
 lastJobs=Date.now()
 const signal=life.signal
 try{
  const rows=await request<Job[]>('/settings/jobs',{signal:AbortSignal.any([signal,AbortSignal.timeout(12000)])})
  if(!signal.aborted){jobs.value=rows.slice(0,4);jobsError.value=false}
 }catch{if(!signal.aborted)jobsError.value=true}
}
const events=computed(()=>jobs.value.map(j=>describeJob(j,now.value)))
function tick(){
 if(document.hidden)return
 now.value=Date.now()
 if(now.value-lastOverview>=60000)overview()
 if(admin&&now.value-lastJobs>=15000)activity()
 if(!live.value&&!loading.value&&now.value-lastHistory>=(windows[range.value]<=86400?60000:300000))history()
}
function stop(){
 generation++;stream?.close();historyRequest?.abort();life.abort()
 clearTimeout(timer);clearTimeout(watchdog);clearInterval(timerUI)
}
function visibility(){
 stop()
 if(document.hidden)return
 // Do not show stale site and activity results during revalidation on resume.
 if(Date.now()-lastOverview>=60000)directory.value=[]
 if(Date.now()-lastJobs>=15000)jobs.value=[]
 life=new AbortController()
 now.value=Date.now()
 refresh();history();overview()
 if(admin)activity()
 timerUI=window.setInterval(tick,2500)
}
async function copy(){
  try{
    if(navigator.clipboard) await navigator.clipboard.writeText(data.ip!)
    else{
      const range=document.createRange()
      range.selectNodeContents(document.querySelector('#public-ipv4-text')!)
      const selection=window.getSelection()!
      selection.removeAllRanges();selection.addRange(range)
      if(!document.execCommand('copy'))throw Error()
      selection.removeAllRanges()
    }
    tell({kind:'success',title:'IP address copied'})
  }catch{tell({kind:'error',title:'Copy failed',hint:'Select the public address and copy it manually.'})}
}
const resize=new ResizeObserver(()=>{chart?.resize();draw()})
watch(metric,()=>{hidden.value=[];chart?.clear();draw()})
watch(range,()=>history(true))
onMounted(async()=>{
 visibility()
 document.addEventListener('visibilitychange',visibility)
 window.addEventListener('pageshow',resume)
 window.addEventListener('pagehide',stop)
 window.addEventListener('dc-theme',draw)
 try{
  const [{init}]=await Promise.all([import('./charts'),document.fonts.ready])
  if(graph.value){chart=init(graph.value);resize.observe(graph.value);draw()}
 }catch{chartError.value='Chart unavailable. Reload the page to fetch the panel assets.'}
})
onUnmounted(()=>{
 stop();resize.disconnect();chart?.dispose()
 document.removeEventListener('visibilitychange',visibility)
 window.removeEventListener('pageshow',resume)
 window.removeEventListener('pagehide',stop)
 window.removeEventListener('dc-theme',draw)
})
const containers=computed(()=>admin?directory.value.filter(item=>item.docker):[])
function containerDetails(item:Item){
 const sample=item.docker
 if(!sample?.Status)return 'No recent sample'
 const usage=sample.Available?' · '+sample.CPU.toFixed(1)+'% CPU · '+sample.Memory.toFixed(1)+' MiB':''
 const time=new Date(sample.At)
 const stats=sample.Status+' · '+sample.Running+'/'+sample.Total+' running'+usage
 return item.docker_historical?'Last recorded '+time.toLocaleString(undefined,{timeZone})+' · '+stats:stats+' · '+time.toLocaleTimeString(undefined,{timeZone})
}
const runtimeNames:Record<string,string>={php:'PHP',go:'Go',node:'Node.js',python:'Python',docker:'Docker',static:'Static',proxy:'Proxy',binary:'Binary'}
</script>
<template>
<div class="dc home">
 <div class="between pagehead">
  <div class="heading">
   <div class="row"><h1>Dashboard</h1><span :class="['status',{off:stale||!current}]" role="status"><i class="dot"></i>{{stale?'Stale':current?'Live':'Connecting'}}</span></div>
   <div class="meta"><span>{{data.os}}</span><span>{{data.host}}</span><span>Uptime {{current?.uptime||data.uptime}}</span></div>
  </div>
  <a v-if="config.role==='admin'||config.role==='site_manager'" href="/platforms/new" class="primary"><Icon name="plus"/>New platform</a>
 </div>
 <section class="readings" aria-label="Live resources">
  <button v-for="card in cards" :key="card.m.label" class="card metric" :style="{'--ink':'var(--'+card.ink+')'}" @click="metric=card.m" :aria-pressed="metric===card.m">
   <span class="row"><Icon :name="card.m.icon"/>{{card.m.label}}{{card.m===cpu||card.m===disk?' usage':''}}<span v-if="card.warn" class="warning">High</span></span>
   <strong v-if="card.m!==network">{{card.value}}<span>%</span></strong>
   <strong v-else class="speed"><span>↓</span>{{card.value.split(' ')[0]}}<span>{{card.value.split(' ')[1]}}</span></strong>
   <small>{{card.detail}}</small>
   <svg class="trend" viewBox="0 0 160 40" preserveAspectRatio="none" aria-hidden="true">
    <defs><linearGradient :id="'trend-'+card.m.label" x1="0" x2="0" y1="0" y2="1"><stop stop-color="currentColor" stop-opacity=".22"/><stop offset="1" stop-color="currentColor" stop-opacity="0"/></linearGradient></defs>
    <path v-if="card.path" :d="card.path+' L160 40 L0 40 Z'" :fill="'url(#trend-'+card.m.label+')'"/>
    <path :d="card.path" stroke="currentColor" fill="none" vector-effect="non-scaling-stroke" stroke-width="1.6"/>
   </svg>
  </button>
 </section>
 <div class="overview-grid" :class="{expanded}">
  <section class="card monitor">
   <div class="between chart-head">
    <h2>Resource monitor</h2>
    <div class="row">
     <div class="segment" role="group" aria-label="Time range"><button v-for="(_,key) in windows" :key="key" :aria-pressed="key===range" @click="range=key">{{key}}</button></div>
     <button class="plain expand-chart" :aria-pressed="expanded" :aria-label="expanded?'Restore chart width':'Expand chart'" @click="expanded=!expanded"><Icon :name="expanded?'minimize-2':'maximize-2'"/></button>
    </div>
   </div>
   <div class="metric-tabs" role="group" aria-label="Metric">
    <button v-for="m in metrics" :key="m.label" :aria-pressed="metric===m" @click="metric=m">{{m.label}}</button>
   </div>
   <div class="between chart-key">
    <template v-for="s in stats" :key="s.name">
     <button v-if="stats.length>1" class="plain" :aria-pressed="!hidden.includes(s.name)" @click="toggleSeries(s.name)"><i class="dot" :style="{background:'var(--'+s.ink+')'}"></i>{{s.name}}</button>
     <span v-else><i class="dot" :style="{background:'var(--'+s.ink+')'}"></i>{{s.name}}</span>
    </template>
    <small v-if="metric===network">{{scale.unit}}</small>
    <small v-else-if="metric===load">Load average</small>
    <small v-else-if="metric===memory&&current?.memory_total">{{bytes(current.memory_bytes)}} used</small>
    <small v-else-if="metric===disk&&current?.disk_total">{{bytes(current.disk_bytes)}} used</small>
    <small v-else-if="metric===cpu&&current?.cpu_core_usage?.length">Peak core {{Math.max(...current.cpu_core_usage).toFixed(1)}}%</small>
   </div>
   <div ref="graph" class="graph" role="img" :aria-label="metric.label+(live?' live, up to 5 minutes':' over '+range)"></div>
   <p v-if="chartError||historyError" class="chart-notice" role="status">{{chartError||historyError}}</p>
   <p v-if="stale" class="chart-notice" role="status">{{(current?'Live data interrupted. Last reading at '+new Date(current.timestamp*1000).toLocaleTimeString(undefined,{timeZone}):'Waiting for live data…')}}</p>
   <div class="chart-stats">
    <div v-for="(title,i) in [stale?'Last reading':'Current','Average','Peak']" :key="title">
     <small :title="i===1?(live?'Average of visible live readings':'Average of saved samples in this range'):i===2?(live?'Highest visible live reading':'Highest saved or recent live reading'):''">{{title}}</small>
     <span v-for="s in stats" :key="s.name"><i v-if="stats.length>1" class="dot" :style="{background:'var(--'+s.ink+')'}"></i><span class="sr-only">{{s.name}} </span>{{s.values[i]}}</span>
    </div>
   </div>
   <small v-if="live" class="collect">Live readings · Up to 5 minutes in this tab</small>
   <small v-else-if="!saved?.count&&!historyError" class="collect">{{loading?'Loading history…':'Collecting historical samples…'}}</small>
   <details class="core-values" v-if="metric===cpu&&current?.cpu_core_usage?.length">
    <summary>Per-core usage · {{current.cpu_core_usage.length}} cores</summary>
    <span v-for="(percent,index) in current.cpu_core_usage" :key="index">Core {{index+1}} · {{percent.toFixed(1)}}%</span>
   </details>
  </section>
  <ServerHealth v-if="admin" ref="health"/>
  <section v-else class="card server-info">
   <h2>Server information</h2>
   <div v-for="[label,value] in [['Operating system',data.os],['Uptime',current?.uptime||data.uptime],['Processors',data.cpuSize+' vCPU'],['Memory',data.ram],['Storage',data.total],['Platforms',directoryState==='ready'?directory.length:'—']]" :key="label" class="between"><span>{{label}}</span><b>{{value}}</b></div>
  </section>
 </div>
 <div class="overview-grid" :class="{single:!admin}">
  <section class="card portfolio">
   <div class="blockhead between"><h2>Platforms<small v-if="directoryState==='ready'">{{directory.length}}</small></h2><a href="/platforms" class="link">View all<Icon name="arrow-right"/></a></div>
   <p class="empty" v-if="!directory.length">{{directoryState==='ready'?'No platforms yet.':directoryState==='unavailable'?'Could not load platforms.':'Loading platforms…'}}</p>
   <template v-else>
    <div class="site-line labels"><span>Platform</span><span>Runtime</span><span>Health</span><span>SSL</span></div>
    <a v-for="item in directory.slice(0,5)" :key="item.link" class="site-line" :href="item.link">
     <b :title="item.name">{{item.name}}</b><span>{{runtimeNames[item.kind]||item.kind}} {{item.version}}</span>
     <span class="condition" :class="item.enabled?item.health:'off'" :title="item.checked?'Checked '+new Date(item.checked*1000).toLocaleString(undefined,{timeZone}):'No recent check'"><i class="dot"></i>{{item.enabled?(item.health==='setup'?'Setup needed':item.health||'Unverified'):'Maintenance'}}</span>
     <span class="condition" :class="item.ssl"><Icon name="shield"/>{{sslNames[item.ssl||'unknown']}}</span>
    </a>
   </template>
  </section>
  <section v-if="admin" class="card timeline">
   <div class="blockhead between"><h2>Recent activity</h2><button class="plain link" @click="openJobs">View all<Icon name="arrow-right"/></button></div>
   <p v-if="jobsError||!events.length" class="empty">{{jobsError?'Activity unavailable.':'No recent jobs.'}}</p>
   <a v-for="job in events" v-else :key="job.id" class="job-row" :href="job.link">
    <i class="tile" :class="job.state"><Icon :name="job.icon"/></i>
    <span>{{job.name}}<small>{{job.site?job.site+' · ':''}}{{job.state}}{{job.stage&&job.state==='running'?' · '+job.stage:''}}</small></span>
    <time :datetime="job.updated_at" :title="new Date(job.updated_at).toLocaleString(undefined,{timeZone})">{{job.age}}</time>
   </a>
  </section>
 </div>
 <section v-if="containers.length" class="card container-list">
  <div class="blockhead"><h2>Docker applications</h2></div>
  <a v-for="item in containers" :key="item.link" class="job-row" :href="item.link+'#docker'">
   <i class="tile"><Icon name="container"/></i>
   <span>{{item.name}}<small>{{containerDetails(item)}}</small></span>
  </a>
 </section>
 <section class="card summary">
  <span>Public IPv4 <b id="public-ipv4-text">{{data.ip}}</b><button v-if="data.ip&&data.ip!=='—'&&data.ip!=='Unavailable'" aria-label="Copy public IPv4 address" class="plain" @click="copy"><Icon name="copy"/></button></span>
  <span>Load · 1 min <b>{{current?.load_1?.toFixed(2)??data.load}}</b></span>
  <span>{{data.cpuSize}} vCPU · {{current?.memory_total?bytes(current.memory_total):data.ram}} RAM · {{current?.disk_total?bytes(current.disk_total):data.total}} disk</span>
  <span v-if="admin">{{directoryState==='ready'?directory.length:data.websites}} websites · {{data.apps}} apps · {{health?.inventoryCount??data.services}} services · {{data.databases}} databases</span>
 </section>
</div>
</template>
