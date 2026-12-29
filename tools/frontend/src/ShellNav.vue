<script setup lang="ts">
import {ref} from 'vue'
import {DropdownMenuRoot,DropdownMenuTrigger,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem,DropdownMenuSeparator,DialogClose} from 'reka-ui'
import PlatformHint from './PlatformHint.vue'
import {config} from './client'

defineProps<{groups:{label:string,items:string[][]}[],current:string,folded?:boolean,drawer?:boolean}>()
const emit=defineEmits<{navigate:[]}>()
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
   <a href="/" :aria-label="config.name">
    <svg width="26" height="28" viewBox="0 0 30 32" aria-hidden="true" fill="currentColor"><path d="M14 1h13L15 15H2z"/><path d="M13 12h15L8 32l5-14H1l2-3h8z"/></svg>
    <span v-if="!folded">{{config.name}}</span>
   </a>
   <DialogClose v-if="drawer" class="plain" aria-label="Close navigation"><Icon name="x"/></DialogClose>
  </div>
  <div class="shell-links">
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
  <div class="shell-account">
   <DropdownMenuRoot>
     <DropdownMenuTrigger class="shell-user" :title="folded?user:undefined" :aria-label="'Account menu for '+user" :aria-current="current==='/profile'?'page':undefined">
      <b class="shell-avatar">{{initials}}</b>
      <span v-if="!folded">{{user}}<small>{{config.role?.replace('_',' ')}}</small></span>
      <Icon v-if="!folded" name="chevrons-up-down"/>
     </DropdownMenuTrigger>
    <DropdownMenuPortal>
     <DropdownMenuContent class="panel-popup pl-menu shell-menu" :side="folded?'right':'top'" align="start" :side-offset="8" :collision-padding="10">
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
