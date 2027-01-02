// Use the browser's leave prompt for document navigation (including Back).
// Same-document tabs keep their original forms, so they need no prompt.
// Never serialize drafts or retain a second copy of credentials.
export function protectDrafts(){
 const watched=[
   'form[action="/settings/general"]','form[action^="/settings/security"]','form[data-user-form]',
   'form[action="/services"]','.fw-editor form','form[action="/settings/firewall/ssh-protection"]',
   '#profile-details-form','#profile-password-form','#sa-form','#pg-directory',
   '[data-panel=security] form','#varnish-policy'
 ].join(',')
 const edited=new Set<HTMLFormElement>()
 function track(event:Event){
   const field=event.target
   if(!(field instanceof HTMLElement))return
   const form=field.closest<HTMLFormElement>('form')
   if(form?.matches(watched))edited.add(form)
 }
 function changed(form:HTMLFormElement){
   if(!form.isConnected)return false
   return Array.from(form.elements).some(field=>{
     if(field.matches(':disabled')||!field.getAttribute('name'))return false
     if(field instanceof HTMLSelectElement){
       if(!field.options.length)return false
       if(field.multiple)return Array.from(field.options).some(option=>option.selected!==option.defaultSelected)
       const index=Array.from(field.options).findIndex(option=>option.defaultSelected)
       return field.selectedIndex!==Math.max(0,index)
     }
     if(field instanceof HTMLTextAreaElement)return field.value!==field.defaultValue
     if(!(field instanceof HTMLInputElement)||field.type==='hidden')return false
     if(field.name==='create_kind'&&form.id==='sa-form')return false
     return ['checkbox','radio'].includes(field.type)?field.checked!==field.defaultChecked:field.value!==field.defaultValue
   })
 }
 document.addEventListener('input',track)
 document.addEventListener('change',track)
 // Confirmations and validation can cancel a submit. Only exempt the actual
 // navigating form, and only during this submission.
 let pending:SubmitEvent|null=null
 window.addEventListener('submit',event=>{
   const form=event.target
   pending=form instanceof HTMLFormElement&&form.method==='post'&&(!form.target||form.target==='_self')?event:null
 })
 // Navigation may start after a timer tick. Consume the exemption once,
 // or drop it on the next interaction if the browser stayed on the page.
 for(const name of ['pointerdown','keydown','input','pageshow']){
   window.addEventListener(name,()=>{pending=null},true)
 }
 window.addEventListener('beforeunload',event=>{
   const submitting=pending&&!pending.defaultPrevented&&pending.target instanceof HTMLFormElement?pending.target:null
   pending=null
   // Basic Nginx presets and editor commands also change values without
   // typing. The two save buttons already confirm discarding sibling edits.
   const nginx='.pm-nginx [name=client_max_body_size],#site-directives'
   const dirty=(!submitting?.closest('.pm-nginx')&&
     Array.from(document.querySelectorAll<HTMLInputElement|HTMLTextAreaElement>(nginx)).some(f=>f.value!==f.defaultValue))||
     [...edited].some(form=>form!==submitting&&changed(form))||
     Array.from(document.querySelectorAll('form[data-unsaved]')).some(form=>form!==submitting)||
     // Runtime POSTs have their own confirmation for changes in sibling forms.
     (!submitting?.closest('[data-panel="runtime"]')&&document.querySelector('form[data-rt-dirty]'))
   if(dirty){
     event.preventDefault()
     event.returnValue=true
   }
 })
}
