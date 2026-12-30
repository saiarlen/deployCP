<script setup lang="ts">
import {onMounted,ref,shallowRef,nextTick} from 'vue'
const modal=ref<HTMLDialogElement>(),input=ref<HTMLInputElement>(),cancel=ref<HTMLButtonElement>()
const title=ref(''),message=ref(''),cta=ref(''),expected=ref(''),typed=ref('')
const active=shallowRef<HTMLFormElement>()
let button:HTMLElement|null=null
let pending=false
const enhanced=ref(false)
function confirm(){
  const form=active.value
  if(!form || expected.value!==typed.value)return
  const field=form.elements.namedItem('confirm_database') ?? form.elements.namedItem('confirm_domain')
  if(expected.value && field instanceof HTMLInputElement)field.value=typed.value
  modal.value?.close()
  form.dataset.confirmBypassed='true'
  try{form.requestSubmit(button?.isConnected?button:undefined)}finally{delete form.dataset.confirmBypassed}
}
onMounted(()=>{
  document.addEventListener('submit',(event)=>{
    const form=event.target
    if(event.defaultPrevented||!(form instanceof HTMLFormElement)||form.method!=='post'||form.dataset.confirm==='false'||form.dataset.confirmBypassed==='true')return
    const trigger=event.submitter
    const label=(trigger?.dataset.confirmLabel||trigger?.textContent||'').replace(/\s+/g,' ').trim()
    const action=(form.getAttribute('action')||'').toLowerCase()
    const reason=action.match(/\/(delete|manage\/delete-app|actions\/stop|actions\/disable)(?:$|[/?#])/)
    if(!trigger?.dataset.confirmMessage&&!form.matches('[data-confirm],[data-confirm-message]')&&!reason&&
      form.querySelector<HTMLInputElement>('input[name=enabled]')?.value.toLowerCase()!=='false'&&
      !/(delete|remove|disable|stop|destroy|terminate|purge|revoke)/i.test(label))return
    event.preventDefault()
    if(modal.value?.open||pending)return
    const hints:Record<string,string>={'delete':'Delete this item? This action cannot be undone.',
      'manage/delete-app':'Delete the linked runtime and service? This cannot be undone.',
      'actions/stop':'Stop this service now?','actions/disable':'Disable autostart for this service?'}
    enhanced.value=!!window.panel.ask
    active.value=form;button=trigger
    title.value=form.dataset.confirmTitle||'Confirm action'
    cta.value=form.dataset.confirmCta||label||'Confirm'
    message.value=form.dataset.confirmOverride||trigger?.dataset.confirmMessage||form.dataset.confirmMessage||hints[reason?.[1]||'']||
      (label?'Are you sure you want to '+label.toLowerCase()+'?':'Continue with this action?')
    if(form.matches('.pg-delete')){
      const policy=form.querySelector<HTMLSelectElement>('select[name=backups]')?.value
      if(policy==='delete')message.value+=' Existing platform backups will also be deleted.'
      if(policy==='final')message.value+=' A final file backup must succeed first.'
      if(policy==='keep')message.value+=' Existing platform backups will stay on the server.'
    }
    expected.value=(form.dataset.confirmInputMatch||'').trim()
    typed.value=''
    if(window.panel.ask){
      pending=true
      window.panel.ask(message.value,{title:title.value,cta:cta.value,expected:expected.value,
        label:form.dataset.confirmInputLabel,hint:form.dataset.confirmInputHint}).then(ok=>{
        pending=false
        if(ok&&form.isConnected&&(!trigger||(trigger.isConnected&&!trigger.matches(':disabled')))){
          typed.value=expected.value
          confirm()
        }
        active.value=undefined
      })
      return
    }
    nextTick(()=>{modal.value?.showModal();(expected.value?input.value:cancel.value)?.focus()})
  })
  document.body.dataset.confirmReady='true'
})
</script>
<template>
<dialog v-if="active && !enhanced" ref="modal" id="action-confirm-modal" aria-labelledby="confirm-modal-title" aria-describedby="confirm-modal-message" @close="active=undefined">
 <h2 id="confirm-modal-title">{{title}}</h2>
 <p id="confirm-modal-message">{{message}}</p>
 <div v-if="expected">
  <label for="confirm-modal-input">{{active?.dataset.confirmInputLabel||'Type '+expected+' to confirm'}}</label>
  <input class="field" id="confirm-modal-input" ref="input" v-model="typed" autocomplete="off" spellcheck="false">
  <p>{{active?.dataset.confirmInputHint||'Confirmation is case-sensitive.'}}</p>
 </div>
 <div class="confirm-modal-actions">
  <button ref="cancel" type="button" class="btn" data-confirm-cancel @click="modal?.close()">Cancel</button>
  <button type="button" class="btn btn-danger" id="confirm-modal-submit" :disabled="typed!==expected" @click="confirm">{{cta}}</button>
 </div>
</dialog>
</template>
