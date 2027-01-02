<script setup lang="ts">
import {computed,nextTick,onMounted,onUnmounted,ref,shallowRef} from 'vue'
import {AlertDialogRoot,AlertDialogTrigger,AlertDialogPortal,AlertDialogOverlay,AlertDialogContent,AlertDialogTitle,AlertDialogDescription,AlertDialogCancel,AlertDialogAction,CollapsibleRoot,CollapsibleTrigger,CollapsibleContent,ProgressRoot,ProgressIndicator,TooltipProvider} from 'reka-ui'
import PlatformHint from './PlatformHint.vue'
import {request,ResponseError,report,tell} from './client'

type Status={
 state:'idle'|'queued'|'running'|'failed'|'success',display_version:string,latest_version:string,latest_url:string,
 is_dev:boolean,check_enabled:boolean,update_available:boolean,last_checked_at:string,queue_expired:boolean,
 target_version:string,message:string,started_at:string,finished_at:string,phase:string,progress:number,log:string,has_log:boolean
}
const {data}=defineProps<{data:DOMStringMap}>()
const status=shallowRef<Status>()
const headingEl=ref<HTMLElement>(),hint=ref('')
let focusLog=location.hash==='#installation-log'
const job=ref(''),confirming=ref(false),expanded=ref(focusLog),terminal=ref<HTMLElement>()
const offline=ref(false),problem=ref(''),starting=ref(false),now=ref(Date.now())
const installed=computed(()=>status.value?.display_version||data.installed)
const active=computed(()=>status.value?.state==='running'||(status.value?.state==='queued'&&!status.value.queue_expired))
const working=computed(()=>starting.value||active.value)
const failed=computed(()=>status.value?.state==='failed'||status.value?.queue_expired)
const enabled=computed(()=>status.value?.check_enabled&&!status.value.is_dev)
const available=computed(()=>enabled.value&&status.value?.update_available&&!!status.value.latest_version)
// A new release can supersede an old failure, but matching versions alone
// don't prove the last install completed its health checks.
const needsReview=computed(()=>failed.value&&(!available.value||!status.value?.target_version||status.value.target_version===status.value.latest_version))
const warning=computed(()=>offline.value||problem.value||needsReview.value)
const notes=computed(()=>{
 const s=status.value
 if(!s?.latest_url||!s.latest_version||!/^v?\d+\.\d+\.\d+$/.test(s.latest_version))return ''
 const match=/^https:\/\/github\.com\/[\w-]+\/[\w.-]+\/releases\/tag\/([\w.+-]+)$/.exec(s.latest_url)
 return match&&match[1]===s.latest_version?s.latest_url:''
})
const heading=computed(()=>{
 const s=status.value
 if(offline.value)return working.value?'Reconnecting to DeployCP':'Update status unavailable'
 if(!s)return 'Loading update status…'
 if(starting.value)return 'Starting update'
 if(active.value)return s.state==='queued'?'Update queued':'Updating DeployCP'
 if(s.is_dev)return 'Development build'
 if(!enabled.value)return 'Release checks disabled'
 if(job.value==='check')return 'Checking for updates…'
 if(problem.value)return problem.value
 if(needsReview.value)return s.queue_expired?'Update did not start':'Update needs attention'
 if(available.value)return 'Update available'
 if(!s.last_checked_at||!s.latest_version)return 'No release check yet'
 return s.latest_version===installed.value?'DeployCP is up to date':'No newer release available'
})
const guidance=computed(()=>{
 const s=status.value
 if(offline.value)return working.value?'The panel may be restarting. Reconnecting automatically.':'Waiting for the panel. Retry to refresh the status.'
 if(!s)return ''
 if(starting.value)return 'Waiting for the updater to report its status.'
 if(active.value){
   if(s.message&&!['Preparing update','Waiting for updater to start',s.phase].includes(s.message))return s.message
   return s.state==='queued'?'Waiting for the updater to start.':'The panel may briefly disconnect during the restart.'
 }
 if(s.is_dev)return 'Live updates are disabled in development mode.'
 if(!enabled.value)return 'Configure a release repository to enable updates.'
 if(problem.value)return 'Check for updates again before installing.'
 if(needsReview.value)return 'Review the last update result and installation log below.'
 if(!s.last_checked_at||!s.latest_version)return 'Check for updates to compare this installation with the latest release.'
 return ''
})
const steps=['Download','Verify','Install','Configure services','Health checks']
const progress=computed(()=>offline.value||starting.value||status.value?.state==='queued'?null:status.value?.progress??null)
const stage=computed(()=>[24,46,60,88].filter(n=>(progress.value||0)>=n).length)
function timestamp(value:string){
 // Preserve the panel's UTC offset.
 return value.replace('T',' ').replace(/(?:\.\d+)?(Z|[+-]\d\d:\d\d)$/,(_,zone)=>zone==='Z'?' UTC':' UTC'+zone)
}
function relative(value:string){
 const elapsed=Math.floor((now.value-Date.parse(value))/1000)
 if(!Number.isFinite(elapsed))return value
 if(elapsed<60)return 'just now'
 if(elapsed<3600)return Math.floor(elapsed/60)+' min ago'
 if(elapsed<86400)return Math.floor(elapsed/3600)+' h ago'
 return value.split('T')[0]
}
const failureDetail=computed(()=>{
 const s=status.value
 if(!s||s.queue_expired)return ''
 const phase=s.phase?.replace(/^Stopped during (?=\w+ing )/,'Stopped while ')
 return [phase,s.message!=='Update failed'?s.message:''].filter(Boolean).join(' · ')
})
function recoveryHint(s:Status){
 if(s.queue_expired)return 'The updater did not start. Check the host service and retry.'
 const text=s.log||''
 if(/no space left on device/i.test(text))return 'Free disk space on the host before retrying.'
 if(/verification failure|computed checksum did not match|(?:signature|checksum|channel|key)[^\n]*(?:invalid|fail|mismatch)|(?:invalid|failed)[^\n]*(?:signature|checksum)/i.test(text))return 'Check the release source and signing keys. Keep verification enabled.'
 if(/could not resolve|failed to connect|couldn't connect|connection timed out/i.test(text))return 'Check DNS and outbound HTTPS access to the release repository.'
 if(/readiness check failed|verify-host|\[FAIL\]/i.test(text))return 'Review the host health checks and service status before retrying.'
 return 'Review the installation log before retrying.'
}

let timer:number,failures=0,previousRun='',startTime=0
function schedule(delay:number){
 clearTimeout(timer)
 if(!document.hidden&&!confirming.value)timer=window.setTimeout(()=>refresh(),delay)
}
function setStatus(next:Status,withLog:boolean){
 if(!next?.display_version||!['idle','queued','running','failed','success'].includes(next.state))throw Error('Invalid update status')
 const run=[next.started_at,next.target_version,next.state,next.queue_expired].join('/')
 if(starting.value){
   // The worker can take a moment to publish its first status file.
   if(run===previousRun){
     if(Date.now()-startTime<30000)return
     tell({kind:'warning',title:'The update start could not be confirmed.',hint:'Check the host service and update status before retrying.'})
     problem.value='Update start unconfirmed'
   }
   starting.value=false
 }
 const follow=!terminal.value||terminal.value.scrollHeight-terminal.value.clientHeight-terminal.value.scrollTop<20
 const wasActive=active.value
 const changed=run!==previousRun
 status.value=next
 previousRun=run
 // Compact polls omit the log. Keep the specific advice for the same run.
 if(failed.value&&(changed||withLog))hint.value=recoveryHint(next)
 if(changed&&failed.value)expanded.value=true
 if(changed&&active.value)problem.value=''
 if(changed&&wasActive&&next.state==='success')tell({kind:'success',title:'Update completed.'})
 if(withLog&&focusLog){
   focusLog=false
   nextTick(()=>document.getElementById('installation-log')?.scrollIntoView({block:'center'}))
 }
 if(withLog&&follow)nextTick(()=>{if(terminal.value)terminal.value.scrollTop=terminal.value.scrollHeight})
}
async function refresh(action:'status'|'check'|'install'='status'){
 if(job.value||confirming.value)return
 if(action!=='status'&&(working.value||!enabled.value||offline.value))return
 if(action==='install'&&(!available.value||problem.value))return
 clearTimeout(timer)
 job.value=action
 const withLog=expanded.value
 let retryLog=false
 try{
   if(action==='install'){
     expanded.value=false
     starting.value=true
     nextTick(()=>headingEl.value?.focus({preventScroll:true}))
     startTime=Date.now()
     const result=await request<{ok:boolean}>('/updates/install',{method:'POST',body:new URLSearchParams({target:status.value!.latest_version}),signal:AbortSignal.timeout(60000)})
     if(result?.ok!==true)throw Error('Update status unconfirmed')
   }else{
     const check=action==='check'
     const next=await request<Status>('/updates/'+action+(withLog?'':'?compact=1'),check?{method:'POST',signal:AbortSignal.timeout(60000)}:{})
     setStatus(next,withLog)
     if(check){
       problem.value=''
       tell({kind:'success',title:'Release check completed.'})
     }
     retryLog=expanded.value&&!withLog
   }
   failures=0
   offline.value=false
 }catch(e){
   if(e instanceof ResponseError&&(e.status===401||e.details?.login)){
     location.assign('/login')
     return
   }
   if(action==='check'){
     problem.value='Release check failed'
     report(e)
   }else if(action==='install'&&e instanceof ResponseError&&e.status>=400&&e.status<500){
     starting.value=false
     problem.value='Update could not start'
     report(e)
   }else{
     offline.value=true
     failures++
     // A transient poll failure has an inline status that clears on recovery.
     if(e instanceof ResponseError&&e.status===403&&failures===1)report(e)
   }
 }finally{
   now.value=Date.now()
   job.value=''
   schedule(offline.value?Math.min(15000,3000*failures):retryLog?0:starting.value?1500:working.value?4000:60000)
 }
}
// Keep the shared server-rendered controls and their selected dates on reopen.
const exportForm=document.getElementById('update-export')
function mountExport(el:unknown){
 if(el instanceof HTMLElement && exportForm){
   el.append(exportForm)
   exportForm.hidden=false
 }
}
function openLogLink(){
 focusLog=location.hash==='#installation-log'
 if(focusLog)logs(true)
}
function logs(open:boolean){
 if(!open&&location.hash==='#installation-log')history.replaceState(history.state,'',location.pathname+location.search)
 expanded.value=open
 if(open)refresh()
}
function confirm(open:boolean){
 if(open&&job.value)return
 confirming.value=open
 if(open)clearTimeout(timer)
 else schedule(60000)
}
async function copy(){
 try{
   await navigator.clipboard.writeText(status.value!.log)
   tell({kind:'success',title:'Installation log copied.'})
 }catch{tell({kind:'error',title:'Clipboard unavailable.',hint:'Select and copy the log manually.'})}
}
function visibility(){
 if(document.hidden)clearTimeout(timer)
 else refresh()
}
function restored(e:PageTransitionEvent){
 if(!e.persisted)return
 confirming.value=false
 visibility()
}
onMounted(()=>{
 document.addEventListener('visibilitychange',visibility)
 window.addEventListener('pageshow',restored)
 window.addEventListener('hashchange',openLogLink)
 refresh()
})
onUnmounted(()=>{
 clearTimeout(timer)
 document.removeEventListener('visibilitychange',visibility)
 window.removeEventListener('pageshow',restored)
 window.removeEventListener('hashchange',openLogLink)
})
</script>

<template>
 <TooltipProvider :delay-duration="300">
  <div class="up">
   <section class="up-card">
    <div class="up-overview">
     <div class="up-heading" role="status">
      <span class="up-symbol" :class="{problem:warning}">
       <Icon :name="warning?'alert-circle':working||job==='check'?'refresh-cw':available?'arrow-up-circle':enabled&&status?.last_checked_at?'check-circle':'package'"/>
      </span>
      <div><h2 ref="headingEl" tabindex="-1">{{heading}}</h2><p v-if="guidance">{{guidance}}</p></div>
     </div>
     <button v-if="offline" class="btn" :aria-disabled="!!job" @click="refresh()"><Icon name="refresh-cw"/>Retry connection</button>
     <button v-else-if="enabled&&!working" class="btn" :class="{'btn-primary':!available||problem}" :aria-disabled="!!job" @click="refresh('check')">
      <Icon name="refresh-cw"/>{{job==='check'?'Checking…':'Check for updates'}}
     </button>
    </div>
    <div class="up-release">
     <div class="up-versions">
      <div><span>Installed</span><strong>{{installed}}</strong></div>
      <template v-if="status&&(working||enabled&&installed!==status.latest_version)">
       <Icon name="arrow-right"/>
       <div><span>{{working?'Target':'Latest release'}}</span>
        <strong :class="{accent:available&&!problem}">{{working&&!starting?status.target_version||'Pending':status.latest_version||'Unknown'}}</strong>
       </div>
      </template>
     </div>
     <AlertDialogRoot v-if="available&&!working&&!offline&&!problem" :open="confirming" @update:open="confirm">
      <AlertDialogTrigger class="btn btn-primary" :aria-disabled="!!job"><Icon name="download"/>Install update</AlertDialogTrigger>
      <AlertDialogPortal>
       <AlertDialogOverlay class="pm-shade pm-alert-shade"/>
       <AlertDialogContent class="pm-dialog pm-alert">
        <AlertDialogTitle>Update DeployCP to {{status?.latest_version}}?</AlertDialogTitle>
        <AlertDialogDescription>DeployCP will verify the package, update {{installed}} to {{status?.latest_version}} and restart the panel. The panel will briefly be unavailable. Managed services may also restart.</AlertDialogDescription>
        <a v-if="notes" :href="notes" class="up-notes" target="_blank" rel="noopener noreferrer">View release notes <Icon name="external-link"/></a>
        <div class="confirm-modal-actions up-confirm-actions">
         <AlertDialogCancel class="btn">Cancel</AlertDialogCancel>
         <AlertDialogAction class="btn btn-primary" @click="confirm(false);refresh('install')">Install update</AlertDialogAction>
        </div>
       </AlertDialogContent>
      </AlertDialogPortal>
     </AlertDialogRoot>
    </div>
    <div v-if="working" class="up-work">
     <div class="up-row">
      <strong aria-live="polite">{{offline?'Waiting for the panel':starting?'Waiting for status':status?.phase}}</strong>
      <span v-if="progress!==null">Estimated {{progress}}%</span>
     </div>
     <ProgressRoot class="up-progress" aria-label="Estimated installation progress" :model-value="progress" :max="100">
      <ProgressIndicator :style="{width:progress===null?'35%':progress+'%'}"/>
     </ProgressRoot>
     <ol v-if="progress!==null" aria-label="Installation stages">
      <li v-for="(label,i) in steps" :key="label" :class="{accent:i<=stage}" :aria-current="i===stage?'step':undefined">
       <Icon :name="i<stage?'check-circle':i===stage?'loader':'circle'"/>{{label}}
      </li>
     </ol>
     <p v-if="status?.started_at&&!starting">{{status.state==='queued'?'Queued':'Started'}} <time :datetime="status.started_at" :title="status.started_at">{{relative(status.started_at)}}</time></p>
    </div>
    <div v-if="enabled&&!working" class="up-row up-foot">
     <span v-if="status?.last_checked_at">Last checked
      <PlatformHint :label="status.last_checked_at"><time tabindex="0" :datetime="status.last_checked_at">{{relative(status.last_checked_at)}}</time></PlatformHint>
     </span>
     <span v-else>Never checked</span>
     <a v-if="notes" :href="notes" class="up-notes" target="_blank" rel="noopener noreferrer">View release notes <Icon name="external-link"/></a>
    </div>
   </section>
   <section v-if="status&&!starting&&(working||failed||status.state==='success'||status.has_log||status.log)" class="up-card">
    <div v-if="!working" class="up-result">
     <h3 v-if="status.state==='idle'">Update result unavailable</h3>
     <div v-else class="up-row">
      <h3><Icon :name="failed?'alert-circle':'check-circle'" :class="failed?'problem':'accent'"/>
       {{status.queue_expired?'Update queue expired':failed?'Last update failed':'Last update completed'}}<span v-if="status.target_version">{{status.target_version}}</span>
      </h3>
      <time v-if="status.finished_at" :datetime="status.finished_at" :title="timestamp(status.finished_at)">{{expanded?timestamp(status.finished_at):relative(status.finished_at)}}</time>
     </div>
     <template v-if="failed">
      <p v-if="failureDetail">{{failureDetail}}</p>
      <p>{{hint}}</p>
     </template>
     <p v-else-if="status.message&&status.message!=='Update completed'">{{status.message}}</p>
     <p v-if="status.started_at&&expanded">{{status.queue_expired?'Queued':'Started'}} <time :datetime="status.started_at">{{timestamp(status.started_at)}}</time></p>
    </div>
    <CollapsibleRoot :open="expanded" @update:open="logs">
     <div class="up-row up-log-head" id="installation-log">
      <CollapsibleTrigger><Icon :name="expanded?'chevron-down':'chevron-right'"/>Installation log</CollapsibleTrigger>
      <button v-if="expanded&&status.log" class="btn btn-ghost" @click="copy"><Icon name="copy"/>Copy log</button>
     </div>
     <CollapsibleContent>
      <div v-if="status.log" class="up-download">
       <p>Only the latest installation log is retained.</p>
       <div :ref="mountExport"></div>
      </div>
      <pre ref="terminal" tabindex="0" aria-label="Installation log">{{status.log||(job?'Loading log…':'No log output available.')}}</pre>
     </CollapsibleContent>
    </CollapsibleRoot>
   </section>
   <p v-else-if="status&&expanded" role="status">No installation log is available.</p>
  </div>
 </TooltipProvider>
</template>

<style>
.up{container:up / inline-size;display:grid;gap:18px;font-size:13px;line-height:1.55}
.up-download{margin:8px 0}
.up-download .log-export{margin-top:8px;border:1px solid var(--line);border-radius:8px}
.up-card{min-width:0;border:1px solid var(--line);border-radius:14px;background:var(--surface);overflow-wrap:anywhere}
.up-row,.up-heading,.up-overview,.up-release,.up-versions,.up-work ol,.up-work li,.up-result h3,.up-log-head button,.up-notes{display:flex;align-items:center;gap:9px}
.up-row,.up-overview,.up-release,.up-work ol{justify-content:space-between;flex-wrap:wrap}
.up-overview,.up-release,.up-result,.up-work{padding:22px 24px}
.up-overview{gap:18px}
.up-heading{gap:14px;flex:1 1 310px}
.up-symbol{display:grid;place-items:center;width:42px;height:42px;flex:none;border-radius:12px;background:var(--faint);color:var(--accent)}
.up-symbol svg{width:22px;height:22px}
.up button[aria-disabled=true]{cursor:wait}
.up h2{font-size:18px;font-weight:600;letter-spacing:-.03em}
.up p,.up-row,.up-work ol,.up-versions span{color:var(--muted)}
.up p{margin-top:4px;max-width:68ch}
.up-release{padding-top:6px;gap:20px}
.up-versions{gap:28px}
.up-versions>div{display:grid;min-width:0;gap:4px}
.up-versions>svg{flex:none;color:var(--quiet)}
.up-versions strong{font:600 25px/1.25 var(--font);letter-spacing:-.035em}
.up-versions span,.up-foot,.up time,.up-work ol{font-size:12px}
.up .accent,.up-notes{color:var(--accent)}
.up .problem{color:var(--rose)}
.up-symbol.problem{background:color-mix(in srgb,var(--rose) 10%,transparent)}
.up-foot,.up-work,.up-result+div{border-top:1px solid var(--rule)}
.up-foot{padding:14px 24px}
.up-notes{display:inline-flex;gap:6px;font-weight:550}
.up-notes:hover{text-decoration:underline}
.up :is(button,a,time,pre):focus-visible{outline:2px solid var(--accent);outline-offset:3px}
.up time[tabindex]{text-decoration:underline dotted var(--line);text-underline-offset:4px}
.up-work{background:var(--inset);border-radius:0 0 14px 14px}
.up-work strong,.up-log-head button,.up-result h3{color:var(--text);font-weight:550}
.up-work ol{padding:0;list-style:none;margin:0}
.up-work li{gap:6px}
.up-work [aria-current]{font-weight:600}
.up svg,.up-notes svg{flex:none}
.up button svg,.up-work li svg,.up-notes svg{width:16px;height:16px}
.up-notes svg{width:14px;height:14px}
.up-result h3{flex-wrap:wrap}
.up-result h3 svg{width:19px;height:19px}
.up-result h3 span{font-size:13px;color:var(--muted);font-weight:500}
.pm-dialog .up-confirm-actions{margin-top:18px}
.up-progress{height:6px;background:var(--line);border-radius:5px;overflow:hidden;margin:14px 0}
.up-progress>div{background:var(--accent);height:100%;border-radius:inherit}
@media(prefers-reduced-motion:no-preference){
 .up-progress[data-state=indeterminate]>div{animation:up-shift 1.2s ease-in-out alternate infinite}
 @keyframes up-shift{to{transform:translateX(186%)}}
}
.up-result h3{font-size:15px}
.up-log-head{padding:8px 24px}
.up-log-head button{min-height:36px}
.up pre{margin:0;max-height:340px;overflow:auto;padding:16px 24px;background:var(--inset);border-top:1px solid var(--rule);border-radius:0 0 14px 14px;font:12px/1.65 var(--mono);white-space:pre-wrap;overflow-wrap:anywhere}
.up pre:focus-visible{outline-offset:-3px}
@container up (max-width:660px){
 .up-work ol{align-items:start;flex-direction:column}
 .up-overview,.up-result,.up-work{padding:17px}
 .up-release{padding:0 17px 18px}
 .up-versions{gap:15px}
 .up-versions strong{font-size:21px}
 .up-foot,.up-log-head{padding-inline:17px}
 .up-heading{align-items:start}
 .up-overview .btn,.up-release .btn{width:100%;justify-content:center}
}
</style>
