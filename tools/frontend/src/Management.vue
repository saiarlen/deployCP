<script setup lang="ts">
import {ref,onMounted,shallowRef} from 'vue'
import DockerSite from './DockerSite.vue'
import PlatformTabs from './PlatformTabs.vue'
import PlatformFields from './PlatformFields.vue'
import PlatformDialogs from './PlatformDialogs.vue'
import FileMenu from './FileMenu.vue'
import PlatformMenu from './PlatformMenu.vue'
import PlatformHint from './PlatformHint.vue'
import {RadioGroupRoot,RadioGroupItem,CollapsibleRoot,CollapsibleTrigger,CollapsibleContent,SwitchRoot,SwitchThumb,TooltipProvider,TooltipRoot,TooltipTrigger,TooltipPortal,TooltipContent,ComboboxRoot,ComboboxInput,ComboboxAnchor,ComboboxPortal,ComboboxContent,ComboboxViewport,ComboboxItem,ComboboxEmpty,ComboboxTrigger} from 'reka-ui'

// The original forms own validation, permissions, and posted values.
// Keep the switch at the last verified server state until the POST redirects.
const boot=document.querySelector<HTMLElement>('[data-rt-switch]')
const bootForm=boot?.nextElementSibling as HTMLFormElement|null
const docker=!!document.querySelector('[data-docker=site]')
const logOpen=ref(false)
function placeholder(el:HTMLElement){
 const target=document.createElement('div')
 el.before(target)
 return target
}
// Reuse the rendered examples and read-only configuration, including copy handlers.
const folds=Array.from(document.querySelectorAll<HTMLDetailsElement>('[data-nginx-fold],[data-op-fold]')).map(el=>({
 el,target:placeholder(el),title:el.querySelector('summary')!.textContent,body:el.lastElementChild!,open:ref(el.open)
}))
const vFold={mounted:(el:HTMLElement,{value}:{value:Element})=>el.append(value)}
// Keep scope validation and submission on the original form inside the dialog.
const radios=document.getElementById('restore-radios')
const scopeTarget=radios&&placeholder(radios)
const scopes=Array.from(radios?.querySelectorAll<HTMLInputElement>('input')||[])
const restoreScope=ref('files')
radios?.addEventListener('change',()=>{restoreScope.value=scopes.find(field=>field.checked)?.value||'files'})
function chooseScope(value:unknown){
 const field=scopes.find(input=>input.value===value)
 if(field&&!field.disabled&&!field.checked)field.click()
}
const menus=Array.from(document.querySelectorAll<HTMLElement>('[data-pm-menu]')).map(el=>({
 el,target:placeholder(el),label:el.dataset.pmMenu!,text:el.dataset.menuText,open:ref(false),
 items:Array.from(el.querySelectorAll<HTMLAnchorElement|HTMLButtonElement>('button,a'))
}))
// Portal content lives outside the panel that gets hidden on hash navigation.
document.addEventListener('platform-section',()=>{
 logOpen.value=false
 for(const menu of menus)menu.open.value=false
})
function setValue(el:HTMLSelectElement,value:string){
 if(el.disabled||!value)return
 el.value=value
 el.dispatchEvent(new Event('input',{bubbles:true}))
 el.dispatchEvent(new Event('change',{bubbles:true}))
}

// Share one tooltip between platform shortcuts and File Manager controls.
const hintButton=shallowRef<HTMLButtonElement>()
const manager=document.querySelector('#fm')
for(const area of document.querySelectorAll<HTMLElement>(".pm-general, .pm-runtime, #fm")){
 let timer:number
 function clear(){clearTimeout(timer);hintButton.value=undefined}
 function show(event:Event){
   const button=(event.target as Element).closest<HTMLButtonElement>('button[aria-label]')
   if(!button||button.disabled||button===hintButton.value)return
   clear()
   timer=window.setTimeout(()=>{if(button.isConnected)hintButton.value=button},event.type==='focusin'?0:450)
 }
 for(const type of ['pointerover','focusin'])area.addEventListener(type,show)
 for(const type of ['pointerout','focusout','click','keydown'])area.addEventListener(type,clear)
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
 if(radios)radios.hidden=true
 for(const {el} of [...menus,...folds])el.hidden=true
 document.querySelector('.pm-nav')!.classList.add('enhanced')
})
</script>
<template>
 <TooltipProvider :delay-duration="400" :disable-hoverable-content="true">
 <Teleport v-for="(fold,i) in folds" :key="i" :to="fold.target">
   <CollapsibleRoot v-model:open="fold.open.value" class="cfg-fold">
     <CollapsibleTrigger class="cfg-trigger">{{fold.title}}<Icon name="chevron-down"/></CollapsibleTrigger>
     <CollapsibleContent force-mount><div v-fold="fold.body" :hidden="!fold.open.value"/></CollapsibleContent>
   </CollapsibleRoot>
 </Teleport>
 <Teleport v-for="(menu,i) in menus" :key="i" :to="menu.target">
  <PlatformMenu v-model:open="menu.open.value" :items="menu.items" :label="menu.label" :text="menu.text"/>
 </Teleport>
 <TooltipRoot v-if="hintButton" open @update:open="open=>{if(!open)hintButton=undefined}">
  <TooltipTrigger as="span" :reference="hintButton"/>
  <TooltipPortal><TooltipContent class="pm-tip" :side-offset="6">{{hintButton.getAttribute('aria-label')}}</TooltipContent></TooltipPortal>
 </TooltipRoot>
 <Teleport v-if="boot && bootForm" :to="boot">
  <SwitchRoot type="button" class="pm-switch" aria-label="Start automatically on boot" :model-value="boot.dataset.rtSwitch==='Enabled'" @update:model-value="bootForm.requestSubmit()">
   <SwitchThumb/>
  </SwitchRoot>
 </Teleport>
 <Teleport v-if="scopeTarget" :to="scopeTarget">
  <RadioGroupRoot class="op-scopes" aria-label="Restore contents" :model-value="restoreScope" @update:model-value="chooseScope">
   <RadioGroupItem v-for="field in scopes" :key="field.value" :value="field.value">{{field.labels?.[0]?.textContent}}</RadioGroupItem>
  </RadioGroupRoot>
 </Teleport>
 <PlatformFields/>
 <PlatformTabs/>
 <DockerSite v-if="docker"/>
 <PlatformDialogs/>
 <FileMenu v-if="manager"/>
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
