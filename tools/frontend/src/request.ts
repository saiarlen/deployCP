export type Notice={title:string,kind:'success'|'warning'|'error'|'info',hint?:string,code?:string,reference?:string,resource?:string,action?:string,fields?:Record<string,string>}
export class ResponseError extends Error{
  constructor(public notice:Notice,public status:number,public details?:{stdout?:string,stderr?:string,login?:boolean}){
    super([notice.title,notice.resource,notice.hint,notice.reference&&'Reference '+notice.reference].filter(Boolean).join(' '))
  }
}
const failures:Record<number,[string,string,string?]>={
  401:['SIGN_IN','Sign in again to continue.','Your session may have expired.'],
  403:['ACCESS_DENIED','Access denied.','Check your permissions and refresh the page.'],
  404:['NOT_FOUND','This resource could not be found.','Refresh the list before retrying.'],
  409:['CONFLICT','The request conflicts with the current state.','Refresh and check for a running operation.'],
  413:['UPLOAD_LIMIT','The upload is too large.','Choose a smaller file or check the upload limit.'],
  429:['RATE_LIMIT','Too many requests.','Wait before trying again.'],
  503:['UNAVAILABLE','This service is temporarily unavailable.','Check running jobs and server health.']
}
const timeout=['TIMEOUT','The request timed out.','Check its status before retrying. It may still be running.'] as const
export function responseError(response:Response,data?:any){
  const status=response.status
  const login=response.redirected&&new URL(response.url).pathname==='/login'
  const [code,title,hint]=login?failures[401]:status===408||status===504?timeout:failures[status]||
    ['UNCONFIRMED','The panel could not confirm the result.','Check its status before retrying.']
  const candidate=!response.redirected&&data?.notice
  const supplied=candidate&&(candidate.kind==='error'||candidate.kind==='warning')&&
    typeof candidate.title==='string'&&candidate.title.trim()&&
    ['hint','code','reference','resource','action'].every(k=>candidate[k]===undefined||typeof candidate[k]==='string')
  const legacy=!response.redirected&&!candidate&&typeof data?.error==='string'&&status>=400&&status<500&&
    data.error!=='forbidden'&&data.error.length<=480&&!/[\r\n]|<\/?\w+>|bearer |:\/\/\S+@|(?:password|token|secret|credential|cookie|authorization|api[_-]?key)["']?\s*[:=]|sqlstate|exit status/i.test(data.error)?data.error:''
  const notice:Notice=supplied?{...candidate}:legacy?{kind:'error',title:legacy}:{kind:'error',code,title,hint}
  // Older panel builds returned only the dependency message.
  if(!supplied&&status===422&&/^(Service )?required by [\w., -]+[.] Stop dependents first or confirm the override[.]?$/.test(legacy))notice.code='DOCKER_DEPENDENCY'
  const ref=response.headers.get('X-Request-ID')
  if(!notice.reference&&notice.code!=='CHECK_INPUT'&&ref&&/^[a-f0-9-]{1,64}$/i.test(ref))notice.reference=ref
  return new ResponseError(notice,status,{stdout:data?.stdout,stderr:data?.stderr,login})
}
export function jobFailure(job:{id:number,state:string,code?:string,reference?:string,stage?:string,detail?:string}){
  return ['Job #'+job.id+' '+job.state,job.stage,job.detail||'Check the resource before retrying.',job.code,job.reference&&'Reference '+job.reference].filter(Boolean).join(' · ')
}
// A lost status read does not mean the submitted operation failed.
export async function jobStatus(id:number,kind:string){
  const unavailable='Could not verify job #'+id+'. Check Recent jobs before retrying.'
  let rows
  try{rows=await request<any[]>('/settings/jobs')}
  catch(e){
    if(e instanceof ResponseError)throw new ResponseError({...e.notice,resource:'Job #'+id,hint:'Check Recent jobs before retrying.'},e.status)
    throw Error(unavailable)
  }
  const job=Array.isArray(rows)&&rows.find(row=>row?.id===id&&row.kind===kind)
  if(!job||!['queued','running','complete','failed','timeout','interrupted'].includes(job.state))throw Error(unavailable)
  return job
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
    const signal=opts.signal??AbortSignal.timeout(read?20000:900000)
    try{
      const response=await fetch(target,{...opts,headers,cache:'no-store',credentials:'same-origin',mode:'same-origin',signal})
      const data=await response.json().catch(e=>{if(signal.aborted)throw e;return null})
      if(!response.ok||data===null||response.redirected||data?.ok===false)throw responseError(response,data)
      return data as T
    }catch(e){
      if(e instanceof ResponseError)throw e
      if(signal.aborted){
        if(signal.reason?.name!=='TimeoutError')throw e
        throw new ResponseError({kind:'error',code:timeout[0],title:timeout[1],hint:timeout[2]},0)
      }
      throw new ResponseError({kind:'error',code:'CONNECTION_FAILED',title:'Could not reach the panel.',hint:read?'Check your connection and retry.':'Verify the result before submitting again.'},0)
    }
  })()
  if(share){
    reads.set(url,pending)
    const clear=()=>reads.delete(url)
    pending.then(clear,clear)
  }
  return pending
}
