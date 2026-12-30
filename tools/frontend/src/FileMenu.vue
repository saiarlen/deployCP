<script setup lang="ts">
import {shallowRef,onUnmounted,nextTick} from 'vue'
import {DropdownMenuRoot,DropdownMenuPortal,DropdownMenuContent,DropdownMenuItem} from 'reka-ui'

type Action={label:string,icon:string,run:()=>void,disabled?:boolean}
type Menu={anchor:HTMLElement,point?:DOMRect,items:Action[],title:string}
const menu=shallowRef<Menu>()
function close(){
  menu.value?.anchor.removeAttribute('aria-expanded')
  menu.value=undefined
}
function open(event:Event){
  event.preventDefault()
  const detail=(event as CustomEvent<Menu>).detail
  const toggle=!detail.point && menu.value?.anchor===detail.anchor
  close()
  if(toggle)return
  detail.anchor.setAttribute('aria-expanded','true')
  menu.value=detail
}
// The triggers live in the server-rendered toolbar and the dynamic file list.
// Let their click toggle the menu instead of dismissing it on pointerdown.
function outside(event:Event){
  if(event.target instanceof Node && menu.value?.anchor.contains(event.target))event.preventDefault()
}
function reference({point,anchor}:Menu){
  return point?{getBoundingClientRect:()=>point}:anchor
}
function select(item:Action){
  const origin=menu.value?.anchor
  close()
  nextTick(()=>{
    if(!origin?.isConnected)return
    origin.focus({preventScroll:true})
    item.run()
  })
}
function escape(){
  menu.value?.anchor.focus({preventScroll:true})
}
document.addEventListener('file-menu',open)
document.addEventListener('file-menu-close',close)
document.addEventListener('platform-section',close)
onUnmounted(()=>{
  document.removeEventListener('file-menu',open)
  document.removeEventListener('file-menu-close',close)
  document.removeEventListener('platform-section',close)
})
</script>
<template>
  <DropdownMenuRoot v-if="menu" :open="true" :modal="false" @update:open="v=>{if(!v)close()}">
    <DropdownMenuPortal>
      <DropdownMenuContent id="fm-context" class="panel-popup pl-menu fm-menu" :aria-label="menu.title"
        :reference="reference(menu)"
        :align="menu.point?'start':'end'" :side-offset="4" :collision-padding="8"
        @interact-outside="outside" @escape-key-down="escape" @close-auto-focus.prevent>
        <DropdownMenuItem v-for="(item,index) in menu.items" :key="index" :disabled="item.disabled"
          :class="{'pm-destructive':item.icon==='trash-2'}" @select="select(item)">
          <Icon :name="item.icon"/>{{item.label}}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenuPortal>
  </DropdownMenuRoot>
</template>
