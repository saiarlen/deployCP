<script setup lang="ts">
import {TooltipRoot,TooltipTrigger,TooltipPortal,TooltipContent} from 'reka-ui'
defineProps<{label:string}>()
</script>
<template>
 <TooltipRoot>
  <TooltipTrigger as-child><slot/></TooltipTrigger>
  <TooltipPortal>
   <TooltipContent class="pm-tip" :side-offset="6" :collision-padding="8">{{label}}</TooltipContent>
  </TooltipPortal>
 </TooltipRoot>
</template>
