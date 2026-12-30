<script setup lang="ts">
import {timeZone} from './timezone'
import {ref,computed} from 'vue'
import {directory,directoryState,request,sslIssues,sslNames} from './client'
type Unit={name:string,state:string}
type Snapshot={checked:number,inventory_count?:number,services:Unit[]|null,firewall:string,docker?:string,backup:string,backup_at?:number,backup_site?:number}
const info=ref<Snapshot>(),error=ref(false),expanded=ref(false)
let receivedAt=0
async function refresh(signal:AbortSignal){
 if(Date.now()-receivedAt>=90000)info.value=undefined
 try{
  const data=await request<Snapshot>('/dashboard/health',{signal:AbortSignal.any([signal,AbortSignal.timeout(15000)])})
  if(!Number.isFinite(data.checked)||!data.firewall||!data.backup||!(data.services===null||Array.isArray(data.services)))throw Error()
  if(!signal.aborted){receivedAt=Date.now();info.value=data;error.value=false}
 }catch{if(!signal.aborted){info.value=undefined;error.value=true}}
}
defineExpose({refresh,inventoryCount:computed(()=>info.value?.inventory_count)})
const names:Record<string,string>={nginx:'Nginx',mariadb:'MariaDB',postgresql:'PostgreSQL','redis-server':'Redis',fail2ban:'Fail2ban',varnish:'Varnish',proftpd:'ProFTPD'}
const services='/settings?tab=services'
function serviceIcon(name:string){
 if(/mariadb|postgres|redis|mysql/i.test(name))return 'database'
 if(name==='nginx')return 'globe'
 if(name.includes('php'))return 'code'
 if(name==='fail2ban')return 'shield-check'
 return 'server'
}
const units=computed(()=>(info.value?.services||[]).map(u=>({
 ...u,name:names[u.name]||u.name.replace(/^php([0-9.]+)-fpm$/,'PHP $1 FPM'),link:services,icon:serviceIcon(u.name)
})))
const checks=computed(()=>{
 const h=info.value
 if(!h)return []
 const backup=directory.value.find(x=>x.id===h.backup_site)
 const cert=sslIssues.map(key=>directory.value.filter(s=>s.ssl===key)).find(a=>a.length)
 const valid=directory.value.filter(s=>s.ssl==='valid').length
 const ssl=directoryState.value!=='ready'?'unknown':cert?.[0].ssl||(!valid?'none':valid===directory.value.length?'valid':'partial')
 return [
  ...(!h.services?[{name:'System services',icon:'server',state:'unknown',link:services}]:[]),
  ...(h.docker?[{name:'Docker',icon:'container',state:h.docker,link:services}]:[]),
  {name:'Firewall',icon:'shield',state:h.firewall,link:'/settings?tab=firewall'},
  {name:'Last site backup',icon:'archive',state:h.backup,link:backup?backup.link+'#backups':'/platforms',title:h.backup_at?new Date(h.backup_at*1000).toLocaleString(undefined,{timeZone}):''},
  {name:'SSL certificates',icon:'lock-keyhole',state:ssl,count:cert?.length,link:cert?.length===1?cert[0].link+'#ssl':'/platforms'}
 ]
})
const rows=computed(()=>[...units.value.slice(0,expanded.value?undefined:Math.max(2,7-checks.value.length)),...checks.value])
const labels:Record<string,string>={...sslNames,none:'None',completed:'Completed',unknown:'Unavailable',interrupted:'Interrupted'}
</script>
<template>
 <section class="card server-info">
  <div class="between"><h2>Server health</h2><small v-if="info" :title="new Date(info.checked*1000).toLocaleString(undefined,{timeZone})">Checked {{new Date(info.checked*1000).toLocaleTimeString([],{timeZone,hour:'2-digit',minute:'2-digit'})}}</small></div>
  <p v-if="!info" class="empty">{{error?'Health checks unavailable.':'Checking server…'}}</p>
  <a v-for="r in rows" :key="r.name" class="health-row" :href="r.link" :title="'title' in r?String(r.title||''):''">
   <Icon :name="r.icon"/><span>{{r.name}}</span>
   <span class="condition" :class="r.state"><i class="dot"></i>{{'count' in r&&r.count?r.count+' ':''}}{{labels[r.state]||r.state}}</span>
  </a>
  <button v-if="units.length+checks.length>7" class="plain more-units" @click="expanded=!expanded" :aria-expanded="expanded">{{expanded?'Show fewer services':'Show all '+units.length+' services'}}<Icon :name="expanded?'chevron-up':'chevron-down'"/></button>
 </section>
</template>
