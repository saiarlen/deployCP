<script setup lang="ts">
import {ref,nextTick,onMounted,onUnmounted} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent,CollapsibleRoot,CollapsibleTrigger,CollapsibleContent,TooltipProvider} from 'reka-ui'
import Appearance from './Appearance.vue'
import PlatformDialogs from './PlatformDialogs.vue'
import PlatformHint from './PlatformHint.vue'
import {tell} from './client'

const {data}=defineProps<{data:DOMStringMap}>()
const tabs=[
 {id:'account',text:'Account',icon:'user'},
 {id:'security',text:'Security',icon:'shield'},
 {id:'active-sessions',text:'Sessions',icon:'monitor'},
 {id:'appearance',text:'Appearance',icon:'palette'}
]
const root=document.querySelector<HTMLElement>('.pf')!
const find=<T extends HTMLElement=HTMLElement>(selector:string)=>root.querySelector<T>(selector)!
const panels=Object.fromEntries(['account','security','active-sessions','two-factor'].map(id=>[id,find('#'+id)]))
const account=find<HTMLFormElement>('#profile-details-form')
const password=find<HTMLFormElement>('#profile-password-form')
const factor=find<HTMLFormElement>('#pf-factor')
const field=(form:HTMLFormElement,name:string)=>form.elements.namedItem(name) as HTMLInputElement
const name=find('#pf-name').textContent!.trim()
find('.pf-avatar').textContent=name.split(/\s+/).slice(0,2).map(word=>Array.from(word)[0]).join('').toUpperCase()
const devices=Array.from(root.querySelectorAll<HTMLElement>('[data-device]')).map(el=>({
 el,icon:/iPhone|iPad|Android/.test(el.dataset.device!)?'smartphone':'monitor'
}))
const addresses=Array.from(root.querySelectorAll<HTMLElement>('.pf-address')).map(el=>({el,ip:el.textContent!}))
const secrets=Array.from(root.querySelectorAll<HTMLInputElement>('.pf-secret input')).map(el=>({
 el,label:el.labels![0].textContent!.trim().toLowerCase(),visible:ref(false)
}))
// Keep the server-rendered forms, browser autofill and CSRF fields intact.
const vPane={mounted(el:HTMLElement,{value}:{value:HTMLElement}){el.append(value)}}
const factorOpen=ref(location.hash==='#two-factor')
const selected=ref(section())
function section(){
 const id=location.hash.slice(1)
 if(id==='two-factor')return 'security'
 if(id==='sessions')return 'active-sessions'
 return tabs.some(t=>t.id===id)?id:'account'
}
function reveal(item:typeof secrets[number],show:boolean){
 item.visible.value=show
 item.el.type=show?'text':'password'
}
function clear(form:HTMLFormElement){
 if(!form)return
 form.reset()
 for(const item of secrets)if(item.el.form===form)reveal(item,false)
}
function setFactor(open:boolean){
 factorOpen.value=open
 if(!open)clear(factor)
}
function toggleFactor(open:boolean){
 setFactor(open)
 // Keep refresh and Back consistent without adding a history entry on every toggle.
 history.replaceState(history.state,'',open?'#two-factor':'#security')
 window.dispatchEvent(new Event('dc-page'))
}
function clearSecurity(){
 clear(password)
 setFactor(false)
}
function sync(){
 document.dispatchEvent(new Event('platform-section'))
 const tab=section()
 if(selected.value==='security'&&tab!=='security')clearSecurity()
 selected.value=tab
 window.dispatchEvent(new Event('dc-page'))
 if(tab==='security'){
   setFactor(location.hash==='#two-factor')
 }
 if(factorOpen.value){
   nextTick(()=>panels['two-factor'].scrollIntoView({block:'nearest'}))
 }
}
function navigate(value:string){
 if(value===selected.value)return
 history.pushState({},'',location.pathname+location.search+(value==='account'?'':'#'+value))
 sync()
}
async function copy(ip:string){
 try{await navigator.clipboard.writeText(ip);tell({kind:'success',title:'IP address copied.'})}
 catch{tell({kind:'error',title:'Clipboard unavailable.',hint:'Select the IP address and copy it manually.'})}
}
const next=field(password,'new_password'),repeat=field(password,'confirm_password')
const validLength=()=>Array.from(next.value).length>=10&&new TextEncoder().encode(next.value).length<=72
function rules(){
 const length=find('#pf-length'),match=find('#pf-match')
 length.classList.toggle('pf-met',!!next.value.trim()&&validLength())
 match.textContent=repeat.value&&repeat.value===next.value&&!message(next)?'Passwords match':''
 match.classList.toggle('pf-met',!!match.textContent)
}
const accountFields=[field(account,'name'),field(account,'email')]
const dirty=()=>accountFields.some(input=>input.value.trim()!==input.defaultValue.trim())
function updateActions(){
 find<HTMLButtonElement>('#profile-details-form [type=reset]').hidden=!accountFields.some(input=>input.value!==input.defaultValue)
 find<HTMLButtonElement>('#profile-details-form [type=submit]').disabled=!dirty()
}
function message(input:HTMLInputElement){
 const text=input.value.trim()
 if(!text)return 'This field is required.'
 if(input.type==='email'){
   // Existing installations may use admin@localhost.
   const changed=text.toLowerCase()!==input.defaultValue.trim().toLowerCase()
   if(input.validity.typeMismatch||/^\.|\.\.|\.@/.test(text)||(changed&&!/@.+\..+/.test(text)))return 'Enter a valid email address.'
 }
 if(input===next&&!validLength())return 'Use at least 10 characters and no more than 72 bytes.'
 if(input===repeat&&repeat.value!==next.value)return 'Passwords do not match.'
 if(!input.validity.valid)return input.validationMessage
 return ''
}
function validate(input:HTMLInputElement,reset=false){
 const error=document.getElementById(input.id+'-error')!
 error.textContent=reset?'':message(input)
 if(error.textContent)input.setAttribute('aria-invalid','true')
 else input.removeAttribute('aria-invalid')
 return !error.textContent
}
function setup(form:HTMLFormElement){
 const inputs=Array.from(form.querySelectorAll<HTMLInputElement>('input:not([type=hidden])'))
 for(const input of inputs){
   const error=document.createElement('span')
   error.id=input.id+'-error'
   error.className='pf-error'
   error.setAttribute('aria-live','polite')
   input.setAttribute('aria-describedby',[input.getAttribute('aria-describedby'),error.id].filter(Boolean).join(' '))
   const control=input.closest('.pf-secret')||input
   control.after(error)
   input.addEventListener('input',()=>{
     validate(input)
     if(form===account)updateActions()
     if(form===password){
       rules()
       if(input===next&&repeat.value)validate(repeat)
     }
   })
   input.addEventListener('blur',()=>validate(input))
 }
 form.noValidate=true
 form.addEventListener('reset',()=>requestAnimationFrame(()=>{
   inputs.forEach(input=>validate(input,true))
   if(form===account){
     updateActions()
     accountFields[0].focus()
   }
   if(form===password)rules()
 }))
 form.addEventListener('submit',event=>{
   const first=inputs.filter(input=>!validate(input))[0]
   if(first||form===account&&!dirty()){
     event.preventDefault()
     first?.focus()
   }
 })
}
function restore(event:PageTransitionEvent){
 updateActions()
 if(event.persisted)sync()
}
onMounted(()=>{
 for(const form of [account,password,factor])if(form)setup(form)
 updateActions()
 sync()
 window.addEventListener('hashchange',sync)
 window.addEventListener('pageshow',restore)
 window.addEventListener('pagehide',clearSecurity)
})
onUnmounted(()=>{
 window.removeEventListener('hashchange',sync)
 window.removeEventListener('pageshow',restore)
 window.removeEventListener('pagehide',clearSecurity)
})
</script>

