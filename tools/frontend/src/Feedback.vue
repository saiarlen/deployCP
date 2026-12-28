<script setup lang="ts">
import {notice} from './client'
</script>
<template>
<div v-if="notice" class="dc">
 <div :class="['notice',notice.kind]" :role="notice.kind==='error'?'alert':'status'">
  <Icon :name="notice.kind==='success'?'circle-check':'info'"/>
  <div><b class="notice-message">{{notice.title}}</b><p v-if="notice.hint">{{notice.hint}}</p>
  <small v-if="notice.reference">{{notice.code}} · Reference {{notice.reference}}</small></div>
  <button type="button" aria-label="Dismiss notification" class="plain" @click="notice=undefined"><Icon name="x"/></button>
 </div>
</div>
</template>
