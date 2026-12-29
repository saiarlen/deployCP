<script setup lang="ts">
import {ref} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent} from 'reka-ui'
import PlatformDialogs from './PlatformDialogs.vue'
const form=document.querySelector<HTMLFormElement>('#dc-database')!
const sections=Array.from(form.querySelectorAll<HTMLElement>('[data-db-tool]'))
// Reka includes the value in both the trigger ID and the panel's aria-labelledby.
const toolKey=(section:HTMLElement)=>section.dataset.dbTool!.replaceAll(' ','-')
const tab=ref('Tables')
form.addEventListener('reset',()=>tab.value='Tables')
form.addEventListener('submit',event=>{if((event.submitter as HTMLButtonElement)?.value==='tables')tab.value='Tables'})
const vTool={mounted:(el:HTMLElement,{value}:{value:HTMLElement})=>el.append(value)}
</script>
<template>
 <PlatformDialogs/>
 <TabsRoot v-model="tab" :unmount-on-hide="false">
  <TabsList class="pm-subnav" aria-label="Database tools">
   <TabsTrigger v-for="section in sections" :key="toolKey(section)" :value="toolKey(section)">{{section.dataset.dbTool}}</TabsTrigger>
  </TabsList>
  <TabsContent v-for="section in sections" :key="toolKey(section)" :value="toolKey(section)">
   <div v-tool="section"/>
  </TabsContent>
 </TabsRoot>
</template>
