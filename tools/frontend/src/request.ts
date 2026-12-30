export type Notice={title:string,kind:'success'|'warning'|'error'|'info',hint?:string,code?:string,reference?:string}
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
