<script setup lang="ts">
import {computed,ref,watch} from 'vue'
import {RadioGroupRoot,RadioGroupItem} from 'reka-ui'
import {options,accent,panelAccent,personalAccent,theme,dark,preference,preferenceStatus,saving,isHex} from './client'

const props=defineProps<{panel?:boolean}>()
const selected=computed(()=>props.panel?panelAccent.value:accent.value)
const draft=ref('')
const savedColor=ref('')
const color=computed(()=>'#'+draft.value.trim().replace(/^#/,'').toLowerCase())
const valid=computed(()=>isHex(color.value))
const edited=computed(()=>color.value!==savedColor.value)
function syncColor(keepDraft=false){
 const value=selected.value
 savedColor.value=isHex(value)?value:getComputedStyle(document.body).getPropertyValue('--'+value).trim()
 if(!keepDraft)draft.value=savedColor.value
}
watch(selected,()=>syncColor(),{immediate:true,flush:'post'})
// Keep a work in progress, but compare it against the new theme's swatch.
watch(dark,()=>syncColor(edited.value),{flush:'post'})
function applyCustom(){
 if(valid.value&&edited.value)preference('accent',color.value,props.panel)
}
</script>
<template>
<section class="dc">
 <div class="card formcard">
  <div><h2>Appearance</h2><p v-if="panel">Theme is personal. The accent applies to sign-in and all accounts using the panel default.</p>
   <p v-else>Choose a theme and accent for your account.</p>
   <template v-if="personalAccent">
    <p v-if="panel">Your profile has a personal accent. Saving a panel color will reset it.</p>
    <button type="button" class="reset-accent" :disabled="saving" @click="preference('accent','default')">Use panel default</button>
   </template>
   <p role="status" class="pref-saved">{{saving?'Saving…':edited&&preferenceStatus==='Saved'?'':preferenceStatus}}</p>
  </div>
  <div class="fields">
   <div>Theme
    <RadioGroupRoot class="choices" aria-label="Theme" :model-value="theme" :aria-busy="saving" @update:model-value="v=>preference('theme',String(v))">
      <RadioGroupItem v-for="(t,i) in ['light','dark','system']" :key="t" :value="t" :aria-label="t" :aria-disabled="saving">
       <span :class="'mock mock'+i"><i></i><b></b></span>
       <span class="row"><Icon :name="['sun','moon','monitor'][i]"/>{{t}}<Icon class="theme-check" v-if="theme===t" name="check"/></span>
      </RadioGroupItem>
    </RadioGroupRoot>
   </div>
   <div>Accent color
    <div class="accent-controls">
     <RadioGroupRoot class="row swatches" aria-label="Accent color" :model-value="selected" :aria-busy="saving" @update:model-value="v=>preference('accent',String(v),panel)">
       <RadioGroupItem v-for="name in options" @click="name===selected&&syncColor()" :key="name" :value="name" :title="name" :aria-label="name" :aria-disabled="saving" :style="{background:'var(--'+name+')'}"><Icon v-if="selected===name" name="check"/></RadioGroupItem>
       <p>{{isHex(selected)?'Custom':selected}}</p>
     </RadioGroupRoot>
     <form class="custom-accent" :data-unsaved="edited?'':undefined" @input="preferenceStatus=''" @submit.prevent="applyCustom">
      <div class="accent-field">
       <input type="color" aria-label="Choose custom accent" title="Choose custom accent" :value="valid?color:savedColor" :disabled="saving"
         @input="draft=($event.target as HTMLInputElement).value">
       <input type="text" aria-label="Accent hex code" autocomplete="off" spellcheck="false" placeholder="#2857DD" v-model="draft"
         :disabled="saving" :aria-invalid="!valid" aria-describedby="accent-hint">
      </div>
      <button type="submit" :disabled="saving||!valid||!edited">Apply</button>
     </form>
    </div>
    <p id="accent-hint" :class="{'accent-error':!valid}" aria-live="polite">{{!valid?'Enter six hex digits, for example #2857DD.':edited?'Select Apply to save this color.':'Custom colors adjust for contrast in light and dark modes.'}}</p>
   </div>
  </div>
 </div>
</section>
</template>
<style scoped>
.reset-accent{margin-top:10px}
.accent-controls,.custom-accent,.accent-field{display:flex;align-items:center}
.accent-controls{margin-top:10px;gap:15px 24px;flex-wrap:wrap}
.accent-controls .swatches{margin:0}
.custom-accent{gap:8px}
.accent-field{border-radius:8px;border:1px solid var(--line);background:var(--inset);padding:4px 8px;gap:8px}
.accent-field input{margin:0;padding:0;border:0;background:transparent;border-radius:4px}
.accent-field input[type=color]{width:25px;height:25px;cursor:pointer}
.accent-field input::-webkit-color-swatch-wrapper{padding:0}
.accent-field input::-webkit-color-swatch{border-radius:5px;border:1px solid var(--line)}
.accent-field input::-moz-color-swatch{border-radius:5px;border:1px solid var(--line)}
.accent-field input[type=text]{width:76px;text-transform:uppercase;font-variant-numeric:tabular-nums}
.custom-accent button:not(:disabled){color:var(--accent)}
#accent-hint{font-size:12px;margin-top:10px}
#accent-hint.accent-error{color:var(--rose)}
</style>
