import {ref, shallowRef} from 'vue'

export type Notice={title:string,kind:'success'|'warning'|'error'|'info',hint?:string,code?:string,reference?:string}
export const notice=ref<Notice>()
let expiry:number
export function tell(n:Notice){
  clearTimeout(expiry)
  notice.value=n
  if(n.kind==='success') expiry=window.setTimeout(()=>notice.value=undefined,4000)
}
export function report(e:unknown){
  tell(e instanceof ResponseError ? e.notice : {kind:'error',title:'The panel could not confirm this operation.',hint:'Check the connection and verify the current state before retrying.'})
}
export class ResponseError extends Error{
  constructor(public notice:Notice,public status:number,public details?:{stdout?:string,stderr?:string,login?:boolean}){
    super([notice.title,notice.hint].filter(Boolean).join(' '))
  }
}
const reads=new Map<string,Promise<any>>()
export function request<T>(url:string,opts:RequestInit={}):Promise<T>{
  const read=(!opts.method||opts.method==='GET')
  const share=read&&!opts.signal
  if(share&&reads.has(url))return reads.get(url)!
  const pending=(async()=>{
    const target=new URL(url,location.origin)
    if(target.origin!==location.origin) throw Error('Expected a panel URL')
    const headers=new Headers(opts.headers)
    headers.set('Accept','application/json')
    if(!read) headers.set('X-CSRF-Token',document.querySelector<HTMLMetaElement>('meta[name=csrf-token]')?.content||'')
    const response=await fetch(target,{...opts,headers,cache:'no-store',credentials:'same-origin',mode:'same-origin',
      signal:opts.signal??AbortSignal.timeout(read?20000:900000)})
    const data=await response.json().catch(()=>null)
    if(!response.ok || data===null || response.redirected){
      const fallback=response.redirected||response.status===401?'Sign in again, then retry.':
        response.status===403?'The request was denied. Check your permissions and refresh the page.':
        response.status===409?'Another operation is running. Wait for it to finish.':'The panel could not confirm the result. Check its status before retrying.'
      throw new ResponseError(data?.notice??{kind:'error',title:typeof data?.error==='string'?data.error:fallback},response.status,{stdout:data?.stdout,stderr:data?.stderr,login:response.redirected&&new URL(response.url).pathname==='/login'})
    }
    return data as T
  })()
  if(share){
    reads.set(url,pending)
    const clear=()=>reads.delete(url)
    pending.then(clear,clear)
  }
  return pending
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
export const options=['mint','violet','blue','rose','amber']
export const accent=ref(options.includes(config.accent!)?config.accent:'mint')
// Before authentication only this browser's last saved color is available.
const loginAccent='deploycp.loginAccent'
function rememberAccent(){
  try{localStorage.setItem(loginAccent,accent.value!)}catch{/* Storage can be disabled. */}
}
if(document.getElementById('dc-shell')){
  rememberAccent()
}else if(document.getElementById('login-form')){
  try{
    const saved=localStorage.getItem(loginAccent)
    if(saved&&options.includes(saved))document.body.dataset.accent=saved
  }catch{/* Use the default palette. */}
}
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
export async function preference(field:'theme'|'accent',value:string){
  if(saving.value)return
  saving.value=true
  const state=field==='theme'?theme:accent
  const before=state.value
  state.value=value
  apply()
  try{
    await request('/profile/theme',{method:'POST',body:new URLSearchParams({[field]:value})})
    if(field==='accent')rememberAccent()
    preferenceStatus.value='Saved'
  }catch(e){state.value=before;apply();preferenceStatus.value='Could not save';report(e)}
  finally{saving.value=false}
}
if(document.getElementById('dc-shell'))media.addEventListener('change',apply)

export type Job={id:number,kind:string,resource_id?:number,state:string,stage?:string,detail?:string,updated_at:string}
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
