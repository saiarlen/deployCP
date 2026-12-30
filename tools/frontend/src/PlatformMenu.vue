<script setup lang="ts">
import PlatformHint from './PlatformHint.vue'
import {DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem} from 'reka-ui'
defineProps<{label:string,text?:string,items:(HTMLAnchorElement|HTMLButtonElement)[]}>()
const open=defineModel<boolean>('open')
</script>
<template>
 <DropdownMenuRoot v-model:open="open">
  <PlatformHint :label="label"><DropdownMenuTrigger type="button" :class="text?'btn btn-primary':'pm-more'" :aria-label="label"><template v-if="text">{{text}}<Icon name="chevron-down"/></template><Icon v-else name="ellipsis"/></DropdownMenuTrigger></PlatformHint>
  <DropdownMenuPortal>
   <DropdownMenuContent class="panel-popup pl-menu" align="end" :side-offset="5" :collision-padding="8">
    <DropdownMenuItem v-for="(item,index) in items" :key="index" :disabled="'disabled' in item && item.disabled" :class="{'pm-destructive':item.classList.contains('btn-danger')}" @select="item.click()">
     {{ item.getAttribute('aria-label')||item.title||item.textContent }}
    </DropdownMenuItem>
   </DropdownMenuContent>
  </DropdownMenuPortal>
 </DropdownMenuRoot>
</template>
