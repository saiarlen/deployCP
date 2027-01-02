import {ref, shallowRef} from 'vue'

import {request,ResponseError,type Notice} from './request'
export {request,ResponseError,type Notice} from './request'
type Toast=Notice & {id:number}
export const notices=shallowRef<Toast[]>([])
let nextID=0
export function dismiss(id:number){notices.value=notices.value.filter(n=>n.id!==id)}
const priority={success:0,info:0,warning:1,error:2}
export function tell(n:Notice){
  const keep=notices.value.filter(item=>item.kind!==n.kind||item.title!==n.title||item.resource!==n.resource||item.code!==n.code||item.hint!==n.hint)
  if(keep.length>=3){
    const lowest=Math.min(...keep.map(item=>priority[item.kind]))
    if(priority[n.kind]<lowest)return
    keep.splice(keep.findIndex(item=>priority[item.kind]===lowest),1)
  }
  notices.value=[...keep,{...n,id:++nextID}]
}
export function report(e:unknown,resource?:string){
  tell(e instanceof ResponseError ? {resource,...e.notice} : {kind:'error',resource,title:'The panel could not confirm this operation.',hint:'Check the connection and verify the current state before retrying.'})
}
export const sslNames:Record<string,string>={valid:'Valid',expiring:'Expiring',expired:'Expired',not_yet_valid:'Not yet valid',partial:'Partial',not_configured:'None',unknown:'Unknown'}
export const sslIssues=['expired','not_yet_valid','expiring','partial','unknown']
type DockerSample={Status:string,At:string,Running:number,Total:number,CPU:number,Memory:number,Available:boolean}
export const runtimeNames:Record<string,string>={php:'PHP',node:'Node.js',python:'Python',go:'Go',docker:'Docker',static:'Static',proxy:'Proxy',binary:'Binary'}
export type Item={domains?:{name:string,url?:string,primary:boolean}[]|null,docker?:DockerSample,docker_historical?:boolean,name:string,link:string,enabled?:boolean,kind:string,id?:number,version?:string,health?:string,checked?:number,ssl?:string}
export const directory=shallowRef<Item[]>([])
export const directoryState=ref('idle')
export async function list(){
  if(directoryState.value==='ready'||directoryState.value==='loading')return
  directoryState.value='loading'
  try{
    const data=await request<Item[]>(document.getElementById('dc-dashboard')?'/dashboard/platforms':'/platforms/directory')
    if(!Array.isArray(data))throw Error()
    directory.value=data
    directoryState.value='ready'
  }catch{directoryState.value='unavailable'}
}
export const config=document.getElementById('dc-shell')?.dataset??{}
export const admin=config.admin==='true'
// Match the settings handler for bookmarks and browser history.
export function settingsTab(url:URL){
  return url.searchParams.get('tab')?.trim().toLowerCase()||'general'
}
export const options=['mint','violet','blue','rose','amber']
export const isHex=(color:string)=>/^#[0-9a-f]{6}$/i.test(color)
export const panelAccent=ref((config.panelAccent||'mint').toLowerCase())
export const panelColor=ref(config.panelColor||'#08765b')
export const personalAccent=ref(config.personalAccent==='true')
export const accent=ref((config.accent||panelAccent.value).toLowerCase())
type AccentResult={ok:boolean,accent:string,color:string,shades?:{light:string;dark:string},favicon:string}
export const theme=ref(config.theme||'light')
const media=matchMedia('(prefers-color-scheme:dark)')
export const dark=ref(false)
export function apply(){
  dark.value=theme.value==='dark'||theme.value==='system'&&media.matches
  document.body.classList.toggle('light-theme',!dark.value)
  document.body.dataset.accent=accent.value
  document.documentElement.style.colorScheme=dark.value?'dark':'light'
  window.dispatchEvent(new Event('dc-theme'))
}
export const saving=ref(false)
export const preferenceStatus=ref('')
export async function preference(field:'theme'|'accent',value:string,panel=false){
  if(saving.value)return
  saving.value=true
  const before=theme.value
  if(field==='theme'){theme.value=value;apply()}
  try{
    const url=panel&&field==='accent'?'/settings/accent':'/profile/theme'
    const data=await request<AccentResult>(url,{method:'POST',body:new URLSearchParams({[field]:value})})
    if(data.ok!==true)throw Error('Preference was not saved')
    if(field==='accent'){
      const saved=data.accent.toLowerCase()
      const {shades,favicon}=data
      if(value!=='default'&&saved!==value.toLowerCase())throw Error('Accent was not confirmed')
      if(!isHex(data.color)||!favicon.startsWith('data:image/svg+xml;base64,'))throw Error('Missing accent details')
      const style=document.body.style
      if(isHex(saved)){
        if(!shades||!isHex(shades.light)||!isHex(shades.dark))throw Error('Missing accent colors')
        style.setProperty('--custom-light',shades.light)
        style.setProperty('--custom-dark',shades.dark)
      }else{
        if(!options.includes(saved))throw Error('Unknown accent')
        style.removeProperty('--custom-light')
        style.removeProperty('--custom-dark')
      }
      if(panel||value==='default'){
        panelAccent.value=saved
        panelColor.value=data.color
      }
      personalAccent.value=!panel&&value!=='default'
      accent.value=saved
      apply()
      document.querySelectorAll<HTMLLinkElement>('link[rel~="icon"],link[rel="apple-touch-icon"]').forEach(link=>link.href=favicon)
    }
    preferenceStatus.value='Saved'
  }catch(e){theme.value=before;apply();preferenceStatus.value='Could not save';report(e)}
  finally{saving.value=false}
}
if(document.getElementById('dc-shell'))media.addEventListener('change',apply)

