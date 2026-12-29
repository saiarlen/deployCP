import {createApp,h} from 'vue'
import Feedback from './Feedback.vue'
import Confirm from './Confirm.vue'
import Dashboard from './Dashboard.vue'
import {apply,request,tell,type Notice} from './client'
import './panel.css'
import './shell.css'
import './management.css'
import './docker.css'
import './settings.css'

declare global{
  interface Window{
    lucide:{icons:Record<string,[string,object,[string,object][]]>,createIcons:()=>void}
    panel:{request:typeof request,tell:typeof tell,historyChart:typeof historyChart,
      ask?:(message:string,options?:{title?:string,cta?:string,expected?:string,label?:string,hint?:string})=>Promise<boolean>}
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
  if(!root)return
  const app=createApp(component,{data:root.dataset})
  app.config.idPrefix=root.id
  app.component('Icon',Icon).mount(root)
}
function historyChart(el:HTMLElement, samples:Parameters<typeof import('./dockerHistory').renderHistory>[1]){
  let disposed=false,dispose:(()=>void)|undefined
  import('./dockerHistory').then(({renderHistory})=>{
    if(!disposed)dispose=renderHistory(el,samples)
  }).catch(()=>{if(!disposed)el.textContent='Chart unavailable. Reopen history to retry.'})
  return ()=>{disposed=true;dispose?.()}
}
window.panel={tell,request,historyChart}
mount('#dc-feedback',Feedback)
const flash=document.querySelector<HTMLElement>('[data-flash]')
if(flash){
  const {kind,title,code,hint,reference}=flash.dataset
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
  mount('#dc-dashboard',Dashboard)
  if(document.getElementById('dc-profile')){
    import('./Profile.vue').then(({default:Profile})=>mount('#dc-profile',Profile))
      .catch(()=>tell({kind:'error',title:'Could not load profile controls.',hint:'Refresh the page to try again.'}))
  }
  if(document.getElementById('dc-updates')){
    import('./Updates.vue').then(({default:Updates})=>mount('#dc-updates',Updates))
      .catch(()=>tell({kind:'error',title:'Could not load update controls.',hint:'Refresh the page to retry.'}))
  }
  if(document.getElementById('dc-settings')){
    import('./Settings.vue').then(async ({default:Settings})=>{
      if(document.readyState==='loading')await new Promise(resolve=>document.addEventListener('DOMContentLoaded',resolve,{once:true}))
      mount('#dc-settings',Settings)
    }).catch(()=>tell({kind:'error',title:'Could not load settings controls.',hint:'Refresh the page to try again.'}))
  }
  import('./workspace').then(async ({Shell,Platforms,Management,enhanceVersions,DockerWorkspace,DockerDatabase})=>{
    if(document.getElementById('pm-switch')&&document.readyState!=='complete'&&!document.querySelector('#manage-tabs [role=tab]'))
      await new Promise(resolve=>document.addEventListener('DOMContentLoaded',resolve,{once:true}))
    mount('#dc-shell',Shell)
    mount('#dc-platforms',Platforms)
    mount('#dc-docker',DockerWorkspace)
    mount('#dc-db-tabs',DockerDatabase)
    mount('#pm-switch',Management)
    enhanceVersions(Icon)
  }).catch(()=>tell({kind:'error',title:'Could not load the panel controls.',hint:'Refresh the page to try again.'}))
}
window.lucide?.createIcons()
