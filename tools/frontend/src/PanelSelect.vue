<script setup lang="ts">
import {SelectRoot,SelectTrigger,SelectPortal,SelectContent,SelectViewport,SelectItem,SelectItemText,SelectItemIndicator} from 'reka-ui'

const model=defineModel<string>({required:true})
const open=defineModel<boolean>('open')
defineProps<{label:string,options:Record<string,string>,icon?:string,id?:string,required?:boolean}>()
</script>

<template>
 <SelectRoot v-model:open="open" :required="required" :model-value="model||'all'" @update:model-value="value=>model=value==='all'?'':String(value)">
  <SelectTrigger :id="id" class="panel-select" :aria-label="label">
   <Icon v-if="icon" :name="icon"/><span>{{model?options[model]:label}}</span><Icon name="chevron-down"/>
  </SelectTrigger>
  <SelectPortal>
   <SelectContent class="panel-popup panel-options" position="popper" :side-offset="5" :collision-padding="8" :aria-label="label">
    <SelectViewport>
     <SelectItem v-for="(text,key) in options" :key="key" :value="key||'all'" :text-value="text">
      <SelectItemText>{{text}}</SelectItemText>
      <SelectItemIndicator><Icon name="check"/></SelectItemIndicator>
     </SelectItem>
    </SelectViewport>
   </SelectContent>
  </SelectPortal>
 </SelectRoot>
</template>
