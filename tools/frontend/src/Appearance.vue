<script setup lang="ts">
import {computed,ref,watch} from 'vue'
import {RadioGroupRoot,RadioGroupItem} from 'reka-ui'
import {options,accent,theme,preference,preferenceStatus,saving,isHex} from './client'

const draft=ref(isHex(accent.value)?accent.value:'#2857dd')
const color=computed(()=>'#'+draft.value.trim().replace(/^#/,'').toLowerCase())
const valid=computed(()=>isHex(color.value))
watch(accent,value=>{if(isHex(value))draft.value=value})
function applyCustom(){
 if(valid.value&&color.value!==accent.value.toLowerCase())preference('accent',color.value)
}
</script>
<template>
<section class="dc">
 <div class="card formcard">
  <div><h2>Appearance</h2><p>Choose how DeployCP looks for your account.</p>
   <p role="status" class="pref-saved">{{saving?'Saving…':preferenceStatus}}</p>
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
     <RadioGroupRoot class="row swatches" aria-label="Accent color" :model-value="accent" :aria-busy="saving" @update:model-value="v=>preference('accent',String(v))">
       <RadioGroupItem v-for="name in options" :key="name" :value="name" :title="name" :aria-label="name" :aria-disabled="saving" :style="{background:'var(--'+name+')'}"><Icon v-if="accent===name" name="check"/></RadioGroupItem>
       <p>{{isHex(accent)?'Custom':accent}}</p>
     </RadioGroupRoot>
     <form class="custom-accent" @submit.prevent="applyCustom">
      <div class="accent-field">
       <input type="color" aria-label="Choose custom accent" title="Choose custom accent" :value="valid?color:'#2857dd'" :disabled="saving"
         @input="draft=($event.target as HTMLInputElement).value">
       <input type="text" aria-label="Accent hex code" autocomplete="off" spellcheck="false" placeholder="#2857DD" v-model="draft"
         :disabled="saving" :aria-invalid="!valid" aria-describedby="accent-hint">
      </div>
      <button type="submit" :disabled="saving||!valid||color===accent.toLowerCase()">Apply</button>
     </form>
    </div>
    <p id="accent-hint" :class="{'accent-error':!valid}" aria-live="polite">{{valid?'Custom colors adjust for contrast in light and dark modes.':'Enter six hex digits, for example #2857DD.'}}</p>
   </div>
  </div>
 </div>
</section>
</template>
<style scoped>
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
