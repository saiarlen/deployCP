import {createApp,h} from 'vue'
import {protectDrafts} from './drafts'
import {responseError,jobFailure,jobStatus} from './request'
import Feedback from './Feedback.vue'
import Confirm from './Confirm.vue'
import {apply,request,tell,type Notice} from './client'
import './panel.css'
import './shell.css'
import './management.css'
import './general.css'
import './runtime.css'
import './access.css'
import './hosting.css'
import './operations.css'
import './logs.css'
import './files.css'
import './docker.css'
import './settings.css'
import './loading.css'

declare global{
  interface Window{
    lucide:{icons:Record<string,[string,object,[string,object][]]>,createIcons:()=>void}
    panel:{responseError:typeof responseError,jobFailure:typeof jobFailure,jobStatus:typeof jobStatus,request:typeof request,tell:typeof tell,historyChart:typeof historyChart,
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
window.panel={responseError,jobFailure,jobStatus,tell,request,historyChart}
mount('#dc-feedback',Feedback)
const flash=document.querySelector<HTMLElement>('[data-flash]')
if(flash){
  const {kind,title,code,hint,reference,resource,action}=flash.dataset
  tell({kind:(kind||'info') as Notice['kind'],title:title||flash.dataset.flash||'',code,hint,reference,resource,action})
  flash.remove()
}
const secret=document.querySelector<HTMLDialogElement>('#issued-secret')
if(secret){
  secret.showModal()
  secret.onclose=()=>secret.remove()
  window.addEventListener('pagehide',()=>secret.remove(),{once:true})
}
function loadFailure(title:string){
  document.body.classList.remove('dc-loading')
  tell({kind:'error',title,hint:'Refresh the page to try again.'})
}
if(document.getElementById('dc-shell')){
  apply()
  protectDrafts()
  mount('#dc-confirm',Confirm)
  import('./workspace').then(({Shell})=>mount('#dc-shell',Shell))
    .catch(()=>loadFailure('Could not load the panel controls.'))

  // Start the current page alongside the shell. Management and Settings
  // enhance forms initialized by the legacy DOMContentLoaded handlers.
  const ready=new Promise<void>(resolve=>{
    // Deferred form scripts may register their listeners after this module.
    document.addEventListener('DOMContentLoaded',()=>setTimeout(resolve,0),{once:true})
  })
  async function page(id:string,load:()=>Promise<{default:any}>){
    if(!document.getElementById(id))return
    try{
      const component=await load()
      if(id==='pm-switch'||id==='dc-settings')await ready
      mount('#'+id,component.default)
    }catch{loadFailure('Could not load the page controls.')}
  }
  page('dc-dashboard',()=>import('./Dashboard.vue'))
  page('dc-platforms',()=>import('./Platforms.vue'))
  page('dc-profile',()=>import('./Profile.vue'))
  page('dc-updates',()=>import('./Updates.vue'))
  page('dc-settings',()=>import('./Settings.vue'))
  page('dc-docker',()=>import('./DockerWorkspace.vue'))
  page('dc-db-tabs',()=>import('./DockerDatabase.vue'))
  page('dc-nginx',()=>import('./NginxEditor.vue'))
  page('pm-switch',()=>import('./Management.vue'))
  if(document.querySelector('#sa-form select')){
    import('./versions').then(({enhanceVersions})=>enhanceVersions(Icon))
      .catch(()=>loadFailure('Could not load runtime controls.'))
  }
}
if(document.querySelector('i[data-lucide]'))window.lucide?.createIcons()