<template>
 <TooltipProvider :delay-duration="300">
  <TabsRoot :model-value="selected" activation-mode="manual" :unmount-on-hide="false" @update:model-value="v=>navigate(String(v))">
   <TabsList aria-label="Profile" class="pf-tabs">
    <TabsTrigger v-for="tab in tabs" :key="tab.id" :value="tab.id">
     <Icon :name="tab.icon"/>{{tab.text}}<span v-if="tab.id==='active-sessions'">{{data.sessions}}</span>
    </TabsTrigger>
   </TabsList>
   <TabsContent v-for="tab in tabs" :key="tab.id" :value="tab.id" :hidden="selected!==tab.id" force-mount>
    <Appearance v-if="tab.id==='appearance'"/>
    <div v-else-if="tab.id==='security'" class="pf-security">
     <div v-pane="panels.security"/>
     <div v-pane="panels['two-factor']"/>
    </div>
    <div v-else v-pane="panels[tab.id]"/>
   </TabsContent>
  </TabsRoot>
  <Teleport v-if="factor" to="#pf-factor-controls">
   <CollapsibleRoot :open="factorOpen" @update:open="toggleFactor">
    <CollapsibleTrigger class="btn"><Icon :name="factorOpen?'chevron-up':'chevron-down'"/>{{factorOpen?'Cancel':factor.hasAttribute('data-confirm-message')?'Manage authenticator':'Set up authenticator'}}</CollapsibleTrigger>
    <CollapsibleContent force-mount><div :hidden="!factorOpen" v-pane="factor"/></CollapsibleContent>
   </CollapsibleRoot>
  </Teleport>
  <Teleport v-for="item in secrets" :key="item.el.id" :to="item.el.parentElement!">
   <button class="pf-eye" type="button" :aria-label="(item.visible.value?'Hide ':'Show ')+item.label" @click="reveal(item,!item.visible.value)"><Icon :name="item.visible.value?'eye-off':'eye'"/></button>
  </Teleport>
  <Teleport v-for="(device,i) in devices" :key="'d'+i" :to="device.el"><Icon :name="device.icon"/></Teleport>
  <Teleport v-for="(address,i) in addresses" :key="'ip'+i" :to="address.el">
   <PlatformHint label="Copy IP address"><button type="button" :aria-label="'Copy IP address '+address.ip" @click="copy(address.ip)"><Icon name="copy"/></button></PlatformHint>
  </Teleport>
  <PlatformDialogs/>
 </TooltipProvider>
