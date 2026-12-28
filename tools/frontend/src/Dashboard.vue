<script setup lang="ts">
import {computed,ref,onMounted,onUnmounted,watch} from 'vue'
import {admin,config,directory,directoryState,list,request,tell,report} from './client'
const props=defineProps<{data:DOMStringMap}>()
type Sample={timestamp:number,cpu_usage:number,memory_used:number,disk_used:number,load_1:number,load_5:number,load_15:number,network_rx_bps:number,network_tx_bps:number,cpu_core_usage?:number[]}
const series=[
 ['Network traffic',['Inbound','Outbound'],(p:Sample)=>[p.network_rx_bps*8/1e6,p.network_tx_bps*8/1e6],'Mbps'],
 ['CPU',['Average','Peak core'],(p:Sample)=>[p.cpu_usage,p.cpu_core_usage?.length?Math.max(...p.cpu_core_usage):null],'%'],
 ['Memory',['Used'],(p:Sample)=>[p.memory_used],'%'],
 ['Disk',['Used'],(p:Sample)=>[p.disk_used],'%'],
 ['Load',['1 min','5 min','15 min'],(p:Sample)=>[p.load_1,p.load_5,p.load_15],'']
] as const
const cards=[['CPU usage','cpu','cpu_usage','mint'],['Memory','memory-stick','memory_used','violet'],['Disk usage','hard-drive','disk_used','blue']] as const
const windows={'1h':3600,'1d':86400,'7d':604800,'30d':2592000,'90d':7776000}
const range=ref<keyof typeof windows>('1h'),metric=ref(0)
const graph=ref<HTMLElement>(),chartError=ref(''),historyError=ref(''),liveError=ref(false)
const jobs=ref<any[]>([]),jobsError=ref(false)
const current=ref<Sample>(),points=ref<Sample[]>([])
const data=props.data
const totals=computed(()=>[data.cpuSize+' vCPU',data.ram+' RAM',data.free+' free of '+data.total])
function spark(field:keyof Sample){
  const values=points.value.slice(-75).map(p=>Number(p[field]))
  if(values.length<2)return ''
  const top=Math.max(...values),bottom=Math.min(...values)
  return values.map((v,i)=> (i?'L':'M')+(i*150/(values.length-1)).toFixed(1)+' '+(42-34*(v-bottom)/Math.max(1,top-bottom)).toFixed(1)).join(' ')
}
let chart:ReturnType<typeof import('./charts').init>|undefined
function draw(){
  if(!chart)return
  const css=getComputedStyle(document.body)
  const color=(key:string)=>css.getPropertyValue('--'+key).trim()
  const [_,names,read,unit]=series[metric.value]
  const samples=points.value
  const end=(samples.at(-1)?.timestamp||Date.now()/1000)*1000
  chart.setOption({
    animation:false,color:['mint','violet','blue'].map(color),
    grid:{left:8,right:23,bottom:8,top:44,containLabel:true},
    legend:{left:0,top:0,textStyle:{color:color('sub')},itemWidth:9,itemHeight:9,icon:'circle'},
    tooltip:{trigger:'axis',confine:true,renderMode:'richText',valueFormatter:(v:number)=>v==null?'—':Number(v).toFixed(2)+' '+unit},
    dataZoom:[{type:'inside',zoomOnMouseWheel:'ctrl',moveOnMouseMove:false}],
    xAxis:{type:'time',min:end-windows[range.value]*1000,max:end,splitNumber:5,axisLabel:{color:color('muted'),hideOverlap:true},axisLine:{show:false},axisTick:{show:false}},
    yAxis:{type:'value',min:0,max:unit==='%'?100:undefined,splitNumber:4,axisLabel:{color:color('muted'),formatter:'{value}'+(unit==='%'?'%':'')},splitLine:{lineStyle:{color:color('line'),type:'dashed'}}},
    series:names.map((name,i)=>({name,type:'line',showSymbol:samples.length===1,lineStyle:{width:1.8},areaStyle:{opacity:.09},data:samples.map(p=>[p.timestamp*1000,read(p)[i]])}))
  },{replaceMerge:['series']})
}
let controller:AbortController|undefined
async function history(){
  controller?.abort()
  const own=controller=new AbortController()
  points.value=[]
  historyError.value=''
  chart?.clear()
  try{
    const {points:history}=await request<{points:Sample[]}>('/dashboard/history?range='+range.value,{signal:AbortSignal.any([own.signal,AbortSignal.timeout(20000)])})
    if(own.signal.aborted)return
    points.value=history||[]
  }catch{
    if(own.signal.aborted)return
    historyError.value='History unavailable. Showing new samples only.'
  }
  if(current.value)append(current.value)
  else draw()
}
function append(p:Sample){
  if(!Number.isFinite(p.timestamp))return
  liveError.value=false
  current.value=p
  const last=points.value.at(-1)
  if(!last||last.timestamp<p.timestamp)points.value.push(p)
  else if(last.timestamp===p.timestamp)points.value[points.value.length-1]=p
  const min=p.timestamp-windows[range.value]
  while(points.value.length&&points.value[0].timestamp<min)points.value.shift()
  if(points.value.length>1400)points.value=points.value.filter((_,i)=>i%2===0||i===points.value.length-1)
  draw()
}
let generation=0,stream:EventSource|undefined,timer=0,watchdog=0
function resume(e:PageTransitionEvent){if(e.persisted)refresh()}
function refresh(){
  const id=++generation
  stream?.close();clearTimeout(timer);clearTimeout(watchdog)
  if(document.hidden)return
  async function poll(){
    if(id!==generation)return
    try{const sample=await request<Sample>('/dashboard/live');if(id===generation)append(sample)}
    catch{liveError.value=true}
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
let jobsTimer=0
async function activity(){
  if(!admin||document.hidden)return
  try{jobs.value=(await request<any[]>('/settings/jobs')).slice(0,4);jobsError.value=false}
  catch{jobsError.value=true}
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
const resize=new ResizeObserver(()=>chart?.resize())
watch(metric,()=>{chart?.clear();draw()})
watch(range,history)
onMounted(async()=>{
  list();activity();refresh();history()
  if(admin)jobsTimer=window.setInterval(activity,15000)
  document.addEventListener('visibilitychange',refresh)
  window.addEventListener('pageshow',resume)
  window.addEventListener('dc-theme',draw)
  try{
    const {init}=await import('./charts')
    if(graph.value){chart=init(graph.value);resize.observe(graph.value);draw()}
  }catch{chartError.value='Chart unavailable. Reload the page to fetch the panel assets.'}
})
onUnmounted(()=>{
  generation++;stream?.close();controller?.abort()
  clearTimeout(timer);clearTimeout(watchdog);clearInterval(jobsTimer)
  resize.disconnect();chart?.dispose()
  document.removeEventListener('visibilitychange',refresh)
  window.removeEventListener('pageshow',resume)
  window.removeEventListener('dc-theme',draw)
})
</script>
<template>
<div class="dc home">
 <div class="between pagehead">
  <div class="heading"><div class="row"><h1>Dashboard</h1><span v-if="current" :class="['status',{off:liveError}]"><i class="dot"></i>{{liveError?'Stale':'Live'}}</span></div>
   <div class="meta"><span>{{data.os}}</span><span>{{data.host}}</span><span>Uptime {{data.uptime}}</span></div>
  </div>
  <a v-if="config.role==='admin'||config.role==='site_manager'" href="/platforms/new" class="primary"><Icon name="plus"/>New platform</a>
 </div>
 <section class="metrics">
  <button v-for="([label,icon,field,ink],i) in cards" :key="field" class="card metric" @click="metric=i+1" :aria-pressed="metric===i+1">
   <div><h3 class="row"><Icon :name="icon"/>{{label}}</h3><strong>{{Number(current?.[field]??data[field]).toFixed(1)}}<span>%</span></strong><p>{{totals[i]}}</p></div>
   <svg class="mini" viewBox="0 0 150 50" :style="{color:'var(--'+ink+')'}" aria-hidden="true">
    <defs><linearGradient :id="ink" x1="0" x2="0" y1="0" y2="1"><stop stop-color="currentColor" stop-opacity=".3"/><stop offset="1" stop-color="currentColor" stop-opacity=".01"/></linearGradient></defs>
    <path v-if="spark(field)" :d="spark(field)+' L150 50 L0 50 Z'" :fill="'url(#'+ink+')'"/>
    <path :d="spark(field)" stroke="currentColor" fill="none" stroke-width="1.7"/>
   </svg>
  </button>
 </section>
 <div class="split">
  <section class="card traffic">
   <div class="between">
    <select v-model="metric" aria-label="Metric"><option v-for="(s,i) of series" :value="i" :key="i">{{s[0]}}</option></select>
    <div class="segment"><button v-for="(_,key) in windows" :key="key" :aria-pressed="key===range" @click="range=key">{{key}}</button></div>
   </div>
   <div ref="graph" class="graph" role="img" :aria-label="series[metric][0]+' '+series[metric][3]+' over '+range"></div>
   <details class="core-values" v-if="metric===1&&current?.cpu_core_usage?.length">
    <summary>Current CPU usage by core</summary>
    <span v-for="(percent,index) in current.cpu_core_usage" :key="index">Core {{index+1}} · {{percent.toFixed(1)}}%</span>
   </details>
   <small>{{chartError||historyError||(liveError?'Live data unavailable. Reconnecting…':points.length+' samples · '+series[metric][3])}}</small>
  </section>
  <section class="card activity" v-if="admin&&jobs.length&&!jobsError">
   <div class="between"><h2>Recent activity</h2><a class="link" href="/settings?tab=events">View all<Icon name="arrow-right"/></a></div>
   <a v-for="job in jobs" :key="job.id" class="event" href="/settings?tab=services">
    <i class="tile" :class="job.state"><Icon name="activity"/></i>
    <span>{{job.kind.replaceAll('.',' ')}}<small>{{job.stage||job.state}}</small></span><time>{{new Date(job.updated_at).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}}</time>
   </a>
  </section>
  <section v-else class="card profile">
   <h2>Server profile</h2>
   <div v-for="[label,val] of [['Websites',data.websites],['Applications',data.apps],['Services',data.services],['Databases',data.databases]]" :key="label" class="simple"><span>{{label}}</span><b>{{val}}</b></div>
  </section>
 </div>
 <section class="card">
  <div class="blockhead between"><h2>Platforms<small>{{directory.length}}</small></h2><a href="/platforms" class="link">View all<Icon name="arrow-right"/></a></div>
  <p class="empty" v-if="!directory.length">{{directoryState==='ready'?'No platforms yet.':directoryState==='unavailable'?'Could not load platforms.':'Loading platforms…'}}</p>
  <a v-for="item in directory.slice(0,5)" :key="item.link" class="simple" :href="item.link">
   <i class="tile"><Icon :name="item.kind==='docker'?'container':'globe'"/></i><span>{{item.name}}</span>
   <b>{{item.kind}}</b><b v-if="item.enabled!=null" :class="['status',{off:!item.enabled}]"><i class="dot"></i>{{item.enabled?'Enabled':'Disabled'}}</b><Icon name="chevron-right"/>
  </a>
 </section>
 <section class="card summary">
  <span>Public IPv4 <b id="public-ipv4-text">{{data.ip}}</b><button v-if="data.ip&&data.ip!=='—'" aria-label="Copy public IPv4 address" class="plain" @click="copy"><Icon name="copy"/></button></span>
  <span>Load · 1 min <b>{{current?.load_1?.toFixed(2)??data.load}}</b></span>
  <span>{{data.cpuSize}} vCPU · {{data.ram}} RAM · {{data.total}} Disk</span>
  <span v-if="admin&&jobs.length">{{data.websites}} websites · {{data.apps}} apps · {{data.services}} services · {{data.databases}} databases</span>
 </section>
</div>
</template>
