<script setup lang="ts">
import {timeZone} from './timezone'
import {ref,shallowRef,watch,onMounted,onUnmounted} from 'vue'
import {request,accent,dark} from './client'
const props=defineProps<{id:string}>()
type Sample={CPU:number,Memory:number,At:string,Available:boolean}
const samples=shallowRef<Sample[]>()
const hours=ref(24),chart=ref<HTMLElement>(),message=ref('Loading measurements…')
let dispose:(()=>void)|undefined
const controller=new AbortController()
async function load(){
 message.value='Loading measurements…'
 try{
  const rows=await request<Sample[]>('/websites/'+props.id+'/docker?view=history',{signal:controller.signal})
  samples.value=rows.filter(row=>row.Available).reverse()
 }catch{message.value='Could not load history. Reopen this view to try again.'}
}
watch([hours,samples,dark,accent],()=>{
 if(!chart.value||!samples.value)return
 dispose?.()
 dispose=undefined
 chart.value.replaceChildren()
 const data=samples.value.filter(s=>Date.parse(s.At)>=Date.now()-hours.value*3600000)
 message.value=data.length?'Last sample '+new Date(data.at(-1)!.At).toLocaleString(undefined,{timeZone}):'No measurements in this period.'
 if(data.length)dispose=window.panel.historyChart(chart.value,data)
},{flush:'post'})
onMounted(load)
onUnmounted(()=>{controller.abort();dispose?.()})
</script>
<template>
 <div class="dk-range">
  <small role="status">{{message}}</small>
  <div role="group" aria-label="History range"><button v-for="h in [1,6,24]" :key="h" :aria-pressed="hours===h" @click="hours=h">{{h}}h</button></div>
 </div>
 <div ref="chart" class="dk-plots"/>
</template>
