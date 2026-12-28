<script setup>
import { ref, computed, useId } from 'vue'
const props = defineProps({mini: Number, color: String})
const id = 'plot'+useId()
const periods = ['1h','6h','24h','7d']
const range = ref(2)
const hover = ref(null)
const rates = [[1.2,0.48],[6.1,2.3],[24.8,9.6],[166.4,66.9]]
const times = [
  ['11:00','11:10','11:20','11:30','11:40','11:50','12:00'],
  ['06:00','07:00','08:00','09:00','10:00','11:00','12:00'],
  ['12:00','16:00','20:00','00:00','04:00','08:00','12:00'],
  ['Mon','Tue','Wed','Thu','Fri','Sat','Sun']
]
// Fixed sample series make each range comparable across themes.
function values(series) {
  let seed = (series+1)*15239 + range.value*254
  function rand(){seed=seed*16807%2147483647;return seed/2147483647}
  const peaks = [
    [28,34,25,46,37,41,65,48,39,35,21,29,39,27,31,52,42,77,40,47,69,53,46,57,37],
    [12,16,9,19,21,14,31,17,22,16,11,12,15,18,10,19,15,38,20,21,29,16,25,18,21],
    [14,12,27,25,17,50,22,29,42,38,24,18,31,26,65,38,26,44,24,19,53,43,30,51,39],
    [28,31,35,33,38,37,45,49,42,49,47,51,46,45,55,51,52,56,61,51,47,57,57,58,63],
    [17,19,19,26,26,26,26,30,32,32,32,32,32,36,36,39,39,39,39,44,44,51,51,51,51]
  ][series]
  const points = series<2 ? 144 : 48
  return Array.from({length:points+1},(_,i)=>{
    const k=i/points*24, x=Math.floor(k), w=k-x
    const base=peaks[x]*(1-w)+(peaks[x+1]??0)*w
    const jitter=(rand()-.43)*[17,9,18,8,1][series]
    return Math.min(95, Math.max(5,base+jitter))
  })
}
const plots = computed(()=>(props.mini == null ? [0,1] : [props.mini+2]).map((series,i)=>{
  const data=values(series)
  const path=data.map((v,n)=>(n?'L':'M')+(n*1000/(data.length-1)).toFixed(2)+' '+(100-v).toFixed(2)).join(' ')
  return {path,data,ink:props.color || (i?'var(--purple)':'var(--mint)')}
}))
function inspect(e){
  const box=e.currentTarget.getBoundingClientRect()
  hover.value=Math.max(0,Math.min(144,Math.round(144*(e.clientX-box.left)/box.width)))
}
const time = computed(()=>{
  const minute=(720-[60,360,1440,10080][range.value]*(1-hover.value/144)+10080)
  const stamp = new Date(Math.round(minute)*60000).toISOString().slice(11,16)
  return range.value===3 ? times[3][Math.min(6, Math.floor(hover.value/21))]+' '+stamp : stamp
})
</script>
<template>
  <div :class="mini == null ? 'card traffic' : 'mini'">
    <template v-if="mini == null">
      <div class="between">
        <h2>Network traffic</h2>
        <div class="segment"><button v-for="(p,i) in periods" :key="p" @click="range=i" :aria-pressed="range===i">{{p}}</button></div>
      </div>
      <div class="legend row"><span v-for="(item,i) in ['Inbound','Outbound']" :key="item" class="row"><i class="dot" :style="{background: plots[i].ink}"></i>{{item}} <b>{{rates[range][i]}} GB</b></span></div>
    </template>
    <div class="chartarea" @pointermove="mini == null && inspect($event)" @pointerleave="hover=null">
      <template v-if="mini==null">
        <div v-for="n in 5" :key="n" class="gridline" :style="{top:(n-1)*25+'%'}"><span>{{(5-n)*2}}{{n===1?' Mbps':''}}</span></div>
        <div class="between ticks"><span v-for="(t,n) in times[range]" :key="n">{{t}}</span></div>
      </template>
      <svg viewBox="0 0 1000 100" preserveAspectRatio="none" aria-hidden="true">
        <g v-for="({path,ink},i) in plots" :key="i" :style="{color:ink}">
          <defs><linearGradient :id="id+i" x1="0" x2="0" y1="0" y2="1">
            <stop stop-color="currentColor" :stop-opacity="mini==null?.24:.3"/><stop offset="1" stop-color="currentColor" stop-opacity=".01"/>
          </linearGradient></defs>
          <path :d="path+' L1000 100 L0 100 Z'" :fill="'url(#'+id+i+')'"/>
          <path :d="path" fill="none" stroke="currentColor" vector-effect="non-scaling-stroke" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
        </g>
      </svg>
      <div v-if="hover!=null" class="guide" :style="{left:hover/144*100+'%'}">
        <i v-for="p in plots" :key="p.ink" class="dot" :style="{background:p.ink,top:100-p.data[hover]+'%'}"></i>
        <div class="tooltip" :class="{flip:hover>72}">{{time}}<div v-for="(p,i) in plots" :key="i"><i class="dot" :style="{background:p.ink}"></i> {{i?'Out':'In'}} {{(p.data[hover]*.08).toFixed(2)}} Mbps</div></div>
      </div>
    </div>
  </div>
</template>
