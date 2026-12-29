<script setup lang="ts">
import {ref,onMounted,shallowRef} from 'vue'
import PanelSelect from './PanelSelect.vue'
import DockerSite from './DockerSite.vue'
import PlatformTabs from './PlatformTabs.vue'
import PlatformFields from './PlatformFields.vue'
import PlatformDialogs from './PlatformDialogs.vue'
import PlatformMenu from './PlatformMenu.vue'
import PlatformHint from './PlatformHint.vue'
import {TooltipProvider,TooltipRoot,TooltipTrigger,TooltipPortal,TooltipContent,ComboboxRoot,ComboboxInput,ComboboxAnchor,ComboboxPortal,ComboboxContent,ComboboxViewport,ComboboxItem,ComboboxEmpty,ComboboxTrigger} from 'reka-ui'

// The original forms own validation, permissions, and posted values.
const docker=!!document.querySelector('[data-docker=site]')
const tabs=Array.from(document.querySelectorAll<HTMLButtonElement>('#manage-tabs [data-tab]'))
const sections=Object.fromEntries(tabs.map(tab=>[tab.dataset.tab!,tab.textContent!.trim()]))
const active=ref(document.querySelector<HTMLElement>('.manage-tab-active')!.dataset.tab!)
const sectionOpen=ref(false),logOpen=ref(false)
function selectSection(id:string){tabs.find(tab=>tab.dataset.tab===id)?.click()}

function placeholder(el:HTMLElement){
 const target=document.createElement('div')
 el.before(target)
 return target
}
const menus=Array.from(document.querySelectorAll<HTMLElement>('[data-pm-menu]')).map(el=>({
 el,target:placeholder(el),label:el.dataset.pmMenu!,open:ref(false),
 items:Array.from(el.querySelectorAll<HTMLAnchorElement|HTMLButtonElement>('button,a'))
}))
// Portal content lives outside the panel that gets hidden on hash navigation.
document.addEventListener('platform-section',()=>{
 sectionOpen.value=logOpen.value=false
 for(const menu of menus)menu.open.value=false
 active.value=document.querySelector<HTMLElement>('.manage-tab-active')!.dataset.tab!
})
function setValue(el:HTMLSelectElement,value:string){
 if(el.disabled||!value)return
 el.value=value
 el.dispatchEvent(new Event('input',{bubbles:true}))
 el.dispatchEvent(new Event('change',{bubbles:true}))
}

// One tooltip for the file toolbar and all dynamically rendered file rows.
const fileAction=shallowRef<HTMLButtonElement>()
const manager=document.querySelector('#fm')
if(manager){
 let timer:number
 function clear(){clearTimeout(timer);fileAction.value=undefined}
 function show(event:Event){
   const button=(event.target as Element).closest<HTMLButtonElement>('button[aria-label]')
   if(!button||button.disabled||button===fileAction.value)return
   clear()
   timer=window.setTimeout(()=>{if(button.isConnected)fileAction.value=button},event.type==='focusin'?0:450)
 }
 for(const type of ['pointerover','focusin'])manager.addEventListener(type,show)
 for(const type of ['pointerout','focusout','click','keydown'])manager.addEventListener(type,clear)
 document.addEventListener('platform-section',clear)
}
const log=document.querySelector<HTMLSelectElement>('#log-file')
const logTarget=log&&placeholder(log)
const files=ref<HTMLOptionElement[]>([]),selected=ref(''),loading=ref(true)
function syncLog(){
 if(!log)return
 files.value=Array.from(log.options).filter(o=>o.value&&!o.disabled)
 selected.value=log.value
 loading.value=log.disabled
 if(loading.value||!files.value.length)logOpen.value=false
 log.hidden=files.value.length>0
}
if(log){
 new MutationObserver(syncLog).observe(log,{childList:true,attributes:true,attributeFilter:['disabled']})
 log.addEventListener('change',syncLog)
 syncLog()
}
onMounted(()=>{
 for(const {el} of menus)el.hidden=true
 document.querySelector('.pm-nav')!.classList.add('enhanced')
})
</script>
<template>
 <TooltipProvider :delay-duration="400" :disable-hoverable-content="true">
 <PanelSelect v-model:open="sectionOpen" :model-value="active" :options="sections" label="Platform section" icon="panel-left" @update:model-value="selectSection"/>
 <Teleport v-for="(menu,i) in menus" :key="i" :to="menu.target">
  <PlatformMenu v-model:open="menu.open.value" :items="menu.items" :label="menu.label"/>
 </Teleport>
 <TooltipRoot v-if="fileAction" open @update:open="open=>{if(!open)fileAction=undefined}">
  <TooltipTrigger as="span" :reference="fileAction"/>
  <TooltipPortal><TooltipContent class="pm-tip" :side-offset="6">{{fileAction.getAttribute('aria-label')}}</TooltipContent></TooltipPortal>
 </TooltipRoot>
 <PlatformFields/>
 <PlatformTabs/>
 <DockerSite v-if="docker"/>
 <PlatformDialogs/>
 <Teleport v-if="logTarget && log && files.length" :to="logTarget">
  <ComboboxRoot v-model:open="logOpen" :model-value="selected" :disabled="loading" open-on-click @update:model-value="v=>setValue(log!,String(v))">
   <ComboboxAnchor class="pm-files">
   <ComboboxInput aria-label="Search log files" placeholder="Find a log file" :display-value="v=>files.find(f=>f.value===v)?.text||''"/>
   <PlatformHint label="Choose log file"><ComboboxTrigger type="button" aria-label="Choose log file"><Icon name="chevron-down"/></ComboboxTrigger></PlatformHint>
   </ComboboxAnchor>
   <ComboboxPortal>
   <ComboboxContent position="popper" class="panel-popup pm-file-list" :collision-padding="8" :side-offset="4">
    <ComboboxViewport>
     <ComboboxItem v-for="file in files" :key="file.value" :value="file.value" :text-value="file.text">{{file.text}}</ComboboxItem>
     <ComboboxEmpty>No matching files</ComboboxEmpty>
    </ComboboxViewport>
   </ComboboxContent>
   </ComboboxPortal>
  </ComboboxRoot>
 </Teleport>
 </TooltipProvider>
</template>
