<script setup lang="ts">
import {ref,onMounted,onUnmounted,watch} from 'vue'
import {DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem,DropdownMenuSeparator,DialogClose} from 'reka-ui'
import ShellArt from './ShellArt.vue'
import PlatformHint from './PlatformHint.vue'
import {config} from './client'

const props=defineProps<{groups:{label:string,items:string[][]}[],current:string,folded?:boolean,drawer?:boolean}>()
const emit=defineEmits<{navigate:[],fold:[]}>()
const links=ref<HTMLElement>()
function revealCurrent(){
 const list=links.value
 const active=list?.querySelector('a[aria-current=page]')
 if(!list||!active||list.scrollHeight<=list.clientHeight)return
 const item=active.getBoundingClientRect(),area=list.getBoundingClientRect()
 if(item.top<area.top)list.scrollTop+=item.top-area.top
 else if(item.bottom>area.bottom)list.scrollTop+=item.bottom-area.bottom
}
const resize=new ResizeObserver(revealCurrent)
onMounted(()=>resize.observe(links.value!))
onUnmounted(()=>resize.disconnect())
watch(()=>[props.current,props.folded],revealCurrent,{flush:'post'})
const logout=ref<HTMLFormElement>()
const user=config.user||'Account'
const initials=user.trim().split(/\s+/).slice(0,2).map(s=>Array.from(s)[0]).join('').toUpperCase()
const account=[
 ['My profile','user','/profile#account'],['Security','shield','/profile#security'],
 ['Active sessions','monitor','/profile#active-sessions'],['Appearance','palette','/profile#appearance']
]
</script>

<template>
 <aside id="shell-nav" class="dc shell-nav" aria-label="Main navigation">
  <div class="shell-brand">
   <a v-if="!folded" href="/" :aria-label="config.logoName||config.name" :title="config.logoName||config.name">
    <svg width="26" height="28" viewBox="0 0 32 32" aria-hidden="true" fill="currentColor"><path fill-rule="evenodd" :d="config.logoPath"/></svg>
    <span>{{config.logoName||config.name}}</span>
   </a>
   <DialogClose v-if="drawer" class="plain" aria-label="Close navigation"><Icon name="x"/></DialogClose>
   <PlatformHint v-else :label="folded?'Expand sidebar':'Collapse sidebar'">
    <button class="plain" aria-label="Toggle sidebar" aria-controls="shell-nav" :aria-expanded="!folded" @click="emit('fold')"><Icon :name="folded?'panel-left-open':'panel-left-close'"/></button>
   </PlatformHint>
  </div>
  <PlatformHint v-if="config.host" :label="config.host">
   <a class="shell-host" href="/" :aria-label="config.host" @click="emit('navigate')"><Icon name="server"/><span v-if="!folded">{{config.host}}</span></a>
  </PlatformHint>
  <div ref="links" class="shell-links">
   <nav v-for="group in groups" :key="group.label" :aria-label="group.label">
    <p v-if="!folded">{{group.label}}</p>
    <template v-for="[label,icon,href] in group.items" :key="href">
     <PlatformHint v-if="folded" :label="label">
      <a :href="href" :aria-label="label" :aria-current="current===href?'page':undefined"><Icon :name="icon"/></a>
     </PlatformHint>
     <a v-else :href="href" :aria-current="current===href?'page':undefined" @click="emit('navigate')"><Icon :name="icon"/>{{label}}</a>
    </template>
   </nav>
  </div>
  <ShellArt v-if="!folded" :current="current"/>
  <div class="shell-account">
   <DropdownMenuRoot>
     <DropdownMenuTrigger class="shell-user" :title="folded?user:undefined" :aria-label="'Account menu for '+user" :aria-current="current==='/profile'?'page':undefined">
      <b class="shell-avatar">{{initials}}</b>
      <span v-if="!folded">{{user}}</span>
      <Icon v-if="!folded" name="chevrons-up-down"/>
     </DropdownMenuTrigger>
    <DropdownMenuPortal>
     <DropdownMenuContent class="panel-popup pl-menu shell-menu" :side="folded?'right':'top'" align="start" :side-offset="8" :collision-padding="10">
      <div class="shell-account-label"><span :title="user">{{user}}</span><small>{{config.role?.replaceAll('_',' ')}}</small></div>
      <DropdownMenuSeparator class="shell-rule"/>
      <DropdownMenuItem v-for="[name,icon,href] in account" :key="href" as-child>
       <a :href="href" @click="emit('navigate')"><Icon :name="icon"/>{{name}}</a>
      </DropdownMenuItem>
      <DropdownMenuSeparator class="shell-rule"/>
      <DropdownMenuItem class="shell-signout" @select="logout?.requestSubmit()"><Icon name="log-out"/>Sign out</DropdownMenuItem>
     </DropdownMenuContent>
    </DropdownMenuPortal>
   </DropdownMenuRoot>
   <form hidden ref="logout" action="/logout" method="post"><input type="hidden" name="_csrf" :value="config.token"></form>
  </div>
 </aside>
</template>
