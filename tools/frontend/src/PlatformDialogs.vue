<script setup lang="ts">
import {ref,shallowRef,nextTick} from 'vue'
import {DialogRoot,DialogPortal,DialogOverlay,DialogContent,DialogTitle,AlertDialogRoot,AlertDialogPortal,AlertDialogOverlay,AlertDialogContent,AlertDialogTitle,AlertDialogDescription,AlertDialogCancel} from 'reka-ui'

const source=shallowRef<HTMLElement>()
const title=ref(''),typed=ref(''),entry=ref<HTMLInputElement>()
const alert=shallowRef<{origin:Element|null,message:string,title?:string,expected?:string,cta?:string,label?:string,hint?:string,resolve:(ok:boolean)=>void}>()
let opener:HTMLElement|null=null
function restoreFocus(origin:Element|null){
 if(!(origin instanceof HTMLElement) || !origin.isConnected)return
 // A Back/Forward navigation may have hidden the trigger's entire section.
 if(origin.closest('.manage-panel:not(.manage-panel-active)')){
   const tab=document.querySelector<HTMLElement>('.manage-tab-active')
   tab?.focus({preventScroll:true})
 }else if(origin.closest('[data-pane]')&&!origin.getClientRects().length){
   // Back can select a different subtab inside the same platform section.
   origin.closest('.manage-panel')?.querySelector<HTMLElement>('.pm-subnav [aria-selected=true]')?.focus({preventScroll:true})
 }else origin.focus({preventScroll:true})
}
function focusBack(){
 restoreFocus(opener)
 opener=null
}
// Move the original form for the lifetime of the dialog, retaining all listeners and values.
let anchor:Comment
const vBody={
 mounted(el:HTMLElement,{value}:{value:HTMLElement}){
   if(value instanceof HTMLDialogElement)el.append(...value.childNodes)
   else {
     anchor=document.createComment('file dialog')
     value.before(anchor)
     el.append(value)
   }
 },
 beforeUnmount(el:HTMLElement,{value}:{value:HTMLElement}){
   if(!(value instanceof HTMLDialogElement)){anchor.replaceWith(value);return}
   value.append(...el.childNodes)
   value.dispatchEvent(new Event('close'))
 }
}
document.addEventListener('platform-dialog',event=>{
 event.preventDefault()
 if(alert.value||source.value)return
 const dialog=(event as CustomEvent<HTMLElement>).detail
 const trigger=document.activeElement?.closest('[role=menu]')?.getAttribute('aria-labelledby')
 opener=trigger?document.getElementById(trigger):document.activeElement as HTMLElement
 title.value=dialog.getAttribute('aria-label')||dialog.querySelector('h3')?.textContent||'Platform settings'
 source.value=dialog
})
function close(){
 const node=source.value
 if(node && !(node instanceof HTMLDialogElement)){
   node.querySelector<HTMLButtonElement>('.fm-modal-close,#fm-editor-close')?.click()
   return
 }
 source.value=undefined
}
document.addEventListener('platform-dialog-close',event=>{
 if((event as CustomEvent).detail===source.value)source.value=undefined
})
function answer(ok=false){
 const request=alert.value
 if(!request||(ok&&typed.value!==(request.expected||'')))return
 alert.value=undefined
 typed.value=''
 nextTick(()=>{
   if(!ok)restoreFocus(request.origin)
   request.resolve(ok)
 })
}
window.panel.ask=(message,options={})=>new Promise<boolean>(resolve=>{
 if(alert.value)return resolve(false)
 // A menu item is removed when selected. Focus its persistent trigger on cancel.
 const focused=document.activeElement
 const trigger=focused?.closest('[role=menu]')?.getAttribute('aria-labelledby')
 alert.value={origin:trigger?document.getElementById(trigger):focused,message,...options,resolve}
})
document.addEventListener('platform-section',()=>{
 // Back can open a discard prompt. Never answer it or a pending overwrite
 // prompt as a side effect of switching sections.
 if(source.value?.id==='fm-editor-overlay'){
   if(!alert.value && !document.getElementById('fm')?.getClientRects().length)close()
   return
 }
 if(source.value?.id==='fm-upload-modal' && alert.value)return
 close()
 answer()
})
</script>
<template>
 <DialogRoot :open="!!source" @update:open="v=>{if(!v)close()}">
  <DialogPortal>
   <DialogOverlay class="pm-shade"/>
   <DialogContent class="pm-dialog" :class="{'pm-form-dialog':source?.classList.contains('pm-form-dialog'),'fm-editor-dialog':source?.id==='fm-editor-overlay'}" :aria-describedby="undefined"
     @close-auto-focus.prevent="focusBack" @pointer-down-outside.prevent>
    <DialogTitle class="sr-only">{{title}}</DialogTitle>
    <div v-if="source" v-body="source" @click="e=>{if((e.target as Element).closest('[data-close-dialog]'))close()}"/>
   </DialogContent>
  </DialogPortal>
 </DialogRoot>
 <AlertDialogRoot :open="!!alert" @update:open="v=>{if(!v)answer()}">
  <AlertDialogPortal>
   <AlertDialogOverlay class="pm-shade pm-alert-shade"/>
   <AlertDialogContent v-if="alert" class="pm-dialog pm-alert" @open-auto-focus="e=>{if(entry){e.preventDefault();entry.focus()}}">
    <AlertDialogTitle><span id="confirm-modal-title">{{alert.title||'Confirm action'}}</span></AlertDialogTitle>
    <AlertDialogDescription><span id="confirm-modal-message">{{alert.message}}</span></AlertDialogDescription>
    <template v-if="alert.expected">
     <label for="confirm-modal-input">{{alert.label||'Type '+alert.expected+' to confirm'}}</label>
     <input class="field" id="confirm-modal-input" ref="entry" v-model="typed" autocomplete="off" spellcheck="false">
     <p>{{alert.hint||'Confirmation is case-sensitive.'}}</p>
    </template>
    <div class="confirm-modal-actions">
     <AlertDialogCancel class="btn" data-confirm-cancel>Cancel</AlertDialogCancel>
     <button type="button" class="btn btn-danger" id="confirm-modal-submit" :disabled="typed!==(alert.expected||'')" @click="answer(true)">{{alert.cta||'Continue'}}</button>
    </div>
   </AlertDialogContent>
  </AlertDialogPortal>
 </AlertDialogRoot>
</template>