</template>

<style>
.pf{container:profile / inline-size;font-size:13px;line-height:1.55}
.pf [hidden]{display:none!important}
.pf-identity,.pf-row,.pf-actions,.pf-tabs,.pf-tabs button,.pf-status,.pf-session,.pf-address,.pf-address button,.pf-eye{display:flex;align-items:center}
.pf-identity{gap:14px;padding:2px 0 21px}
.pf-identity>div,.pf-session>div,.pf-card,.pf-card>*{min-width:0;overflow-wrap:anywhere}
.pf-avatar,.pf-device{display:grid;place-items:center;flex:none;background:var(--faint);color:var(--accent)}
.pf-avatar{height:50px;width:50px;font-weight:650;font-size:18px;border-radius:50%;letter-spacing:-.04em}
.pf-identity h2{font-size:18px;letter-spacing:-.03em;line-height:1.35;font-weight:600}
.pf p,.pf-address{color:var(--muted);margin-top:4px}
.pf p span{margin:0 3px}
.pf-status{width:fit-content;flex:none;gap:6px;font-size:12px;font-weight:500;background:var(--inset);color:var(--sub);padding:4px 9px;border-radius:20px}
.pf-status:before{content:'';height:6px;width:6px;border-radius:50%;background:currentColor}
.pf-identity .pf-status{margin-left:auto}
.pf-on{background:color-mix(in srgb,var(--mint) 10%,transparent);color:var(--mint)}
.pf-tabs{gap:24px;box-shadow:inset 0 -1px var(--line);margin-bottom:20px}
.pf-tabs button{padding:11px 1px;gap:7px;color:var(--muted);font-weight:500;border-bottom:2px solid transparent}
.pf-tabs button:hover{color:var(--text)}
.pf-tabs button[data-state=active]{color:var(--accent);border-color:currentColor}
.pf-tabs svg,.pf-eye svg{width:16px;height:16px}
.pf-tabs span{background:var(--hover);color:var(--sub);font-size:11px;border-radius:6px;padding:1px 6px}
.pf :is(button,[role=tabpanel]):focus-visible{outline:2px solid var(--accent);outline-offset:3px}
.pf-card{background:var(--surface);padding:25px;border:1px solid var(--line);border-radius:13px;scroll-margin-top:90px}
.pf-card h3{font-size:16px;font-weight:600;letter-spacing:-.025em}
.pf-row,.pf-actions{gap:10px;flex-wrap:wrap;justify-content:space-between}
.pf-account,.pf-security{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,3fr);gap:30px}
.pf-security{grid-template-columns:minmax(0,1.2fr) minmax(0,1fr);gap:18px}
.pf-account p{max-width:38ch}
.pf-account form,.pf-security form{display:grid;gap:18px;max-width:650px}
.pf-security form,#pf-factor-controls{margin-top:20px}
.pf label{font-weight:500;display:block}
.pf .field{display:block;width:100%;height:39px;margin:6px 0 0;font-weight:400;background:var(--surface)}
.pf .field:focus{border-color:var(--accent);box-shadow:0 0 0 3px var(--faint)}
.pf .field[aria-invalid=true]{border-color:var(--rose)}
.pf-error,.pf form p{font-weight:400;font-size:12px;margin-top:6px}
.pf-error{color:var(--rose);display:block}
.pf-error:empty,.pf form p:empty{display:none}
.pf .pf-met{color:var(--mint)}
.pf .pf-met:before{content:'✓ ';font-weight:600}
.pf-actions{justify-content:flex-end}
.pf-actions button:disabled{opacity:.55;cursor:not-allowed}
.pf-secret{position:relative}
.pf-secret input{padding-right:42px}
.pf-eye{position:absolute;inset:1px 1px 1px auto;width:38px;justify-content:center;color:var(--muted);border-radius:6px}
.pf-eye:hover,.pf-address button:hover{color:var(--accent);background:var(--faint)}
.pf-session{padding:18px 0;gap:14px;border-top:1px solid var(--rule)}
.pf-session:last-child{padding-bottom:0}
#active-sessions>.pf-row{padding-bottom:18px}
.pf-device{height:38px;width:38px;border-radius:10px}
.pf-device svg{width:19px;height:19px}
.pf-session>div{flex:1}
.pf-session strong{font-weight:580;font-size:14px}
.pf-session p{font-size:12px}
.pf-address{display:inline-flex;margin:0 0 0 10px;gap:5px;font-size:12px;vertical-align:middle;max-width:100%;font-variant-numeric:tabular-nums}
.pf-address button{padding:5px;border-radius:5px}
.pf-address svg{width:14px;height:14px}
@container profile (max-width:820px){
 .pf-security{grid-template-columns:1fr}
 .pf-security form{max-width:none}
}
@container profile (max-width:650px){
 .pf-card{padding:18px}
 .pf-account{grid-template-columns:1fr;gap:18px}
 .pf-account p{max-width:none}
 .pf-session{align-items:start;display:grid;grid-template-columns:32px minmax(0,1fr);gap:8px 12px}
 .pf-device{height:32px;width:32px}
 .pf-session>:last-child{grid-column:2}
 .pf-session p span{display:block;font-size:0}
 .pf-address{display:flex;width:fit-content;margin-left:0}
 .pf-tabs{gap:8px;justify-content:space-between}
 .pf-tabs svg{display:none}
 .pf-tabs button{font-size:12px;gap:4px}
 .pf-identity{gap:10px}
 .pf-avatar{width:42px;height:42px;font-size:16px}
 .pf-identity h2{font-size:16px}
 .pf-identity p{font-size:12px}
}
@container profile (max-width:360px){
 .pf-tabs span{display:none}
 .pf-tabs{gap:3px}
 .pf-tabs button{font-size:11.5px;padding-inline:0}
 .pf-card{padding:14px}
 .pf-actions .btn{flex-grow:1;justify-content:center}
 .pf-identity{flex-wrap:wrap}
 .pf-identity>div{flex:1}
 .pf-status{font-size:11px}
}
</style>
