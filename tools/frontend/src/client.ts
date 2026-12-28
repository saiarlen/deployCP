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
  constructor(public notice:Notice,public status:number,public details?:{stdout?:string,stderr?:string}){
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
      throw new ResponseError(data?.notice??{kind:'error',title:typeof data?.error==='string'?data.error:fallback},response.status,{stdout:data?.stdout,stderr:data?.stderr})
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
export type Item={name:string,link:string,enabled?:boolean,kind:string}
export const directory=shallowRef<Item[]>([])
export const directoryState=ref('idle')
export async function list(){
  if(directoryState.value==='ready')return
  directoryState.value='loading'
  try{
    const data=await request<Item[]>('/platforms/directory')
    directory.value=data
    directoryState.value='ready'
  }catch{directoryState.value='unavailable'}
}
export const config=document.getElementById('dc-shell')?.dataset??{}
export const admin=config.admin==='true'
export const options=['mint','violet','blue','rose','amber']
export const accent=ref(options.includes(config.accent!)?config.accent:'mint')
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
export async function preference(field:'theme'|'accent',value:string){
  if(saving.value)return
  saving.value=true
  const state=field==='theme'?theme:accent
  const before=state.value
  state.value=value
  apply()
  try{
    await request('/profile/theme',{method:'POST',body:new URLSearchParams({[field]:value})})
  }catch(e){state.value=before;apply();report(e)}
  finally{saving.value=false}
}
media.addEventListener('change',apply)
