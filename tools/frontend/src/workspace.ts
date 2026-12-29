// Loaded only after sign-in. Keep the native version fields as the form's
// source of truth for submission, disabled runtimes and form resets.
import {createApp,h,ref,type Component} from 'vue'
import PanelSelect from './PanelSelect.vue'
export {default as Shell} from './Shell.vue'
export {default as Platforms} from './Platforms.vue'

export function enhanceVersions(icon:Component){
  for(const field of document.querySelectorAll<HTMLSelectElement>('#sa-form select')){
    const label=field.labels![0]
    const id=field.id+'-picker'
    const options=Object.fromEntries(Array.from(field.options,o=>[o.value,o.text]))
    const value=ref(field.value)
    const slot=document.createElement('div')
    field.after(slot)
    const app=createApp(()=>h(PanelSelect,{
      id,label:label.textContent!.trim(),required:field.required,options,modelValue:value.value,
      'onUpdate:modelValue':(v:string)=>{
        field.value=v
        field.dispatchEvent(new Event('input',{bubbles:true}))
        field.dispatchEvent(new Event('change',{bubbles:true}))
      }
    }))
    app.config.idPrefix=id
    app.component('Icon',icon).mount(slot)
    field.hidden=true
    label.htmlFor=id
    field.addEventListener('change',()=>value.value=field.value)
    field.form!.addEventListener('reset',()=>value.value=field.options[0].value)
  }
}

export {default as DockerWorkspace} from './DockerWorkspace.vue'
export {default as DockerDatabase} from './DockerDatabase.vue'
export {default as Management} from './Management.vue'
