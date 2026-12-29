<script setup lang="ts">
import {ref,watchPostEffect} from 'vue'
import PanelSelect from './PanelSelect.vue'

function group(id:string,selector:string,hint:string,labels:string[]){
 const rows=Array.from(document.querySelectorAll<HTMLElement>(selector))
 const query=ref(''),state=ref(''),kind=ref(''),count=ref(rows.length)
 const search=ref<HTMLInputElement>()
 const values=rows.map(row=>{
   const fw=id==='fw'
   const label=row.querySelector('.settings-user-meta,.service-item-head')
   const status=fw?row.querySelector('.fw-state,.fw-locked')?.textContent:row.dataset.state
   const type=fw?row.dataset.protocol?.toUpperCase():row.dataset.role?.replace('_',' ')
   return {row,status,type,text:((label||row).textContent||'').toLowerCase()}
 })
 const options=(key:'status'|'type',label:string)=>Object.fromEntries([['',label],...values.flatMap(v=>v[key]?[[v[key],v[key]]]:[])])
 watchPostEffect(()=>{
   const term=query.value.trim().toLowerCase()
   if(id==='port'){
     if(search.value){
       search.value.dataset.state=state.value
       search.value.dispatchEvent(new Event('input',{bubbles:true}))
     }
     return
   }
   let matches=0
   for(const item of values){
     item.row.hidden=!!((term&&!item.text.includes(term))||(kind.value&&kind.value!==item.type)||(state.value&&state.value!==item.status))
     if(!item.row.hidden)matches++
   }
   count.value=matches
   if(id==='service')document.getElementById('service-no-results')!.hidden=!!matches||!rows.length
 })
 return {id,hint,search,kindOpen:ref(false),stateOpen:ref(false),query,state,kind,count,total:rows.length,states:options('status',labels[0]),kinds:options('type',labels[1])}
}
const groups=[
 group('user','.settings-user-card','Search users',['All statuses','All roles']),
 group('service','.service-item','Search services',['All statuses']),
 group('port','.port-info-row','Search platform, runtime or port',['All statuses']),
 group('fw','.fw-row','Search rules or addresses',['All statuses','All protocols'])
]
document.addEventListener('platform-section',()=>{
 for(const g of groups)g.kindOpen.value=g.stateOpen.value=false
})
</script>
<template>
 <Teleport v-for="g in groups" :key="g.id" :to="'#st-'+g.id+'-filters'">
  <div v-if="g.total" class="st-tools">
   <input type="search" class="field" :ref="el=>g.search.value=el as HTMLInputElement" :id="g.id==='port'?'port-info-search':g.id+'-search'" :aria-label="g.hint" :placeholder="g.id==='service'?'Search services, tags or ports':g.hint" v-model="g.query.value">
   <PanelSelect v-if="g.kinds['']" v-model:open="g.kindOpen.value" v-model="g.kind.value" :label="g.kinds['']" :options="g.kinds"/>
   <PanelSelect v-model:open="g.stateOpen.value" v-model="g.state.value" :label="g.states['']" :options="g.states"/>
  </div>
  <p v-if="g.total&&!g.count.value&&g.id!=='service'" class="st-empty" role="status">No results. Try a different search or filter.</p>
 </Teleport>
</template>
