import {createApp,h} from 'vue'
import Shell from './Shell.vue'
import Feedback from './Feedback.vue'
import Appearance from './Appearance.vue'
import Confirm from './Confirm.vue'
import Dashboard from './Dashboard.vue'
import {apply,request,tell,type Notice} from './client'
import './panel.css'

declare global{
  interface Window{
    lucide:{icons:Record<string,[string,object,[string,object][]]>,createIcons:()=>void}
    panel:{request:typeof request,tell:typeof tell}
  }
}
// The existing offline icon set is shared by the Vue controls and Jet forms.
function Icon(props:{name:string}){
  const key=props.name.replace(/(^|-)(\w)/g,(_,sep,c)=>c.toUpperCase())
  const icon=window.lucide?.icons[key]
  if(icon)return h('svg',{...icon[1],class:'lucide','aria-hidden':true},icon[2].map(([tag,attrs])=>h(tag,attrs)))
}
function mount(selector:string,component:any){
  const root=document.querySelector<HTMLElement>(selector)
  if(root)createApp(component,{data:root.dataset}).component('Icon',Icon).mount(root)
}
window.panel={tell,request}
mount('#dc-feedback',Feedback)
const flash=document.querySelector<HTMLElement>('[data-flash]')
if(flash){
  const {kind,title,code,hint,reference}=flash.dataset
  if(flash.dataset.flash?.startsWith("Verification required"))document.getElementById("verification-choice")?.setAttribute("open","")
  tell({kind:(kind||'info') as Notice['kind'],title:title||flash.dataset.flash||'',code,hint,reference})
  flash.remove()
}
const secret=document.querySelector<HTMLDialogElement>('#issued-secret')
if(secret){
  secret.showModal()
  secret.onclose=()=>secret.remove()
  window.addEventListener('pagehide',()=>secret.remove(),{once:true})
}
if(document.getElementById('dc-shell')){
  apply()
  mount('#dc-confirm',Confirm)
  mount('#dc-shell',Shell)
  mount('#dc-appearance',Appearance)
  mount('#dc-dashboard',Dashboard)
}
window.lucide?.createIcons()
