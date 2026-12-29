<script setup lang="ts">
import {ref,computed} from 'vue'
import {ComboboxRoot,ComboboxAnchor,ComboboxInput,ComboboxTrigger,ComboboxContent,ComboboxPortal,ComboboxViewport,ComboboxItem,ComboboxItemIndicator} from 'reka-ui'

// Only the open user editor needs an option list. The named checkboxes
// still control FormData and are disabled for users without a platform scope.
const {target}=defineProps<{target:HTMLElement}>()
const boxes=Array.from(target.querySelectorAll<HTMLInputElement>('[data-msd-check]'))
const selected=ref(boxes.filter(b=>b.checked).map(b=>b.value))
const search=ref('')
const matches=computed(()=>boxes.filter(b=>b.dataset.label!.toLowerCase().includes(search.value.trim().toLowerCase())))
function choose(values:string[]|string){
 if(!Array.isArray(values))return
 selected.value=values
 for(const box of boxes)box.checked=values.includes(box.value)
 boxes[0]?.dispatchEvent(new Event('change',{bubbles:true}))
}
</script>
<template>
 <Teleport :to="target.querySelector('[data-options]')!">
  <ComboboxRoot multiple open-on-click ignore-filter :reset-model-value-on-clear="false" :model-value="selected" @update:model-value="choose" @update:open="open=>{if(!open)search=''}">
   <ComboboxAnchor class="pm-files">
    <ComboboxInput v-model="search" aria-label="Allowed platforms" aria-required="true" placeholder="Search platforms" autocomplete="off" @keydown.enter.prevent/>
    <ComboboxTrigger type="button" aria-label="Choose platforms"><Icon name="chevron-down"/></ComboboxTrigger>
   </ComboboxAnchor>
   <ComboboxPortal>
    <ComboboxContent position="popper" class="panel-popup pm-file-list st-platforms" :collision-padding="8" :side-offset="4">
     <ComboboxViewport>
      <ComboboxItem v-for="box in matches" :key="box.value" :value="box.value" :text-value="box.dataset.label">
       {{box.dataset.label}}<ComboboxItemIndicator><Icon name="check"/></ComboboxItemIndicator>
      </ComboboxItem>
      <p v-if="!matches.length" class="p-3 text-sm">{{boxes.length?'No matching platforms':'No platforms available'}}</p>
     </ComboboxViewport>
    </ComboboxContent>
   </ComboboxPortal>
  </ComboboxRoot>
  <span class="text-xs opacity-70" role="status">{{selected.length}} selected</span>
 </Teleport>
</template>
