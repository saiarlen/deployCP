<script setup lang="ts">
import {options,accent,theme,preference,saving} from './client'
</script>
<template>
<section class="dc">
 <div class="card formcard">
  <div><h2>Appearance</h2><p>Choose how DeployCP looks for your account.</p></div>
  <div class="fields">
   <div>Theme
    <div class="choices">
      <button type="button" v-for="(t,i) in ['light','dark','system']" :disabled="saving" :aria-pressed="theme===t" :key="t" @click="preference('theme',t)">
       <span :class="'mock mock'+i"><i></i><b></b></span>
       <span class="row"><Icon :name="['sun','moon','monitor'][i]"/>{{t}}<Icon class="theme-check" v-if="theme===t" name="check"/></span>
      </button>
    </div>
   </div>
   <div>Accent color
    <div class="row swatches">
      <button type="button" v-for="name in options" :key="name" :title="name" :aria-label="name" :aria-pressed="accent===name" :disabled="saving" @click="preference('accent',name)" :style="{background:'var(--'+name+')'}"><Icon name="check" v-if="accent===name"/></button><p>{{accent}}</p>
    </div>
   </div>
  </div>
 </div>
</section>
</template>
