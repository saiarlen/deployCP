import {request,type Notice} from './request'
import './base.css'

const feedback=document.getElementById('dc-feedback')!
let expiry:number
function tell(n:Notice){
  clearTimeout(expiry)
  const box=document.createElement('div')
  box.className='notice '+n.kind
  box.setAttribute('role',n.kind==='error'?'alert':'status')
  const icon=document.createElement('i')
  icon.dataset.lucide=n.kind==='success'?'circle-check':'info'
  const message=document.createElement('div')
  const title=document.createElement('b')
  title.className='notice-message'
  title.textContent=n.title
  message.append(title)
  if(n.hint)message.append(Object.assign(document.createElement('p'),{textContent:n.hint}))
  if(n.reference||n.code&&n.code!=='CHECK_INPUT')message.append(Object.assign(document.createElement('small'),{textContent:[n.code,n.reference&&'Reference '+n.reference].filter(Boolean).join(' · ')}))
  const close=document.createElement('button')
  close.type='button'
  close.className='plain'
  close.setAttribute('aria-label','Dismiss notification')
  close.innerHTML='<i data-lucide="x"></i>'
  close.onclick=()=>box.remove()
  box.append(icon,message,close)
  feedback.classList.add('dc')
  feedback.replaceChildren(box)
  window.lucide?.createIcons()
  if(n.kind==='success')expiry=window.setTimeout(()=>box.remove(),4000)
}
Object.assign(window,{panel:{request,tell}})
const flash=document.querySelector<HTMLElement>('[data-flash]')
if(flash){
  const {kind,title,code,hint,reference}=flash.dataset
  tell({kind:(kind||'info') as Notice['kind'],title:title||flash.dataset.flash||'',code,hint,reference})
  flash.remove()
}
window.lucide?.createIcons()
