<script setup lang="ts">
import {RadioGroupRoot,RadioGroupItem} from 'reka-ui'
import {options,accent,theme,preference,preferenceStatus,saving} from './client'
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
    <RadioGroupRoot class="row swatches" aria-label="Accent color" :model-value="accent" :aria-busy="saving" @update:model-value="v=>preference('accent',String(v))">
      <RadioGroupItem v-for="name in options" :key="name" :value="name" :title="name" :aria-label="name" :aria-disabled="saving" :style="{background:'var(--'+name+')'}"><Icon v-if="accent===name" name="check"/></RadioGroupItem>
      <p>{{accent}}</p>
    </RadioGroupRoot>
   </div>
  </div>
 </div>
</section>
</template>
