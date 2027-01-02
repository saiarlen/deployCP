import {onMounted,watch} from 'vue'

// Referrers omit fragments. Keep only the last list position in this tab.
const key='dc.listPosition'
function position(){
 try{return JSON.parse(sessionStorage.getItem(key)||'null')}catch{return null}
}

function listURL(source:URL){
 const docker=source.pathname==='/docker'
 if(source.origin!==location.origin||(!docker&&source.pathname!=='/platforms'))return ''
 const url=new URL(source.pathname,location.origin)
 for(const name of docker?['q','status','sort','app','page']:['q','type','status','sort']){
   const value=source.searchParams.get(name)
   if(value)url.searchParams.set(name,value)
 }
 if(docker&&['#applications','#containers','#resources'].includes(source.hash))url.hash=source.hash
 return url.pathname+url.search+url.hash
}

export function rememberList(loaded?:()=>boolean){
 onMounted(()=>{
   const saved=position()
   const url=listURL(new URL(location.href))
   const navigation=performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming|undefined
   const returning=navigation?.type==='back_forward'||navigation?.type==='reload'||
     document.referrer.startsWith(location.origin+'/platforms/')
   if(returning&&saved?.url===url&&Number.isFinite(saved.y)&&saved.y>0){
     // Container cards grow as their status arrives. Do not move the reader
     // after they have started scrolling or switched views.
     const controller=new AbortController()
     const cancel=()=>controller.abort()
     for(const name of ['pointerdown','wheel','keydown','touchstart','pagehide']){
       window.addEventListener(name,cancel,{passive:true,signal:controller.signal})
     }
     const restore=()=>requestAnimationFrame(()=>{
       if(!controller.signal.aborted&&url===listURL(new URL(location.href)))window.scrollTo(0,saved.y)
       cancel()
     })
     if(loaded&&!loaded())watch(loaded,restore,{once:true,flush:'post'})
     else restore()
   }
   window.addEventListener('pagehide',()=>{
     const url=listURL(new URL(location.href))
     try{sessionStorage.setItem(key,JSON.stringify({url,y:scrollY}))}catch{}
   })
 })
}

export function listOrigin(docker:boolean){
 const fallback=docker?'/docker':'/platforms'
 const ref=history.state?.panelList||document.referrer
 if(!ref)return fallback
 let result=listURL(new URL(ref,location.origin))
 if(!result)return fallback
 if(!history.state?.panelList&&result.split('?')[0]==='/docker'){
   const saved=position()
   for(const hash of ['#applications','#containers','#resources']){
     if(saved?.url===result+hash)result+=hash
   }
 }
 history.replaceState({...history.state,panelList:result},'')
 return result
}
