<script setup lang="ts">
import {computed,ref,watchEffect} from 'vue'
import {RadioGroupRoot,RadioGroupItem} from 'reka-ui'
import {config,dark,isHex,panelAccent,panelColor,personalAccent,saving} from './client'

const {data}=defineProps<{data:DOMStringMap}>()
const icons=JSON.parse(data.icons||'[]') as {ID:string;Label:string;Path:string}[]
const name=ref(config.logoName||'')
const logo=ref(config.logoId||'bolt')
const separateIcon=ref(config.favicon||'')
const follow=ref(!separateIcon.value)
const favicon=computed(()=>follow.value?'':separateIcon.value||logo.value)
const edited=computed(()=>name.value!==(config.logoName||'')||logo.value!==(config.logoId||'bolt')||favicon.value!==(config.favicon||''))
const mark=computed(()=>icons.find(i=>i.ID===logo.value))
const tabIcon=computed(()=>icons.find(i=>i.ID===favicon.value)||mark.value)
// The logo previews the shared color even when this admin uses a personal one.
const previewColor=computed(()=>{
 if(!personalAccent.value)return 'var(--accent)'
 if(!isHex(panelAccent.value))return 'var(--'+panelAccent.value+')'
 return dark.value?'var(--custom-dark)':'var(--custom-light)'
})
const groups=computed(()=>follow.value?['Logo icon']:['Logo icon','Favicon'])
const field=ref<HTMLInputElement>()
// Match the server's printable Unicode code points. HTML maxlength counts UTF-16 units.
const nameError=computed(()=>{
 if(/[^\p{L}\p{M}\p{N}\p{P}\p{S} ]/u.test(name.value))return 'Use printable characters and regular spaces.'
 return Array.from(name.value.trim()).length>32?'Use up to 32 characters.':''
})
watchEffect(()=>field.value?.setCustomValidity(nameError.value))
function toggleFollow(){
 follow.value=!follow.value
 if(!follow.value&&!separateIcon.value)separateIcon.value=logo.value
}
function reset(){
 name.value=''
 logo.value='bolt'
 separateIcon.value=''
 follow.value=true
}
</script>

<template>
 <section id="panel-branding" class="dc">
  <form class="card formcard" action="/settings/branding" method="post" :data-unsaved="edited?'':undefined">
   <input type="hidden" name="_csrf" :value="config.token">
   <input type="hidden" name="logo" :value="logo">
   <input type="hidden" name="favicon" :value="favicon">
   <div class="brand-intro">
    <h2>Panel branding</h2>
    <p>Set the logo for everyone on the sidebar and sign-in screens. Page titles and copyright stay the same.</p>
    <div class="brand-preview" aria-label="Branding preview">
     <div class="brand-tab">
      <svg width="16" height="16" viewBox="0 0 64 64" aria-hidden="true">
       <rect width="64" height="64" rx="16" :fill="panelColor"/>
       <path transform="translate(8 8) scale(1.5)" fill="white" fill-rule="evenodd" :d="tabIcon?.Path"/>
      </svg>
      <span>Settings - {{config.name}}</span>
     </div>
     <div class="brand-wordmark" :style="personalAccent?data.panelVars:undefined">
      <svg :style="{color:previewColor}" width="26" height="28" viewBox="0 0 32 32" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" :d="mark?.Path"/></svg>
      <span>{{name.trim()||config.name}}</span>
     </div>
    </div>
   </div>
   <div class="fields">
    <div>
     <label>Logo name
      <input ref="field" type="text" name="logo_name" autocomplete="off" :placeholder="config.name" v-model="name"
        :aria-invalid="!!nameError" :aria-describedby="nameError?'brand-name-error':undefined">
     </label>
     <p v-if="nameError" id="brand-name-error" role="alert">{{nameError}}</p>
    </div>
    <div v-for="(label,i) in groups" :key="label">
     {{label}}
     <RadioGroupRoot class="brand-icons" :aria-label="label" :model-value="i?favicon:logo"
       @update:model-value="value=>{if(i)separateIcon=String(value);else logo=String(value)}">
      <RadioGroupItem v-for="icon in icons" :key="icon.ID" :value="icon.ID" :aria-label="icon.Label" :title="icon.Label">
       <svg width="22" height="22" viewBox="0 0 32 32" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" :d="icon.Path"/></svg>
      </RadioGroupItem>
     </RadioGroupRoot>
     <label v-if="!i" class="brand-follow">
      <input type="checkbox" :checked="follow" @change="toggleFollow">Use the logo icon as the favicon
     </label>
    </div>
    <div class="row brand-actions">
     <button type="button" class="plain" @click="reset">Restore defaults</button>
     <button class="primary" type="submit" :disabled="saving">Save branding</button>
    </div>
   </div>
  </form>
 </section>
</template>

<style scoped>
#panel-branding{margin-top:20px;scroll-margin-top:90px}
#brand-name-error{color:var(--rose)}
.brand-intro{min-width:0;max-width:340px}
.brand-preview{margin-top:18px;border:1px solid var(--line);background:var(--inset);border-radius:10px;overflow:hidden;max-width:290px}
.brand-tab,.brand-wordmark{display:flex;gap:8px;align-items:center;background:var(--surface)}
.brand-tab{margin:10px 12px 0;width:70%;padding:8px 10px;border-radius:8px 8px 0 0;color:var(--sub);font-size:12px}
.brand-wordmark{padding:18px;font-size:21px;font-weight:680;letter-spacing:-.05em}
.brand-wordmark svg,.brand-tab svg{flex:none}
.brand-preview span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.fields{container-type:inline-size}
.brand-icons{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));gap:8px;margin-top:8px}
@container (min-width:570px){.brand-icons{grid-template-columns:repeat(12,minmax(0,1fr))}}
@container (max-width:270px){.brand-icons{grid-template-columns:repeat(4,minmax(0,1fr))}}
.brand-icons button{padding:0;color:var(--sub);height:42px}
.brand-icons button[aria-checked=true]{color:var(--accent);background:var(--faint);border-color:var(--accent);box-shadow:inset 0 0 0 1px var(--accent)}
.fields label.brand-follow{display:flex;align-items:center;margin-top:14px;cursor:pointer}
.brand-follow input{width:16px;height:16px;accent-color:var(--accent);padding:0;margin:0}
.brand-actions{flex-wrap:wrap;justify-content:space-between}
.brand-actions .primary:hover:not(:disabled){background:var(--accent-hover);color:var(--on);filter:none}
.brand-actions .plain{padding-inline:0;color:var(--sub)}
</style>
