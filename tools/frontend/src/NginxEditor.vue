<script setup lang="ts">
import {ref,watch,computed,nextTick,onUnmounted} from 'vue'
import {TabsRoot,TabsList,TabsTrigger,TabsContent} from 'reka-ui'
import type * as Monaco from 'monaco-editor'
import {request,dark} from './client'
import {timeZone} from './timezone'

const props=defineProps<{data:{id:string,kind:string}}>()
const basic=document.getElementById('ng-basic')!
const vBasic={mounted:(el:HTMLElement)=>el.append(basic)}
const fields=Array.from(document.querySelectorAll<HTMLInputElement|HTMLTextAreaElement>('.pm-nginx [name=client_max_body_size],#site-directives'))
const sections=['Basic','Advanced','History']
const tab=ref('Basic'),busy=ref(''),error=ref(''),tested=ref(''),draft=ref(''),expanded=ref(false)
const host=ref<HTMLElement>(),plain=ref(true)
type Revision={Text:string,Actor:number,At:string}
type State={ok?:boolean,RoutesPaused:boolean,Text:string,Config:string,Version:string,History:Revision[]|null}
const state=ref<State>()
const dirty=computed(()=>state.value && draft.value!==state.value.Text)
const examples=computed(()=>[
 'gzip on;\ngzip_comp_level 5;\ngzip_vary on;',
 'add_header Access-Control-Allow-Origin https://app.example.com;',
 props.data.kind==='proxy'?'location /stream/ {\n  proxy_pass @app;\n  proxy_buffering off;\n  proxy_read_timeout 120s;\n}':props.data.kind==='php'?'fastcgi_read_timeout 120s;\nfastcgi_buffering off;':'location /assets/ {\n  expires 7d;\n}'
])
let editor:Monaco.editor.IStandaloneCodeEditor|undefined
const amd=window as Window & {require?:(deps:string[],ready:()=>void,fail:()=>void)=>void,monaco?:typeof Monaco}
const ask=(msg:string,cta:string)=>window.panel.ask?.(msg,{title:'Nginx configuration',cta})??window.confirm(msg)
function revisionTime(item:Revision){
 return item.Actor?'Admin #'+item.Actor+' · '+new Date(item.At).toLocaleString(undefined,{timeZone}):'Original settings'
}
function replace(text:string){
 draft.value=text
 if(editor && editor.getValue()!==text)editor.setValue(text)
}
async function start(){
 await nextTick()
 if(!host.value || editor || !amd.require)return
 amd.require(['vs/editor/editor.main'],()=>{
  if(!host.value||editor)return
  const m=amd.monaco
  if(!m){plain.value=true;return}
  if(!m.languages.getLanguages().some(l=>l.id==='dcp-nginx')){
   m.languages.register({id:'dcp-nginx'})
   m.languages.setMonarchTokensProvider('dcp-nginx',{tokenizer:{root:[
    [/^\s*[a-z_]+/,'keyword'],[/@[a-z]+/,'type'],[/\b\d+[KMGshd]?\b/,'number'],[/[{};]/,'delimiter']
   ]}})
  }
  editor=m.editor.create(host.value,{value:draft.value,language:'dcp-nginx',readOnly:!!busy.value,ariaLabel:'Editable site rules',theme:dark.value?'vs-dark':'vs',
    padding:{top:10,bottom:10},fontFamily:getComputedStyle(document.body).fontFamily,fontSize:13,automaticLayout:true,wordWrap:'on',minimap:{enabled:false},scrollBeyondLastLine:false,tabSize:2})
  editor.onDidChangeModelContent(()=>draft.value=editor!.getValue())
  editor.addCommand(m.KeyMod.CtrlCmd|m.KeyCode.KeyS,()=>run('test'))
  plain.value=false
  nextTick(()=>editor?.layout())
 },()=>{plain.value=true})
}
watch(dark,val=>{if(editor)amd.monaco?.editor.setTheme(val?'vs-dark':'vs')})
watch(draft,()=>{tested.value='';error.value=''},{flush:'sync'})
watch(tab,t=>{
 if(t!=='Basic' && !state.value && !busy.value)run('view')
})
// Retry and the first successful read must both initialize the editor.
watch([tab,state],()=>{if(tab.value==='Advanced'&&state.value)start()})
function protectDraft(e:Event){
 if(!dirty.value&&!busy.value)return
 e.preventDefault()
 tab.value='Advanced'
 error.value=busy.value?'Wait for the current Nginx operation to finish.':'Save or discard the Advanced draft before submitting Basic settings.'
}
const forms=fields.map(f=>f.form).filter((f):f is HTMLFormElement=>!!f)
forms.forEach(f=>f.addEventListener('submit',protectDraft,true))
function leave(e:BeforeUnloadEvent){if(dirty.value){e.preventDefault();e.returnValue=true}}
window.addEventListener('beforeunload',leave)
onUnmounted(()=>{
 window.removeEventListener('beforeunload',leave)
 forms.forEach(f=>f.removeEventListener('submit',protectDraft,true))
 editor?.dispose()
})
async function reset(text:string){
 if(!busy.value && await ask('Replace the editor draft? The active configuration stays unchanged until you save and reload.','Replace draft')){
  replace(text);tab.value='Advanced'
 }
}
async function run(action:'view'|'test'|'save'){
 if(busy.value || action!=='view' && !state.value)return
 if(action==='save' && (!dirty.value || !tested.value))return
 if(action==='save' && fields.some(f=>f.value!==f.defaultValue)){
  error.value='Save or discard pending Basic rules and upload limit changes first.'
  return
 }
 const submitted=draft.value
 busy.value=action;error.value=''
 editor?.updateOptions({readOnly:true})
 try{
  if(action==='save'&&!await ask('Apply the tested rules to this platform and gracefully reload Nginx?','Save & reload'))return
  if(draft.value!==submitted)return
  const body=new URLSearchParams({vhost_action:action})
  if(state.value){body.set('draft',submitted);body.set('revision',state.value.Version)}
  const response=await request<State>('/websites/'+props.data.id+'/manage/vhost',{method:'POST',body})
  if(action!=='save'&&(typeof response.Config!=='string'||!response.Config.trim()))throw Error('Could not verify the Nginx preview. Test the configuration again.')
  if(action==='view'){
   if(typeof response.Text!=='string'||!response.Version||response.History!=null&&!Array.isArray(response.History))throw Error('Configuration unavailable.')
   state.value=response;replace(response.Text)
  }else if(action==='test'){
   if(draft.value===submitted)tested.value=response.Config
  }else{
   if(response.ok!==true)throw Error('Could not confirm the reload. Check the active configuration before retrying.')
   // Another draft can cancel this reload. Keep the leave guard for later edits.
   if(state.value){
     state.value.Text=submitted
     state.value.Config=tested.value
   }
   tested.value=''
   location.reload()
  }
 }catch(e){tested.value='';error.value=(e as Error).message}
 finally{busy.value='';editor?.updateOptions({readOnly:false})}
}
</script>
<template>
 <TabsRoot v-model="tab" :unmount-on-hide="false" class="ng-tools">
  <TabsList class="pm-subnav" aria-label="Nginx configuration">
   <TabsTrigger v-for="s in sections" :value="s" :key="s">{{s}}{{s==='Advanced'&&dirty?' •':''}}</TabsTrigger>
  </TabsList>
  <TabsContent value="Basic"><div v-basic/></TabsContent>
  <div v-if="tab!=='Basic'&&!state" class="pa-note">
   <span v-if="busy">Reading platform configuration…</span>
   <button v-else class="pm-link" @click="run('view')">Retry</button>
  </div>
  <TabsContent value="Advanced">
   <template v-if="state">
    <p class="pa-note">Edit one rule per line. DeployCP manages domains, certificates, access rules and upstreams. Test to preview the generated file.</p>
    <p v-if="state.RoutesPaused" class="pm-warning-text">Maintenance or an inactive upstream can hide location rules in the preview. They take effect when the site is serving traffic.</p>
    <details class="ng-samples">
     <summary>Advanced examples</summary>
     <p v-if="data.kind==='proxy'"><code>@app</code> uses this platform’s upstream. Location rules activate when the application is attached.</p>
     <p v-else-if="data.kind==='static'">Use location caching or the Basic asset cache, not both.</p>
     <p>Choose an example to append it to the draft. Replace the example origin with your trusted HTTPS origin.</p>
     <button v-for="s in examples" :key="s" :disabled="!!busy" @click="replace(draft.trimEnd()+'\n'+s)">{{s}}</button>
    </details>
    <div class="pa-head">
     <strong>Site rules</strong>
     <div class="pa-actions">
      <button class="pm-link" v-if="!plain" @click="expanded=!expanded">{{expanded?'Collapse':'Expand'}}</button>
      <button class="pm-link" v-if="dirty" :disabled="!!busy" @click="replace(state.Text)">Discard draft</button>
     </div>
    </div>
    <div class="ng-pair" :class="{wide:expanded}">
     <div>
      <div ref="host" v-show="!plain" class="ng-code"></div>
      <textarea v-if="plain" v-model="draft" :readonly="!!busy" @keydown.ctrl.s.prevent="run('test')" @keydown.meta.s.prevent="run('test')" spellcheck="false" aria-label="Editable site rules" class="field ng-code"/>
     </div>
     <div class="ng-output">
      <strong>{{tested?'Tested preview':'Current configuration'}} · Read-only</strong>
      <pre tabindex="0">{{tested||state.Config}}</pre>
     </div>
    </div>
    <details v-if="tested&&dirty" class="ng-samples">
     <summary>Compare changes</summary>
     <div class="ng-pair">
      <div><strong>Current rules</strong><pre>{{state.Text}}</pre></div>
      <div><strong>Proposed rules</strong><pre>{{draft}}</pre></div>
     </div>
    </details>
    <div class="pa-head cfg-footer">
     <button class="pm-link" :disabled="!!busy" @click="reset('client_max_body_size 5M;')">Reset to default</button>
     <div class="pa-actions">
      <button class="btn" :disabled="!!busy" @click="run('test')">{{busy==='test'?'Testing…':'Test config'}}</button>
      <button class="btn btn-primary" :disabled="!!busy||!dirty||!tested" @click="run('save')">{{busy==='save'?'Saving…':'Save & reload'}}</button>
     </div>
    </div>
    <p class="pa-note" role="status">{{tested?'Test passed. Review the preview before saving.':dirty?'Unsaved changes · Test again before applying.':'No pending changes'}}</p>
   </template>
  </TabsContent>
  <TabsContent value="History">
   <p class="pa-note">Up to five previous versions are kept. Restore a version to Advanced to test it before applying.</p>
   <p v-if="state&&!state.History?.length">No previous versions yet.</p>
   <details v-for="(item,index) in state?.History" :key="index" class="ng-samples">
    <summary>{{revisionTime(item)}}</summary>
    <div class="ng-pair">
     <div><strong>Previous rules</strong><pre>{{item.Text}}</pre></div>
     <div><strong>Current rules</strong><pre>{{state?.Text}}</pre></div>
    </div>
    <button class="btn" :disabled="!!busy" @click="reset(item.Text)">Restore to editor</button>
   </details>
  </TabsContent>
  <p class="pm-editor-error" role="alert" v-if="tab!=='Basic'&&error">{{error}}</p>
 </TabsRoot>
</template>
