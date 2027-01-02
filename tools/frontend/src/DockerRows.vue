<script setup lang="ts">
import {timeZone} from './timezone'
import {computed,ref} from 'vue'
import {DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem} from 'reka-ui'
import {config} from './client'
type Row={Name:string,State:string,Health:string,Engine?:string,Image:string,Job:boolean,Required:boolean,Restarts:number,OOM:boolean,Exit:string,Started:string,Network:string,IO:string,Pids:string,Size:string,CPU:string,Memory:string}
const props=defineProps<{snapshot:{Rows?:Row[],Active?:string,Stage?:string,Status?:string},link?:string,busy:boolean,site?:HTMLElement}>()
const emit=defineEmits<{action:[action:string,name:string]}>()
const role=props.site?.dataset.role||config.role
const expanded=ref<string[]>([])
const blocked=computed(()=>props.busy||!!props.snapshot.Stage||props.snapshot.Status==='Interrupted')
function toggle(name:string){
 expanded.value=expanded.value.includes(name)?expanded.value.filter(n=>n!==name):[...expanded.value,name]
}
function database(r:Row){
 if(!props.site||blocked.value||!r.Engine||!props.snapshot.Active||r.State!=='running'||!props.site.dataset.tools?.split(' ').includes(r.Engine))return
 return '/websites/'+props.site.dataset.id+'/docker/'+r.Engine+'/'+encodeURIComponent(r.Name)+'/'+props.snapshot.Active
}
function memory(r:Row){
 function bytes(value:string){
  const match=value.trim().match(/^([0-9.]+)\s*(B|KiB|MiB|GiB|TiB|kB|MB|GB)$/i)
  return match?Number(match[1])*({b:1,kib:1024,mib:1048576,gib:1073741824,tib:1099511627776,kb:1e3,mb:1e6,gb:1e9} as Record<string,number>)[match[2].toLowerCase()]:NaN
 }
 const [used,total]=(r.Memory||'').split('/').map(bytes)
 return total?100*used/total:NaN
}
function logs(name:string){
 document.dispatchEvent(new CustomEvent('docker-logs',{detail:name}))
}
</script>
<template>
 <div v-if="!snapshot.Rows?.length" class="dk-empty">
  {{snapshot.Stage|| (snapshot.Status==='Interrupted'?'Check recovery before continuing.':'No containers yet.')}}
  <a v-if="role==='admin'&&!snapshot.Stage" class="pm-link" :href="(link||'')+(snapshot.Status==='Interrupted'?'#docker-recovery':'#docker-deployment')">{{snapshot.Status==='Interrupted'?'Open recovery':'Open deployment'}}</a>
 </div>
 <div v-for="r in snapshot.Rows" :key="r.Name" class="dk-service">
  <div class="dk-line">
   <button class="dk-service-toggle" :aria-expanded="expanded.includes(r.Name)" @click="toggle(r.Name)">
    <Icon :name="expanded.includes(r.Name)?'chevron-down':'chevron-right'"/>
    <span><strong>{{r.Name}}</strong><small>{{r.Image}}</small></span>
   </button>
   <span class="dk-state" :class="r.OOM||r.Health==='unhealthy'||(r.Exit&&r.Exit!=='0')?'attention':r.State==='running'?'healthy':''">{{r.OOM?'Out of memory':r.Health&&r.Health!=='none'?r.State+' · '+r.Health:r.State}}</span>
   <div class="dk-gauge">CPU {{r.CPU||'—'}}<meter v-if="Number.isFinite(parseFloat(r.CPU))" :value="parseFloat(r.CPU)" max="100" aria-label="CPU usage"/></div>
   <div class="dk-gauge">RAM {{r.Memory||'—'}}<meter v-if="Number.isFinite(memory(r))" :value="memory(r)" max="100" aria-label="Memory usage"/></div>
   <small>
    <button v-if="site && (role==='admin'||role==='site_manager')" type="button" class="pm-link dk-log-link" :aria-label="'Logs for '+r.Name" :disabled="blocked" @click="logs(r.Name)">Logs</button>
    <span v-else>{{r.Restarts||0}} restarts</span>
   </small>
   <DropdownMenuRoot v-if="role==='admin'||role==='site_manager'">
    <DropdownMenuTrigger class="pm-more" :aria-label="'Actions for '+r.Name" :disabled="blocked"><Icon name="ellipsis"/></DropdownMenuTrigger>
    <DropdownMenuPortal><DropdownMenuContent class="panel-popup pl-menu" align="end" :collision-padding="8">
     <DropdownMenuItem v-if="link" as-child><a :href="link+'?service='+encodeURIComponent(r.Name)+'#docker-logs'">View logs</a></DropdownMenuItem>
     <DropdownMenuItem v-else @select="logs(r.Name)">View logs</DropdownMenuItem>
     <template v-if="!r.Job">
      <DropdownMenuItem v-if="r.State!=='running'" @select="emit('action','Start',r.Name)">Start</DropdownMenuItem>
      <template v-else>
       <DropdownMenuItem @select="emit('action','Restart',r.Name)">Restart</DropdownMenuItem>
       <DropdownMenuItem class="pm-destructive" @select="emit('action','Stop',r.Name)">Stop</DropdownMenuItem>
      </template>
      <DropdownMenuItem v-if="site&&role==='admin'" @select="emit('action','Recreate',r.Name)">Recreate</DropdownMenuItem>
     </template>
    </DropdownMenuContent></DropdownMenuPortal>
   </DropdownMenuRoot>
  </div>
  <a v-if="database(r)" class="pm-link dk-db" :href="database(r)">{{r.Engine==='redis'?'Redis diagnostics':'Manage database'}} <Icon name="arrow-up-right"/></a>
  <div v-if="expanded.includes(r.Name)" class="dk-details">
   <span>{{r.Job?'Job':r.Required?'Required':'Optional'}}</span>
   <span v-if="r.Started&&!r.Started.startsWith('0001-')">Started {{new Date(r.Started).toLocaleString(undefined,{timeZone})}}</span>
   <span>{{r.Restarts||0}} restarts</span><span v-if="r.Network">Network {{r.Network}}</span><span v-if="r.IO">Disk I/O {{r.IO}}</span>
   <span v-if="r.Pids">PIDs {{r.Pids}}</span><span v-if="r.Size">{{(Number(r.Size)/1048576).toFixed(2)}} MiB writable</span>
   <span v-if="r.Exit">Exit {{r.Exit}}</span>
  </div>
 </div>
</template>
