<script setup lang="ts">
import {ref,shallowRef,onMounted,nextTick} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent,DialogRoot,DialogPortal,DialogOverlay,DialogContent,DialogTitle,DialogClose,TooltipProvider} from 'reka-ui'
import Appearance from './Appearance.vue'
import Branding from './Branding.vue'
import PlatformFields from './PlatformFields.vue'
import PlatformDialogs from './PlatformDialogs.vue'
import PlatformMenu from './PlatformMenu.vue'
import SettingsPlatforms from './SettingsPlatforms.vue'
import SettingsFilters from './SettingsFilters.vue'
import {settingsTab,tell} from './client'

const {data}=defineProps<{data:DOMStringMap}>()
const all=(selector:string)=>Array.from(document.querySelectorAll<HTMLElement>(selector))
const tabs=all('#st-fallback a').map(a=>({
 key:a.dataset.key!,label:a.textContent,icon:a.dataset.icon!,
 panel:document.getElementById('panel-'+a.dataset.key)!
}))
const current=ref(data.tab||'general')
const sections=['system','runtime-management','docker','installation'].flatMap((key,index)=>{
 const panel=document.querySelector<HTMLElement>('[data-service-pane="'+key+'"]')
 return panel?[{key,label:['System services','Runtimes','Docker','Installation'][index],panel}]:[]
})
const pane=ref('system')
// Keep every original form mounted, including its listeners and draft values.
const vPane={mounted(el:HTMLElement,{value}:{value:HTMLElement}){el.append(value)}}
function show(tab:string){
 current.value=tab
 for(const item of tabs)item.panel.classList.toggle('settings-panel-active',item.key===tab)
 window.dispatchEvent(new Event('dc-page'))
}
// Only these tabs are complete in every Settings response. Host snapshots
// and paginated activity still need a server request.
const localTabs=['general','security','users']
function navigate(key:string,anchor=''){
 if(key===current.value&&!anchor)return
 const url=new URL('/settings',location.origin)
 url.searchParams.set('tab',key)
 url.hash=anchor
 if(!localTabs.includes(key)){location.assign(url);return}
 dismiss()
 if(url.href!==location.href)history.pushState({},'',url)
 show(key)
}
// A search result for an already mounted panel should behave like its tab.
document.addEventListener('click',event=>{
 if(event.defaultPrevented||event.button||event.metaKey||event.ctrlKey||event.shiftKey||event.altKey)return
 const link=(event.target as Element).closest<HTMLAnchorElement>('a.shell-result')
 if(!link||link.pathname!=='/settings'||link.origin!==location.origin)return
 const url=new URL(link.href)
 const key=settingsTab(url)
 if(!localTabs.includes(key))return
 event.preventDefault()
 navigate(key,url.hash)
 nextTick(()=>{
   const target=document.getElementById(url.hash.slice(1))
   if(target)target.scrollIntoView({block:'start'})
   else window.scrollTo(0,0)
 })
})
function section(key:string){
 dismiss()
 pane.value=key
 const url=new URL(location.href)
 url.hash=key==='system'&&!url.searchParams.has('profile')?'':key
 history.pushState({},'',url)
}
function sync(){
 const url=new URL(location.href)
 const key=settingsTab(url)
 show(tabs.some(t=>t.key===key)?key:'general')
 const anchor=location.hash.slice(1)
 pane.value=sections.find(s=>s.key===anchor || s.panel.contains(document.getElementById(anchor)))?.key||
   (url.searchParams.has('profile')&&!anchor?'installation':'system')
}
window.addEventListener('popstate',()=>{dismiss();sync()})
window.addEventListener('hashchange',sync)
sync()

const menus=all('.service-actions-grid,.fw-row .fw-actions,.st-user-actions').flatMap(target=>{
 const items=Array.from(target.querySelectorAll<HTMLButtonElement>('form button,[data-status-change]'))
 if(!items.length)return []
 const row=target.closest('.service-item,.fw-row,.settings-user-card')!
 const name=row.querySelector('.service-item-name,strong,.settings-user-username')!.textContent
 return [{target,items,open:ref(false),label:'Actions for '+name}]
})

