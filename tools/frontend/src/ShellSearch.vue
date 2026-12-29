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
const groups=computed(()=>{
 const term=query.value.trim().toLowerCase()
 const platforms=directory.value.map(item=>{
   const match=term&&!item.name.toLowerCase().includes(term)&&item.domains?.find(d=>d.name.toLowerCase().includes(term))
   return [match?match.name+' · '+item.name:item.name,'globe',item.link,item.kind]
 })
 return [
  {label:'Pages',items:[...props.pages,['Profile','user','/profile']]},
  {label:'Platforms',items:platforms},
  {label:'Settings',items:admin?settings:[]}
 ].map(group=>({...group,items:group.items.filter(([name,,,kind])=>
    name.toLowerCase().includes(term)||(kind&&runtimeNames[kind]?.toLowerCase().includes(term))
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
      <a :href="href" class="shell-result" :aria-label="name">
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