export type Job={id:number,kind:string,resource_id?:number,state:string,stage?:string,detail?:string,code?:string,reference?:string,updated_at:string}
const jobNames:Record<string,string>={'profile.expand':'Installation upgrade','package.install':'Package installation','package.remove':'Package removal','docker.deploy':'Docker deployment','docker.restart':'Docker restart','docker.install':'Docker installation','docker.backup':'Docker backup','app.attach':'Runtime setup','site.backup':'Site backup','site.restore':'Site restore','site.provision':'Platform creation','git.deploy':'Git deployment','certificate':'Certificate','runtime.install':'Runtime installation','runtime.remove':'Runtime removal'}
export function describeJob(j:Job,now=Date.now()){
 const site=j.resource_id?directory.value.find(s=>s.id===j.resource_id):undefined
 const kind=j.kind.split('.')[0]
 const target=({'site.backup':'backups','site.restore':'backups','git.deploy':'git-deploy'} as Record<string,string>)[j.kind]
   || (kind==='docker'?'docker':kind==='certificate'?'ssl':kind==='app'?'runtime':'operations')
 const serviceLinks:Record<string,string>={runtime:'#runtime-management',docker:'#docker',profile:'#installation',package:''}
 const service=!j.resource_id&&Object.hasOwn(serviceLinks,kind)&&(kind!=='docker'||config.managed==='true')
 const link=site?site.link+'#'+target:service?'/settings?tab=services'+serviceLinks[kind]:'/settings?tab=events'
 const icon:Record<string,string>={'site.backup':'archive','site.restore':'rotate-ccw','git.deploy':'git-branch','certificate':'shield-check'}
 const age=Math.max(0,Math.floor((now-Date.parse(j.updated_at))/60000))
 return {...j,link,icon:icon[j.kind]||(kind==='docker'?'container':kind==='runtime'?'package':'activity'),site:site?.name,
  name:jobNames[j.kind]||j.kind.replace(/^docker\./,'Docker ').replace(/[._-]/g,' '),age:!Number.isFinite(age)?'':age<1?'now':age<60?age+'m ago':age<1440?Math.floor(age/60)+'h ago':Math.floor(age/1440)+'d ago'}
}