const editor=shallowRef<HTMLElement>(),title=ref('')
let trigger:HTMLElement
let home:Comment
const vEditor={
 mounted(el:HTMLElement,{value}:{value:HTMLElement}){
   home=document.createComment('editor')
   value.before(home)
   el.append(value)
   value.hidden=false
 },
 beforeUnmount(el:HTMLElement,{value}:{value:HTMLElement}){
   value.hidden=true
   home.replaceWith(value)
   value.querySelectorAll('form').forEach(f=>f.reset())
   value.querySelectorAll<HTMLInputElement>('[autocomplete=new-password]').forEach(field=>field.type='password')
   value.querySelectorAll('[data-reveal]').forEach(b=>b.setAttribute('aria-label','Show password'))
   value.querySelectorAll('.settings-field-error,.settings-platform-error').forEach(e=>e.textContent='')
   value.querySelectorAll('.pw-group-error,.pw-input-error').forEach(e=>{e.removeAttribute('aria-invalid');e.classList.remove('pw-group-error','pw-input-error')})
   value.querySelector('[data-role-select]')?.dispatchEvent(new Event('change',{bubbles:true}))
   trigger.setAttribute('aria-expanded','false')
 }
}
function close(){editor.value=undefined}
function dismiss(){
 close()
 menus.forEach(menu=>menu.open.value=false)
 // Shared fields and confirmations may be portalled outside the hidden tab.
 document.dispatchEvent(new Event('platform-section'))
}
async function copy(text:string){
 try{await navigator.clipboard.writeText(text);tell({kind:'success',title:'Copied to clipboard.'})}
 catch{tell({kind:'error',title:'Clipboard unavailable.',hint:'Select the text and copy it manually.'})}
}
document.addEventListener('click',event=>{
 const button=(event.target as Element).closest<HTMLButtonElement>('.st button')
 if(!button)return
 if(button.hasAttribute('data-status-change')){
   const edit=button.parentElement!.querySelector<HTMLButtonElement>('[data-edit]')!
   const field=document.getElementById(edit.dataset.edit!)!.querySelector<HTMLSelectElement>('[name=status]')!
   field.value=button.dataset.statusChange!
   field.dispatchEvent(new Event('change',{bubbles:true}))
   edit.click()
   title.value=button.textContent!+' · '+button.closest('.settings-user-card')!.querySelector('.settings-user-username')!.textContent
 }else if(button.matches('[data-edit],[data-fw-show]')){
   trigger=button
   const node=document.getElementById(button.dataset.edit||button.getAttribute('aria-controls')!)!
   title.value=button.getAttribute('aria-label')||node.querySelector('h3')?.textContent||button.textContent!.trim()
   trigger.setAttribute('aria-expanded','true')
   editor.value=node
 }else if(button.matches('[data-dismiss],[data-fw-cancel]'))close()
 else if(button.hasAttribute('data-copy-address'))copy(button.textContent!.trim())
 else if(button.hasAttribute('data-copy-event'))copy(button.nextElementSibling!.textContent!)
 else if(button.matches('[data-generate],[data-reveal],[data-copy-secret]')){
   const field=button.parentElement!.querySelector('input')!
   if(button.hasAttribute('data-copy-secret')){
     if(field.value)copy(field.value)
     else field.focus()
     return
   }
   if(button.hasAttribute('data-generate')){
     field.value=(window as any).generatePanelPassword()
     field.dispatchEvent(new Event('input',{bubbles:true}))
     field.type='text'
   }else field.type=field.type==='password'?'text':'password'
   button.parentElement!.querySelector('[data-reveal]')!.setAttribute('aria-label',field.type==='password'?'Show password':'Hide password')
 }
})
onMounted(async()=>{
 document.getElementById('st-fallback')?.remove()
 const domain=document.querySelector<HTMLElement>('[data-panel-tls]')
 if(domain && domain.dataset.panelTls===location.hostname && location.protocol==='https:')domain.append(' · Connected via HTTPS')
 menus.forEach(m=>m.items.forEach(b=>{if(b.form)b.form.hidden=true}))
 for(const el of all('[data-event]')){
   const text=el.textContent!.replace(/[._-]+/g,' ')
   el.textContent=text.charAt(0).toUpperCase()+text.slice(1)
 }
 const relative=new Intl.RelativeTimeFormat('en',{numeric:'auto'})
 function updateTimes(){
   for(const el of all('[data-stamp]')){
     const n=Number(el.dataset.stamp)-Date.now()/1000
     const seconds=Math.abs(n)
     const unit=seconds<60?'second':seconds<3600?'minute':seconds<86400?'hour':'day'
     el.textContent=relative.format(Math.round(n/({second:1,minute:60,hour:3600,day:86400}[unit])),unit)
   }
 }
 updateTimes()
 if(document.querySelector('[data-stamp]'))setInterval(updateTimes,60000)
 await nextTick()
 const anchor=document.getElementById(location.hash.slice(1))
 // Reka moves the service panels after the browser's initial fragment jump.
 if(anchor?.closest('.settings-panel-active')&&anchor.getClientRects().length)anchor.scrollIntoView()
})
</script>

