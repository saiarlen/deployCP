<script setup lang="ts">
import {ToastProvider,ToastRoot,ToastTitle,ToastDescription,ToastClose,ToastViewport} from 'reka-ui'
import {admin,dismiss,notices} from './client'

function jobs(){window.dispatchEvent(new Event('dc-jobs'))}
function runtimeLogs(){return document.querySelector('[data-panel=runtime] a[href="#runtime-logs"]')&&document.getElementById('log-file')}
</script>
<template>
 <div class="dc">
  <ToastProvider>
   <ToastRoot v-for="n in notices" :key="n.id" :class="['notice',n.kind]"
     :type="n.kind==='error'?'foreground':'background'"
     :duration="n.kind==='success'?4000:n.kind==='info'?6000:0" @update:open="open=>!open&&dismiss(n.id)">
    <Icon :name="n.kind==='success'?'circle-check':'info'"/>
    <div>
     <ToastTitle class="notice-message">{{n.title}}</ToastTitle>
     <p v-if="n.resource">{{n.resource}}</p>
     <ToastDescription v-if="n.hint" as="p">{{n.hint}}</ToastDescription>
     <small v-if="n.code||n.reference">{{n.code}}<template v-if="n.reference"> · Reference {{n.reference}}</template></small>
     <button v-if="n.action==='jobs'&&admin" type="button" class="notice-link" @click="jobs">Recent jobs</button>
     <a v-else-if="n.action==='runtime-logs'&&runtimeLogs()" href="#runtime-logs" class="notice-link">View runtime logs</a>
     <a v-else-if="n.code==='ENROLLMENT_REQUIRED'" href="/profile#two-factor" class="notice-link">Set up two-factor authentication</a>
     <a v-else-if="n.code==='SIGN_IN'" href="/login" class="notice-link">Sign in</a>
    </div>
    <ToastClose type="button" aria-label="Dismiss notification" class="plain"><Icon name="x"/></ToastClose>
   </ToastRoot>
   <ToastViewport class="notice-stack"/>
  </ToastProvider>
 </div>
</template>
