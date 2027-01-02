<script setup lang="ts">
import {timeZone} from './timezone'
import {ref,computed,onMounted,onUnmounted} from 'vue'
import {DialogContent,DialogTitle,DialogClose} from 'reka-ui'
import {describeJob,list,request,type Job} from './client'

const emit=defineEmits<{navigate:[]}>()
const rows=ref<Job[]>([]),loading=ref(false),error=ref(false)
const jobs=computed(()=>rows.value.map(job=>describeJob(job)))
const active=computed(()=>rows.value.some(j=>j.state==='running'||j.state==='queued'))
const life=new AbortController()
let timer:number
async function refresh(){
 if(loading.value||document.hidden)return
 clearTimeout(timer)
 loading.value=true
 try{
   const result=await request<Job[]>('/settings/jobs',{signal:AbortSignal.any([life.signal,AbortSignal.timeout(12000)])})
   if(!Array.isArray(result))throw Error()
   rows.value=result
   error.value=false
   if(!life.signal.aborted&&active.value)timer=window.setTimeout(refresh,5000)
 }catch{
   rows.value=[]
   error.value=true
 }finally{loading.value=false}
}
function visible(){
 if(!document.hidden)refresh()
}
onMounted(()=>{
 list()
 refresh()
 document.addEventListener('visibilitychange',visible)
})
onUnmounted(()=>{
 clearTimeout(timer)
 life.abort()
 document.removeEventListener('visibilitychange',visible)
})
</script>
<template>
 <DialogContent class="dc shell-dialog shell-jobs" :aria-describedby="undefined">
  <div class="shell-dialog-head">
   <DialogTitle>Recent jobs</DialogTitle>
   <button type="button" class="plain" :aria-disabled="loading" aria-label="Refresh jobs" title="Refresh jobs" @click="refresh"><Icon name="refresh-cw"/></button>
   <DialogClose class="plain" aria-label="Close recent jobs"><Icon name="x"/></DialogClose>
  </div>
  <div class="shell-scroll" :aria-busy="loading">
   <p v-if="!jobs.length" class="shell-empty" role="status">{{loading?'Loading activity…':error?'Could not refresh activity. Try Refresh jobs or sign in again.':'No jobs yet.'}}</p>
   <a v-for="job in jobs" :key="job.id" class="job" :href="job.link" @click="emit('navigate')">
    <span class="shell-symbol"><Icon :name="job.icon"/></span>
    <div>
     <strong>{{job.name}}</strong>
     <p>{{job.site?job.site+' · ':''}}#{{job.id}}<template v-if="job.stage"> · {{job.stage}}</template></p>
     <p v-if="job.detail">{{job.detail}}</p>
     <small v-if="job.code">{{job.code}}<template v-if="job.reference"> · Reference {{job.reference}}</template></small>
    </div>
    <div class="shell-outcome">
     <span :class="job.state">{{job.state==='complete'?'Completed':job.state}}</span>
     <time v-if="job.age" :datetime="job.updated_at" :title="new Date(job.updated_at).toLocaleString(undefined,{timeZone})">{{job.age}}</time>
    </div>
   </a>
  </div>
  <div class="shell-dialog-foot">
   <span role="status">{{loading?'Refreshing…':error?'Latest status unavailable':active?'Refreshing every 5 seconds':''}}</span>
   <a href="/settings?tab=events" @click="emit('navigate')">View all activity <Icon name="arrow-right"/></a>
  </div>
 </DialogContent>
</template>