<template>
 <TooltipProvider :delay-duration="400">
  <TabsRoot :model-value="current" activation-mode="manual" :unmount-on-hide="false" @update:model-value="key=>navigate(String(key))">
   <TabsList aria-label="Settings" class="settings-tabs">
    <TabsTrigger v-for="tab in tabs" :key="tab.key" :value="tab.key" class="settings-tab" :class="{'settings-tab-active':tab.key===current}" :data-tab="tab.key">
     <Icon :name="tab.icon"/>{{tab.label}}
    </TabsTrigger>
   </TabsList>
   <TabsContent v-for="tab in tabs" :key="tab.key" :value="tab.key" :hidden="tab.key!==current" force-mount><div v-pane="tab.panel"/></TabsContent>
  </TabsRoot>
  <Teleport to="#st-service-nav">
   <TabsRoot :model-value="pane" :unmount-on-hide="false" @update:model-value="key=>section(String(key))">
    <TabsList class="st-subnav" aria-label="Service sections">
     <TabsTrigger v-for="item in sections" :key="item.key" :value="item.key">{{item.label}}</TabsTrigger>
    </TabsList>
    <TabsContent v-for="item in sections" :key="item.key" :value="item.key" :hidden="pane!==item.key" force-mount><div v-pane="item.panel"/></TabsContent>
   </TabsRoot>
  </Teleport>
  <Teleport to="#dc-appearance"><Appearance panel/><Branding :data="data"/></Teleport>
  <PlatformFields settings/>
  <PlatformDialogs/>
  <SettingsFilters/>
  <Teleport v-for="(menu,i) in menus" :key="i" :to="menu.target">
   <PlatformMenu v-model:open="menu.open.value" :label="menu.label" :items="menu.items"/>
  </Teleport>
  <DialogRoot :open="!!editor" @update:open="v=>{if(!v)close()}">
   <DialogPortal :to="'#panel-'+current">
    <DialogOverlay class="pm-shade"/>
    <DialogContent class="pm-dialog st-dialog" :aria-describedby="undefined" @pointer-down-outside.prevent @close-auto-focus.prevent="trigger.focus()">
     <DialogClose class="pm-more" aria-label="Close"><Icon name="x"/></DialogClose>
     <DialogTitle>{{title}}</DialogTitle>
     <SettingsPlatforms v-if="editor?.querySelector('[data-options]')" :target="editor"/>
     <div v-if="editor" v-editor="editor"/>
    </DialogContent>
   </DialogPortal>
  </DialogRoot>
 </TooltipProvider>
</template>
