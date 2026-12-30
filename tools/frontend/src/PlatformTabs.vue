<script setup lang="ts">
import {ref} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent} from 'reka-ui'

const groups=Array.from(document.querySelectorAll<HTMLElement>('.manage-panel')).flatMap(panel=>{
 const sections=Array.from(panel.querySelectorAll<HTMLElement>('[data-pane]'))
 if(sections.length<2)return []
 const name=panel.dataset.panel!
 const target=document.createElement('div')
 target.className='pm-panes'
 sections[0].before(target)
 const panes=sections.map(section=>({section,label:section.dataset.pane!,key:section.dataset.section||(name==='docker'?section.dataset.pane!:name)}))
 const current=ref(panes[0].key)
 function choose(key:string){
   document.dispatchEvent(new CustomEvent('platform-navigate',{detail:key}))
 }
 const sync=()=>{
   const fallback=name==='docker'&&panel.dataset.deployment==='empty'?'docker-deployment':panes[0].key
   current.value=panes.find(p=>p.key===panel.dataset.destination)?.key||fallback
 }
 if(name==='docker')panel.addEventListener('docker-setup',sync)
 document.addEventListener('platform-section',sync)
 sync()
 return [{target,name,panes,current,choose}]
})
// Keep the same DOM nodes, including drafts, listeners and CSRF fields.
const vSection={mounted:(el:HTMLElement,{value}:{value:HTMLElement})=>el.append(value)}
</script>
<template>
 <Teleport v-for="group in groups" :key="group.name" :to="group.target">
  <TabsRoot :model-value="group.current.value" :unmount-on-hide="false" @update:model-value="k=>group.choose(String(k))">
   <TabsList class="pm-subnav" :aria-label="group.name">
    <TabsTrigger v-for="pane in group.panes" :key="pane.key" :value="pane.key">{{pane.label}}<span v-if="pane.section.dataset.count" class="pa-count" aria-hidden="true">{{pane.section.dataset.count}}</span></TabsTrigger>
   </TabsList>
   <TabsContent v-for="pane in group.panes" :key="pane.key" :value="pane.key"><div v-section="pane.section"/></TabsContent>
  </TabsRoot>
 </Teleport>
</template>
