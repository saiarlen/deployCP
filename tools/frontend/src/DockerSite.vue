<script setup lang="ts">
import {shallowRef,ref} from 'vue'
import DockerRows from './DockerRows.vue'
import DockerCharts from './DockerCharts.vue'
const site=document.querySelector<HTMLElement>('[data-docker=site]')!
const rows=site.querySelector('[data-rows]')!,history=site.querySelector('[data-history]')!
const snapshot=shallowRef((site as any).snapshot)
const open=ref(history.parentElement!.hasAttribute('open')),busy=ref(false)
history.parentElement!.addEventListener('toggle',()=>open.value=history.parentElement!.hasAttribute('open'))
site.addEventListener('docker-status',()=>snapshot.value=(site as any).snapshot)
site.addEventListener('docker-busy',()=>busy.value=site.hasAttribute('aria-busy'))
function action(name:string,service:string){
 site.dispatchEvent(new CustomEvent('docker-action',{detail:{action:name.toLowerCase(),service}}))
}
</script>
<template>
 <Teleport :to="rows"><DockerRows v-if="snapshot" :site="site" :snapshot="snapshot" :busy="busy" @action="action"/></Teleport>
 <Teleport :to="history"><DockerCharts v-if="open" :id="site.dataset.id!"/></Teleport>
</template>
