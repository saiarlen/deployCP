<script setup lang="ts">
// Enhance the existing fields in place. Only the server-rendered fields are named.
import {onMounted,ref,shallowRef} from 'vue'
import {ComboboxRoot,ComboboxAnchor,ComboboxInput,ComboboxTrigger,ComboboxPortal,ComboboxContent,ComboboxViewport,ComboboxItem,ComboboxEmpty,SelectRoot,SelectTrigger,SelectPortal,SelectContent,SelectViewport,SelectItem,SelectItemText,SelectItemIndicator,SwitchRoot,SwitchThumb} from 'reka-ui'

const {settings}=defineProps<{settings?:boolean}>()
const selector='select:not(#log-file),input.peer[type=checkbox],#log-live,#log-autoscroll,[data-follow],[name=Recover],[data-forwarding] input[name=enabled]'
const fields=settings?'.settings-panel select,#panel-security input[type=checkbox]':'.manage-panel :is('+selector+')'
const controls=Array.from(document.querySelectorAll<HTMLSelectElement|HTMLInputElement>(fields)).map(field=>{
 const target=document.createElement('span')
 target.className='pm-field'
 const isSelect=field instanceof HTMLSelectElement,open=ref(false)
 const wrapper=field.labels?.[0]
 // Setup assigns the name only to the active runtime's version field.
 const label=field.getAttribute('aria-label')||({php_version:'PHP-FPM version',runtime_version:'Runtime version'} as Record<string,string>)[field.name||field.dataset.fieldName||'']||
   Array.from(wrapper?.childNodes||[]).find(n=>n.nodeType===3&&n.textContent?.trim())?.textContent?.trim()||
   wrapper?.querySelector('span')?.textContent?.trim()||wrapper?.nextElementSibling?.textContent?.trim()||field.name||field.id
 field.before(target)
 const state=shallowRef({disabled:false,checked:false,value:'',text:'',options:[] as HTMLOptionElement[]})
 function sync(){
   target.hidden=field.hidden
   if(field.hidden||field.matches(':disabled'))open.value=false
   const options=field instanceof HTMLSelectElement?Array.from(field.options):[]
   const index=field instanceof HTMLSelectElement?field.selectedIndex:-1
   state.value={disabled:field.matches(':disabled'),checked:field instanceof HTMLInputElement&&field.checked,
     value:index<0?'':String(index),text:options[index]?.text||label,options}
 }
 function change(value:string|boolean){
   if(field.matches(':disabled'))return
   if(field instanceof HTMLSelectElement){
     const option=state.value.options[Number(value)]
     if(!option||option.hidden||option.disabled||field.options[Number(value)]!==option)return
     field.selectedIndex=option.index
   }else field.checked=!!value
   field.dispatchEvent(new Event('input',{bubbles:true}))
   field.dispatchEvent(new Event('change',{bubbles:true}))
   sync()
 }
 field.addEventListener('change',sync)
 field.addEventListener('platform-field',sync)
 field.form?.addEventListener('reset',()=>queueMicrotask(sync))
 field.addEventListener('invalid',event=>{
   event.preventDefault()
   const trigger=target.querySelector<HTMLElement>('[role=combobox],button')
   trigger?.focus()
   window.panel.tell({kind:'error',title:label, hint:field.validationMessage})
 })
 new MutationObserver(sync).observe(field,{childList:true,attributes:true,subtree:true,attributeFilter:['disabled','required','hidden','selected']})
 sync()
 return {field,target,label,state,isSelect,sync,change,open}
})
document.addEventListener('platform-section',()=>controls.forEach(item=>item.open.value=false))
document.addEventListener('platform-fields',()=>controls.forEach(item=>item.sync()))
onMounted(()=>controls.forEach(({field})=>field.classList.add('pm-native')))
</script>
<template>
 <Teleport v-for="({target,state,field,label,isSelect,change,open},i) in controls" :key="i" :to="target">
  <ComboboxRoot v-if="isSelect && (field.hasAttribute('data-searchable') || ((field.name==='runtime_version'||field.name==='php_version'||field.name==='Directory'||field.hasAttribute('data-log')) && state.value.options.length>8))"
    v-model:open="open.value" :model-value="state.value.value" :disabled="state.value.disabled" open-on-click @update:model-value="v=>{if(typeof v==='string'&&v)change(v)}">
   <ComboboxAnchor class="pm-files">
    <!-- Keep Enter inside the picker even when no result is highlighted. -->
    <ComboboxInput :aria-label="label" :aria-required="field.required" :aria-describedby="field.getAttribute('aria-describedby')||undefined"
      :display-value="v=>state.value.options[Number(v)]?.text||''" autocomplete="off" @keydown.enter="(e:KeyboardEvent)=>{if(!e.isComposing)e.preventDefault()}"/>
    <ComboboxTrigger type="button" :aria-label="'Choose '+label"><Icon name="chevron-down"/></ComboboxTrigger>
   </ComboboxAnchor>
   <ComboboxPortal>
    <ComboboxContent position="popper" class="panel-popup pm-file-list" :collision-padding="8">
     <ComboboxViewport>
      <template v-for="(option,k) in state.value.options" :key="k">
       <ComboboxItem v-if="!option.hidden" :value="String(k)" :disabled="option.disabled" :text-value="option.text">{{option.text}}</ComboboxItem>
      </template>
      <ComboboxEmpty>No matching options</ComboboxEmpty>
     </ComboboxViewport>
    </ComboboxContent>
   </ComboboxPortal>
  </ComboboxRoot>
  <SelectRoot v-else-if="isSelect" v-model:open="open.value" :model-value="state.value.value" :disabled="state.value.disabled" :required="field.required" @update:model-value="v=>change(String(v))">
   <SelectTrigger class="panel-select" :aria-label="label" :aria-describedby="field.getAttribute('aria-describedby')||undefined">
    <span>{{state.value.text}}</span><Icon name="chevron-down"/>
   </SelectTrigger>
   <SelectPortal>
    <SelectContent class="panel-popup panel-options pm-options" position="popper" :aria-label="label" :side-offset="4" :collision-padding="8">
     <SelectViewport>
      <SelectItem v-for="(option,k) in state.value.options" :key="k" :value="String(k)" v-show="!option.hidden" :disabled="option.disabled || !!option.hidden" :text-value="option.text">
       <SelectItemText>{{option.text}}</SelectItemText><SelectItemIndicator><Icon name="check"/></SelectItemIndicator>
      </SelectItem>
     </SelectViewport>
    </SelectContent>
   </SelectPortal>
  </SelectRoot>
  <SwitchRoot v-else class="pm-switch" :aria-label="label" :disabled="state.value.disabled" :model-value="state.value.checked" @update:model-value="change">
   <SwitchThumb/>
  </SwitchRoot>
 </Teleport>
</template>
