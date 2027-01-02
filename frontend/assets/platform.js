// Shared web and standalone runtime controls. Keep the original POST forms.
document.addEventListener('DOMContentLoaded',()=>{
  const one=(sel,root=document)=>root.querySelector(sel);
  const all=(sel,root=document)=>Array.from(root.querySelectorAll(sel));
  const show=(element,on)=>{if(element) element.style.display=on?'':'none'};
  function openDialog(dialog){
    const event=new CustomEvent('platform-dialog',{cancelable:true,detail:dialog});
    if(document.dispatchEvent(event))dialog.showModal();
  }
  for(const b of all('[data-close-dialog]'))b.onclick=()=>b.closest('dialog')?.close();
  const validPublicFolder=path=>!path||/^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*(\/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*)*$/.test(path);
  const directory=one('#pg-directory');
  if(directory){
    const field=directory.elements.root_subpath,preview=one('#pg-preview');
    const save=one('[type=submit]',directory),reset=one('[type=reset]',directory);
    function updatePath(){
      const managed=directory.dataset.managed==='yes';
      let path=field.value.trim();
      if(!managed){
        // Legacy sites clean the suffix relative to htdocs before saving.
        const parts=[];
        for(const part of path.split('/')){
          if(part==='..')parts.pop();
          else if(part && part!=='.')parts.push(part);
        }
        path=parts.join('/');
      }
      const changed=path!==field.defaultValue;
      const valid=!managed||validPublicFolder(path);
      const message=valid?'':'Use a relative folder such as build/public. Avoid spaces, hidden folders and leading or trailing slashes.';
      field.setCustomValidity(message);
      field.setAttribute('aria-invalid',String(!valid));
      reset.hidden=field.readOnly||field.value===field.defaultValue;
      save.disabled=field.readOnly||!changed||!valid;
      preview.classList.toggle('pg-error',!valid);
      preview.textContent=message||(changed?'After saving: '+directory.dataset.base+(path?'/'+path:''):'');
    }
    field.addEventListener('input',updatePath);
    directory.addEventListener('reset',()=>{
      field.value=field.defaultValue;
      updatePath();
      field.focus();
    });
    directory.addEventListener('submit',e=>{
      updatePath();
      if(save.disabled)e.preventDefault();
    });
    updatePath();
  }
  for(const button of all('[data-pa-open]')){
    const dialog=document.getElementById(button.dataset.paOpen);
    button.onclick=()=>openDialog(dialog);
  }
  for(const dialog of all('[data-panel=ssl] dialog')){
    dialog.addEventListener('close',()=>{
      one('form',dialog)?.reset();
      one('[name=domain]',dialog)?.dispatchEvent(new Event('input'));
    });
  }
  const domain=one('#pa-alias input[name=domain]');
  if(domain){
    const domains=all('[data-domain]').map(el=>el.textContent.toLowerCase());
    const dnsName=/^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$/;
    const full=all('form[data-alias]').length>=64;
    domain.oninput=()=>{
      const value=domain.value.trim().toLowerCase();
      const error=full?'Remove an alias before adding another. Each platform supports 64 aliases.':
        domain.value&&(value.length>120||!dnsName.test(value))?'Enter a full domain such as www.example.com, up to 120 characters.':
        domains.includes(value)?'This domain is already on this site.':'';
      domain.setCustomValidity(error);
      domain.setAttribute('aria-invalid',String(!!error));
      one('#pa-domain-error').textContent=error;
    };
  }
  const coverage=one('[data-coverage-note]');
  if(coverage){
    const states=all('[data-coverage]');
    const count=states.filter(el=>el.textContent.trim()==='Covered').length;
    coverage.textContent=count+' of '+states.length+' domains verified.'+
      (states.some(el=>el.textContent.trim()==='Unverified')?' Check the served certificate for unverified names.':'');
  }
  for(const expiry of all('[data-expiry]')){
    const remaining=Number(expiry.dataset.expiry)*1000-Date.now();
    const days=Math.ceil(remaining/86400000);
    if(days<=30){
      expiry.classList.add('pa-expiring');
      expiry.append(remaining<=0?' · Expired':' · '+days+(days===1?' day left':' days left'));
    }
  }
  for(const account of all('#pg-account,[data-panel=ssh] dialog')){

    const form=one('form',account),password=form.elements.password;
    const reveal=one('[data-reveal]',form),error=one('#pg-password-error,[data-pw-error]',form);
    const username=form.elements.username,folder=form.elements.ftp_subdir;
    const max=form.hasAttribute('data-ftp')?128:256;
    function validate(){
      if(folder){
        const path=folder.value.trim(),preview=one('[data-ftp-preview]',form);
        const message=validPublicFolder(path)?'':'Use a relative folder without spaces, hidden folders or leading slashes.';
        folder.setCustomValidity(message);
        folder.setAttribute('aria-invalid',String(!!message));
        preview.textContent=message||form.elements.home_dir.value+(path?'/'+path:'');
      }
      const value=password.value,size=new TextEncoder().encode(value).length;
      const invalid=form.dataset.managed==='yes'&&value&&(!value.trim()||size<12||size>max||/[:\r\n\0]/.test(value));
      const message=invalid?'Use 12–'+max+' bytes without colons or line breaks, or leave blank to generate a password.':'';
      password.setCustomValidity(message);
      password.setAttribute('aria-invalid',String(!!message));
      if(username)username.setCustomValidity(username.value&&!/^[a-z_][a-z0-9_-]{2,31}$/.test(username.value.trim())?'Use 3–32 lowercase letters, numbers, underscores or dashes. Start with a letter or underscore.':'');
      error.textContent=message;
    }
    function showPassword(visible){
      password.type=visible?'text':'password';
      reveal.textContent=visible?'Hide':'Show';
      reveal.setAttribute('aria-pressed',String(visible));
    }
    if(account.id==='pg-account')one('[data-pg-open]').onclick=()=>openDialog(account);
    reveal.onclick=()=>showPassword(password.type==='password');
    one('[data-generate]',form).onclick=()=>{
      password.value=generatePanelPassword();
      validate();
      password.focus();
      password.select();
    };
    validate();
    form.addEventListener('input',validate);
    form.addEventListener('submit',e=>{
      validate();
      if(!form.reportValidity())e.preventDefault();
      else showPassword(false);
    });
    account.addEventListener('close',()=>{
      form.reset();
      showPassword(false);
      validate();
    });
  }
  // Keep each database form and its CSRF token together through dialog moves.
  const engine=one('#db-engine');
  if(engine){
    const selectEngine=()=>{
      for(const form of all('[data-engine]',engine.closest('.db-fields'))){
        form.hidden=form.dataset.engine!==engine.value;
        if(form.hidden&&form.elements.password.type==='text')one('[data-reveal]',form).click();
      }
    };
    engine.onchange=selectEngine;
    selectEngine();
  }
  for(const dialog of all('.pm-databases dialog')){
    for(const form of all('form',dialog)){
      const password=form.elements.password,reveal=one('[data-reveal]',form);
      function mask(visible){
        password.type=visible?'text':'password';
        reveal.textContent=visible?'Hide':'Show';
        reveal.setAttribute('aria-pressed',String(visible));
      }
      reveal.onclick=()=>mask(password.type==='password');
      one('[data-generate]',form).onclick=()=>{
        password.value=generatePanelPassword();
        password.dispatchEvent(new Event('input',{bubbles:true}));
        password.focus();
        password.select();
      };
      form.addEventListener('submit',()=>mask(false));
      dialog.addEventListener('close',()=>{
        password.value='';
        mask(false);
        for(const field of all('[aria-invalid=true]',form)){
          field.removeAttribute('aria-invalid');
          field.classList.remove('pw-input-error');
        }
        for(const error of all('.db-field-error',form))error.remove();
      });
    }
  }
  for(const forwarding of all('[data-forwarding]')){
    const form=one('form',forwarding);
    const filter=document.createElement('input');
    filter.type='search';
    filter.className='field mt-3';
    filter.placeholder='Filter destinations';
    filter.setAttribute('aria-label',filter.placeholder);
    one('fieldset',form).before(filter);
    filter.hidden=true;
    // Searching must never submit changes to SSH permissions.
    filter.addEventListener('keydown',event=>{
      if(event.key==='Enter'&&!event.isComposing)event.preventDefault();
    });
    filter.oninput=()=>{
      for(const field of all('input[type=checkbox]',form)){
        if(!field.name||field.name==='enabled')continue;
        const label=field.closest('label');
        if(!label)continue;
        label.hidden=!label.textContent.toLowerCase().includes(filter.value.trim().toLowerCase());
        const tunnel=label.nextElementSibling;
        if(tunnel?.matches('.runtime-copy-row'))tunnel.hidden=label.hidden||!field.checked;
      }
    };
    forwarding.addEventListener('toggle',()=>{filter.value='';filter.oninput()});
  }
  // HTML number inputs accept exponent notation, but the server parses decimal integers.
  for(const field of all('.pm-cache [name=cache_lifetime],.pm-databases input[type=number]')){
    function checkInteger(){
      const valid=!field.value||/^\d+$/.test(field.value);
      const tooLarge=field.name==='db'&&Number(field.value)>2147483647;
      field.setCustomValidity(!valid?'Use digits only.':tooLarge?'Use a database number up to 2147483647.':'');
    }
    field.addEventListener('input',checkInteger);
    checkInteger();
  }
  // Presets assist entry. Only the original inputs are submitted.
  for(const row of all('[data-preset]')){
    const preset=one('select',row),field=one('input:not([type=hidden])',row);
    function syncPreset(){
      const value=field.value.toUpperCase();
      const selected=all('option',preset).some(opt=>opt.value===value)?value:'';
      if(preset.value===selected)return;
      preset.value=selected;
      preset.dispatchEvent(new Event('platform-field'));
    }
    preset.onchange=()=>{
      if(preset.value){
        field.value=preset.value;
        field.dispatchEvent(new Event('input',{bubbles:true}));
      }else requestAnimationFrame(()=>{field.focus();field.select()});
    };
    field.addEventListener('input',syncPreset);
    syncPreset();
  }
  for(const button of all('[data-expand]')){
    const area=button.closest('[data-nginx-editor],.ng-preview');
    button.onclick=()=>{
      const expanded=area.classList.toggle('ng-expanded');
      button.setAttribute('aria-pressed',String(expanded));
      button.textContent=expanded?'Collapse':'Expand';
    };
  }
  // The textarea is the only submitted field, even when Monaco is active.
  const directives=one('#site-directives');
  if(directives){
    const form=directives.form,managed=directives.name==='directives';
    const toggle=one('[data-ng-code]',form),host=one('.pm-editor',form),error=one('#ng-error',form);
    const reset=one('[data-reset]',form),draft=one('[data-ng-draft]',form),size=one('[data-ng-size]',form);
    const theme=()=>document.body.classList.contains('light-theme')?'vs':'vs-dark';
    const limit=one('.pm-nginx [name=client_max_body_size]');
    // Both forms redirect to this tab. Avoid silently losing the other draft.
    if(limit){
      form.addEventListener('submit',()=>{
        if(limit.value!==limit.defaultValue)form.dataset.confirmMessage='Save the Nginx configuration and discard the unsaved upload limit?';
        else delete form.dataset.confirmMessage;
      });
      limit.form.addEventListener('submit',()=>{
        if(directives.value!==directives.defaultValue)limit.form.dataset.confirmMessage='Save the upload limit and discard the unsaved Nginx configuration?';
        else delete limit.form.dataset.confirmMessage;
      });
    }
    const proxy=!!one('[data-proxy-rules]'),staticSite=!!one('[data-static-rules]');
    const localPath=/^\/(?:[A-Za-z0-9_-][A-Za-z0-9_.-]*\/)*[A-Za-z0-9_-][A-Za-z0-9_.-]*$/;
    const headers=new Set(['X-Content-Type-Options nosniff','X-Frame-Options DENY','X-Frame-Options SAMEORIGIN',
      'Referrer-Policy no-referrer','Referrer-Policy strict-origin-when-cross-origin']);
    let editor;
    function checkRules(value){
      // Browser form submission serializes textarea line breaks as CRLF.
      const bytes=new TextEncoder().encode(value.replaceAll('\n','\r\n')).length;
      size.textContent=bytes+' / 1024 bytes';
      if(bytes>1024)return 'Shorten the rules to 1024 bytes.';
      const keys=new Set(),routes=new Map();
      for(const [index,line] of value.split('\n').entries()){
        if(!line.trim())continue;
        const [key,arg,...rest]=line.trim().replace(/;$/,'').split(/\s+/);
        const prefix='Line '+(index+1)+'. ';
        const route=key==='redirect'||key==='rewrite';
        const name=route?'route '+arg:key==='add_header'?'header '+arg:key;
        if(!arg||rest.length!==(route||key==='add_header'?1:0))return prefix+'Use one rule and its value per line.';
        if(keys.has(name))return prefix+'Duplicate '+name+'. Keep one entry.';
        keys.add(name);
        if(route){
          const target=rest[0];
          if(!localPath.test(arg)||target!=='/'&&!localPath.test(target))return prefix+'Use exact local paths such as /old and /new.';
          if(!proxy&&/\/index\.(html|php)$/.test(arg)&&target===(arg.slice(0,arg.lastIndexOf('/'))||'/'))return prefix+'An index file cannot route to its own directory.';
          routes.set(arg,{target,prefix});
        }
        if(key==='add_header'&&!headers.has(arg+' '+rest[0]))return prefix+'Choose a supported response header and value from the examples.';
        if(['spa_fallback','asset_cache'].includes(key)&&!staticSite)return prefix+'This rule requires a static site.';
        if((key==='websocket'||key.startsWith('proxy_'))&&!proxy)return prefix+'This rule requires a proxy site.';
        if(key==='asset_cache'&&!['1h','1d','7d','30d'].includes(arg))return prefix+'Use 1h, 1d, 7d or 30d for asset_cache.';
        if(['gzip','etag','tcp_nodelay','log_not_found','spa_fallback','websocket'].includes(key)){
          if(!['on','off'].includes(arg))return prefix+'Use on or off for '+key+'.';
        }else if(['client_body_timeout','keepalive_timeout','send_timeout','proxy_read_timeout','proxy_connect_timeout','proxy_send_timeout'].includes(key)){
          if(!/^[1-9]\d?s$|^[12]\d\ds$|^300s$/.test(arg))return prefix+'Use 1s to 300s for '+key+'.';
        }else if(!route&&key!=='add_header'&&key!=='asset_cache')return prefix+'Check the supported rules for this site.';
      }
      for(const {target,prefix} of routes.values()){
        if(routes.has(target))return prefix+'Redirect and rewrite chains are not supported.';
      }
      return '';
    }
    function sync(){
      reset.hidden=directives.value===directives.defaultValue;
      draft.textContent=reset.hidden?'':'Unsaved changes';
      error.textContent=managed?checkRules(directives.value):'';
      directives.setCustomValidity(error.textContent);
      directives.setAttribute('aria-invalid',String(!!error.textContent));
    }
    function replace(value){
      if(host.hidden){
        directives.value=value;
        directives.focus();
        directives.setSelectionRange(value.length,value.length);
        sync();
      }else{
        editor.setValue(value);
        const end=editor.getModel().getFullModelRange().getEndPosition();
        editor.setPosition(end);
        editor.revealPosition(end);
        editor.focus();
      }
    }
    reset.onclick=()=>replace(directives.defaultValue);
    for(const button of all('.ng-examples button')){
      button.onclick=()=>replace(directives.value+(directives.value&&!directives.value.endsWith('\n')?'\n':'')+button.textContent);
    }
    directives.addEventListener('input',sync);
    directives.addEventListener('invalid',e=>{if(!host.hidden){e.preventDefault();editor.focus()}});
    sync();
    function flip(){
      host.hidden=!host.hidden;
      directives.hidden=!host.hidden;
      toggle.textContent=host.hidden?'Open code editor':'Use plain text';
      toggle.disabled=false;
      if(host.hidden)directives.focus();
      else {editor.setValue(directives.value);editor.layout();editor.focus()}
    }
    toggle.hidden=!window.require;
    toggle.onclick=()=>{
      if(editor)return flip();
      toggle.disabled=true;
      window.require(['vs/editor/editor.main'],()=>{
        editor=monaco.editor.create(host,{language:'plaintext',theme:theme(),automaticLayout:true,
          fontSize:13,fontFamily:getComputedStyle(document.body).fontFamily,wordWrap:'on',minimap:{enabled:false},scrollBeyondLastLine:false,ariaLabel:one('label',form).textContent});
        editor.onDidChangeModelContent(()=>{directives.value=editor.getValue();sync()});
        addEventListener('dc-theme',()=>monaco.editor.setTheme(theme()));
        flip();
      },()=>{window.panel.tell({kind:'error',title:'Editor unavailable. Continue in the text field.'});toggle.disabled=false});
    };
  }
  const tabs=all('#manage-tabs .manage-tab');
  const panels=all('.manage-panel');
  // Keep the active tool in place so editors, selections and portalled dialogs survive resizing.
  let fullscreenButton=null;
  function setFullscreen(button){
    const toggle=button||fullscreenButton;
    fullscreenButton=button;
    document.body.classList.toggle('pm-fullscreen',!!button);
    toggle.setAttribute('aria-pressed',String(!!button));
    toggle.textContent=button?'Exit fullscreen':'Fullscreen';
  }
  for(const button of all('[data-pm-fullscreen]')){
    button.hidden=false;
    button.onclick=()=>setFullscreen(fullscreenButton?null:button);
  }
  window.addEventListener('keydown',e=>{
    if(e.key!=='Escape'||!fullscreenButton||e.defaultPrevented||e.repeat)return;
    if(all('dialog[open],[role="dialog"],[role="alertdialog"],#fm-context,[role="listbox"],[role="menu"]').some(el=>el.getClientRects().length)||
       one('#fm-editor-overlay')?.getClientRects().length)return;
    const button=fullscreenButton;
    setFullscreen(null);
    button.focus({preventScroll:true});
  });
  // Only register destinations actually rendered for this platform and role.
  const destinations=new Map();
  // Old bookmarks and pre-upgrade domain actions use #domains.
  if(one('[data-panel=ssl]'))destinations.set('domains','ssl');
  if(one('[data-panel=runtime] a[href="#runtime-logs"]')&&one('#log-file'))destinations.set('runtime-logs','logs');
  // The server renders only the sections available to this platform and user.
  // Keep the same tablist, focus and history on desktop and touch screens.
  const strip=one('#manage-tabs');
  const [previous,next]=all('.pm-nav .pm-scroll');
  function updateScroll(){
    previous.disabled=strip.scrollLeft<=1;
    next.disabled=strip.scrollLeft+strip.clientWidth>=strip.scrollWidth-1;
  }
  function sizeTabs(){
    // Compare with the whole row so the arrows never cause their own overflow.
    // The selected label can also change the row width without a resize.
    if(!strip.clientWidth)return;
    previous.hidden=next.hidden=strip.scrollWidth<=strip.parentElement.clientWidth;
    const active=one('.manage-tab-active',strip);
    const rect=active.getBoundingClientRect(),bounds=strip.getBoundingClientRect();
    // Leave a little room at a clipped edge so the fade never masks the selected label.
    if(rect.left<bounds.left+12)strip.scrollLeft+=rect.left-bounds.left-12;
    else if(rect.right>bounds.right-12)strip.scrollLeft+=rect.right-bounds.right+12;
    updateScroll();
  }
  strip.addEventListener('scroll',updateScroll,{passive:true});
  previous.onclick=()=>strip.scrollBy(-strip.clientWidth*.8,0);
  next.onclick=()=>strip.scrollBy(strip.clientWidth*.8,0);
  new ResizeObserver(sizeTabs).observe(strip.parentElement);
  document.fonts.ready.then(sizeTabs);
  tabs.forEach((button,i)=>button.addEventListener('keydown',e=>{
    if(e.altKey||e.ctrlKey||e.metaKey||e.shiftKey)return;
    const index={Home:0,End:tabs.length-1,ArrowLeft:(i+tabs.length-1)%tabs.length,ArrowRight:(i+1)%tabs.length}[e.key];
    if(index===undefined)return;
    e.preventDefault();
    tabs[index].focus({preventScroll:true});
    tabs[index].click();
  }));
  for(const tab of tabs){
    const key=tab.dataset.tab;
    const panel=one('[data-panel="'+key+'"]');
    tab.id='section-'+key;
    tab.setAttribute('role','tab');
    panel.id='panel-'+key;
    panel.tabIndex=0;
    panel.setAttribute('role','tabpanel');
    panel.setAttribute('aria-labelledby',tab.id);
    tab.setAttribute('aria-controls',panel.id);
  }
  for(const section of all('.manage-panel [data-section]')){
    destinations.set(section.dataset.section,section.closest('.manage-panel').dataset.panel);
  }
  document.addEventListener('platform-navigate',event=>navigate(event.detail));
  function activateTab(name){
    if(fullscreenButton)setFullscreen(null);
    const destination=name;
    name=destinations.get(name)||name;
    if(!tabs.some(tab=>tab.dataset.tab===name))name='settings';
    // A hidden modal still makes the document inert on hash navigation.
    for(const dialog of all('.manage-panel dialog[open]')){
      if(dialog.closest('.manage-panel').dataset.panel!==name)dialog.close();
    }
    for(const tab of tabs){
      const active=tab.dataset.tab===name;
      tab.classList.toggle('manage-tab-active',active);
      tab.setAttribute('aria-selected',String(active));
      tab.tabIndex=active?0:-1;
    }
    sizeTabs();
    for(const panel of panels)panel.classList.toggle('manage-panel-active',panel.dataset.panel===name);
    one('.manage-panel-active').dataset.destination=destination;
    if(name==='logs'||name==='file-manager')document.dispatchEvent(new Event(name==='logs'?'deploycp:logs':'deploycp:files'));
    document.dispatchEvent(new Event('platform-section'));
  }
  function currentSection(){
    return location.hash.slice(1)||new URLSearchParams(location.search).get('tab')||'settings';
  }
  function navigate(name){
    if(name!==currentSection())history.pushState(history.state,'','#'+name);
    activateTab(name);
    if(one('.manage-panel-active').getBoundingClientRect().top<strip.getBoundingClientRect().bottom)one('.manage-shell').scrollIntoView({block:'start'});
  }
  for(const tab of tabs)tab.addEventListener('click',()=>navigate(tab.dataset.tab));
  for(const link of all('.manage-shell a[href^="#"]')){
    const key=link.hash.slice(1);
    if(destinations.has(key)||tabs.some(tab=>tab.dataset.tab===key))link.addEventListener('click',e=>{
      if(e.metaKey||e.ctrlKey||e.shiftKey)return;
      e.preventDefault();
      navigate(key);
    });
  }
  activateTab(currentSection());
  window.addEventListener('hashchange',()=>{
    const focused=document.activeElement;
    const panel=focused?.closest('.manage-panel');
    const list=focused?.closest('.manage-shell [role=tablist]');
    activateTab(currentSection());
    // Back and Forward must move keyboard focus with the selection. Reka
    // updates nested tabs on the next microtask. Leave unrelated focus alone.
    if(panel&&!panel.classList.contains('manage-panel-active')){
      const tab=one('.manage-tab-active');
      tab.focus();
    }else if(list){
      queueMicrotask(()=>one('[aria-selected=true]',list)?.focus());
    }
  });
  document.addEventListener('click',async e=>{
    const button=e.target.closest('.manage-header-copy,.platform-copy-action');
    if(!button)return;
    const value=button.hasAttribute('data-copy-config')?one('pre',button.closest('.ng-preview')).textContent:button.dataset.copyValue;
    if(!value){window.panel?.tell({kind:'error',title:'Nothing to copy'});return}
    try{
      try{await navigator.clipboard.writeText(value)}
      catch{
        const input=document.createElement('textarea');
        input.value=value;
        input.style.position='fixed';input.style.left='-9999px';
        document.body.append(input);input.select();
        try{if(!document.execCommand('copy'))throw Error()}finally{input.remove()}
      }
      button.classList.add('is-copied');
      setTimeout(()=>button.classList.remove('is-copied'),900);
      window.panel?.tell({kind:'success',title:button.dataset.copySuccess||(button.matches('.manage-header-copy')?'Server address copied':'Copied')});
    }catch{window.panel?.tell({kind:'error',title:'Could not copy. Select the text and copy it manually.'})}
  });
  for(const port of all('[data-redis-port]')){
    const form=port.form,host=one('[name=host]',form);
    const sync=()=>{
      const local=['','localhost','127.0.0.1','::1'].includes(host.value.trim().toLowerCase());
      port.placeholder=local?'Automatic (6380+)':'6379';
      const database=one('[name=db]',form);
      if(local)database.max='255';else database.removeAttribute('max');
      const password=one('[name=password]',form);
      one('[type=submit]',form).textContent=local?'Create Redis instance':'Save connection';
      password.required=local;
      password.placeholder=local?'Required':'Optional';
      for(const field of [database,password]){
        if(field.hasAttribute('aria-invalid')||field.value)field.dispatchEvent(new Event('input',{bubbles:true}));
      }
      one('[data-redis-help]',form).textContent=local?'Local instances use an available port from 6380 and a private DB number from 0 to 255.':'External connections default to port 6379. A used DB number advances to the next free number.';
    };
    host.addEventListener('input',sync);sync();
  }
  // A draft in another tab can cancel a native form navigation after submit.
  // Also restore a page that the browser brings back from its history cache.
  function onNavigationCancelled(restore){
    const controller=new AbortController();
    const options={signal:controller.signal};
    function reset(){controller.abort();restore()}
    window.addEventListener('pageshow',reset,options);
    if(window.navigation)window.navigation.addEventListener('navigateerror',reset,options);
    else window.addEventListener('beforeunload',event=>{
      if(event.defaultPrevented)setTimeout(reset,0);
    },options);
  }
  // Run after document-level confirmations, regardless of mount order.
  window.addEventListener('submit',event=>{
    const form=event.target;
    if(event.defaultPrevented||!form.matches('form[data-runtime-loading]'))return;
    const button=event.submitter||one('[type=submit]',form);
    if(!button)return;
    const contents=Array.from(button.childNodes);
    const controls=Array.from(form.elements).filter(control=>control.type==='submit'&&!control.disabled);
    if(form.closest('.pm-runtime')){
      form.dataset.busy='true';
      const toggle=form.previousElementSibling?.querySelector('[role=switch]');
      if(toggle&&!toggle.disabled)controls.push(toggle);
    }
    const field=button.name?document.createElement('input'):null;
    if(field){
      Object.assign(field,{type:'hidden',name:button.name,value:button.value});
      form.append(field);
    }
    button.textContent=button.dataset.loadingLabel||form.dataset.loadingLabel||'Working…';
    for(const control of controls)control.disabled=true;
    onNavigationCancelled(()=>{
      delete form.dataset.busy;
      field?.remove();
      button.replaceChildren(...contents);
      for(const control of controls)control.disabled=false;
    });
  });
  const policy=one('#varnish-policy');
  if(policy){
    const toggle=policy.elements.enabled,fields=one('fieldset',policy),save=one('[type=submit]',policy);
    const draft=one('[data-cache-draft]',policy);
    const view=one('[data-cache-view]',policy);
    function showSettings(open){
      fields.hidden=!open;
      view.setAttribute('aria-expanded',String(open));
      view.textContent=open?'Hide settings':'View settings';
    }
    function syncFields(){
      fields.disabled=toggle.disabled||!toggle.checked;
      view.hidden=!fields.disabled;
      showSettings(!fields.disabled);
      save.parentElement.hidden=!toggle.defaultChecked&&fields.disabled;
      document.dispatchEvent(new Event('platform-fields'));
    }
    view.onclick=()=>showSettings(fields.hidden);
    syncFields();
    function syncPolicy(){
      if(toggle.disabled)return;
      one('[data-cache-off]',policy).hidden=toggle.checked;
      save.disabled=!toggle.checked&&!toggle.defaultChecked;
      save.textContent=!toggle.checked&&toggle.defaultChecked?'Disable policy':'Save';
      const changed=all('input,textarea',fields).some(field=>field.value!==field.defaultValue);
      draft.textContent=toggle.checked!==toggle.defaultChecked?(toggle.checked?'Will enable on save':'Will disable on save'):
        toggle.checked&&changed?'Unsaved changes':'';
    }
    toggle.addEventListener('change',()=>{
      syncPolicy();
      syncFields();
    });
    fields.addEventListener('input',syncPolicy);
    const path=/^\/[a-zA-Z0-9/._-]{0,119}$/;
    for(const field of [policy.elements.excludes,policy.elements.excluded_params]){
      const paths=field.name==='excludes';
      const format=paths?path:/^[A-Za-z0-9_-]{1,60}$/;
      const note=field.nextElementSibling,help=note.textContent;
      const validate=()=>{
        const list=field.value.split(/[,\r\n]/).map(v=>v.trim()).filter(Boolean);
        const message=list.length>32?'Use up to 32 entries.':list.every(v=>format.test(v))?'':
          paths?'Start paths with /. Use letters, numbers, /, dots, underscores and dashes, up to 120 characters.':'Use up to 60 letters, numbers, underscores or dashes per name.';
        field.setCustomValidity(message);
        field.setAttribute('aria-invalid',String(!!message));
        note.textContent=message||help;
      };
      field.addEventListener('input',validate);
      validate();
    }
    for(const action of all('.pm-cache [name=cache_action]')){
      const form=action.form,purge=form.elements.purge_path;
      if(purge)purge.oninput=()=>{
        const value=purge.value.trim();
        purge.setCustomValidity(path.test(value)&&!value.includes('..')&&!value.includes('//')?'':'Use a literal path such as /news with no query string, double slashes or double dots.');
      };
      form.addEventListener('submit',()=>{
        const message=purge?'Clear '+purge.value.trim()+' and its query variants for this site and its aliases?':form.dataset.confirmMessage;
        form.dataset.confirmOverride=message+(draft.textContent?' Unsaved policy changes will be lost.':'');
      });
    }
  }
  // Match the managed IP policy. Use the browser's IPv6 parser, then check
  // network boundaries and deduplicate by address and prefix length.
  function network(value){
    const [ip,prefix,...extra]=value.split('/');
    const v6=ip.includes(':'),width=v6?128:32;
    if(extra.length||prefix!==undefined&&!/^(0|[1-9]\d{0,2})$/.test(prefix))return;
    const bits=prefix===undefined?width:Number(prefix);
    if(bits>width)return;
    let address=ip,parts;
    if(v6){
      if(!/^[a-f0-9:.]+$/i.test(ip))return;
      try{address=new URL('http://['+ip+']/').hostname.slice(1,-1)}catch{return}
      if(/^::ffff:[\da-f]+:[\da-f]+$/.test(address))return;
      const [left,right]=address.split('::').map(side=>side?side.split(':'):[]);
      parts=right?[...left,...Array(8-left.length-right.length).fill('0'),...right]:left;
      parts=parts.map(n=>parseInt(n,16));
    }else{
      parts=ip.split('.');
      if(parts.length!==4||parts.some(n=>!/^(0|[1-9]\d{0,2})$/.test(n)||Number(n)>255))return;
    }
    const size=v6?16:8;
    const aligned=parts.every((n,i)=>n%2**Math.min(size,Math.max(0,(i+1)*size-bits))===0);
    const key=address+(bits===width?'':'/'+bits);
    return {key,bits,aligned,address};
  }
  const managedRules=one('[data-panel=security][data-managed]');
  const bot=managedRules&&one('[name=bot_name]',managedRules);
  if(bot)bot.addEventListener('input',()=>{
    const valid=/^[a-zA-Z0-9_][a-zA-Z0-9_. /+-]{0,95}$/.test(bot.value.trim());
    bot.setCustomValidity(valid?'':'Use up to 96 characters. Start with a letter, digit or underscore. Spaces, dots, /, + and - are also allowed after that.');
  });
  // A switch previews a draft until its own form is saved.
  for(const form of all('[data-panel=security] form')){
    const toggle=form.elements.enabled,fields=one('[data-auth-fields]',form);
    const submit=one('[type=submit]',form);
    if(!submit||submit.matches(':disabled')||form.action.endsWith('/delete'))continue;
    const note=document.createElement('span');
    note.className='pa-draft';
    note.setAttribute('role','status');
    submit.before(note);
    function syncSecurity(){
      if(fields){
        fields.hidden=!toggle.checked;
        // A disabled password prompt must not submit credentials from a hidden draft.
        if(fields.hidden){
          for(const field of all('input',fields))field.value=field.defaultValue;
        }
        form.elements.password.disabled=fields.hidden;
        form.elements.username.required=toggle.checked;
        form.elements.password.required=toggle.checked&&fields.dataset.saved!=='yes';
        if(managedRules){
          const {username,password,whitelisted_ips:exceptions}=form.elements;
          const validName=/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$/.test(username.value.trim());
          username.setCustomValidity(toggle.checked&&username.value&&!validName?'Use up to 64 letters, numbers, underscores, dots or dashes. Start with a letter, number or underscore.':'');
          const invalidPassword=password.value&&(!password.value.trim()||new TextEncoder().encode(password.value).length>72);
          password.setCustomValidity(toggle.checked&&invalidPassword?'Enter a non-blank password of at most 72 bytes.':'');
          const addresses=exceptions.value.split(',').map(ip=>ip.trim()).filter(Boolean);
          const invalid=addresses.some(ip=>{
            const entry=network(ip);
            return !entry?.aligned||entry.address!==ip.split('/')[0];
          });
          exceptions.setCustomValidity(toggle.checked&&(addresses.length>64||invalid)?'Use up to 64 comma-separated IPs or networks in canonical form, such as 192.0.2.0/24.':'');
        }
      }
      const dirty=all('input[name],select[name],textarea[name]',form).some(field=>{
        if(field.matches(':disabled'))return false;
        if(field.type==='checkbox')return field.checked!==field.defaultChecked;
        if(field.tagName==='SELECT')return !field.selectedOptions[0]?.defaultSelected;
        return field.value!==field.defaultValue;
      });
      note.textContent=dirty?'Unsaved changes':'';
      if(toggle){
        submit.parentElement.hidden=!dirty;
        if(!toggle.checked&&toggle.defaultChecked)form.dataset.confirmMessage=fields?'Remove the password prompt for this site?':'Stop restoring visitor IPs from Cloudflare? Check your IP rules before continuing.';
        else delete form.dataset.confirmMessage;
      }
    }
    form.addEventListener('input',syncSecurity);
    form.addEventListener('change',syncSecurity);
    syncSecurity();
  }
  const ipForm = document.getElementById('site-ip-access');
  if (ipForm) {
    const mode = ipForm.elements.mode, entries = ipForm.elements.addresses;
    const add = document.getElementById('site-ip-add');
    const initial = mode.value;
    let previous = initial;
    // Keep drafts separate so an existing deny list never becomes an allowlist.
    const drafts = {public: '', block: '', allow: ''};
    function checkEntries(){
      const values=entries.value.split('\n').map(line=>line.trim()).filter(Boolean);
      const seen=new Set();
      let error='';
      if(!entries.disabled){
        if(values.length>128)error='Use at most 128 addresses or networks.';
        else if(!values.length&&entries.value)error='Enter an address or network.';
        else for(const value of values){
          const entry=network(value);
          if(!entry)error='Enter one IPv4 or IPv6 address or network per line. IPv4-mapped IPv6 addresses are unsupported.';
          else if(!entry.aligned)error='Use a network address with host bits cleared, such as 192.0.2.0/24.';
          else if(mode.value==='allow'&&entry.bits===0)error='An allow list cannot include a /0 network.';
          else if(seen.has(entry.key))error='Remove the duplicate address or network.';
          if(error)break;
          seen.add(entry.key);
        }
      }
      one('[data-ip-count]',ipForm).textContent=values.length+' / 128';
      one('#pa-ip-error').textContent=error;
      entries.setCustomValidity(error);
      entries.setAttribute('aria-invalid',String(!!error));
    }
    entries.addEventListener('input',checkEntries);
    function updateAccess() {
      drafts[previous] = entries.value;
      previous = mode.value;
      entries.value = drafts[mode.value];
      entries.disabled = mode.value === 'public';
      entries.required = !entries.disabled;
      document.getElementById('site-ip-entries').hidden = entries.disabled;
      if (add) document.getElementById('site-ip-current').hidden = mode.value !== 'allow';
      const notes = {
        public: initial === 'public' ? 'No IP restrictions. Other security rules still apply.' : 'Saving removes the current IP restrictions.',
        block: 'Listed visitors receive 403 Forbidden. Other security rules still apply.',
        allow: 'Everyone outside this list receives 403 Forbidden, including you if your IP is missing. Other security rules still apply.'
      };
      document.getElementById('site-ip-note').textContent = notes[mode.value];
      if(mode.value==='public'&&initial!=='public')ipForm.dataset.confirmMessage='Remove all IP restrictions from this site and its aliases?';
      else if(mode.value==='allow')ipForm.dataset.confirmMessage=notes.allow;
      else delete ipForm.dataset.confirmMessage;
      checkEntries();
    }
    if (add) {
      add.addEventListener('click', function () {
        const ip = add.dataset.ip;
        const lines = entries.value.trim().split(/\s+/);
        const key=network(ip)?.key;
        if (key&&!lines.some(line=>network(line)?.key===key)) entries.value = [entries.value.trim(), ip].filter(Boolean).join('\n');
        entries.dispatchEvent(new Event('input',{bubbles:true}));
        entries.focus();
      });
    }
    mode.addEventListener('change', updateAccess);
    updateAccess();
  }

  document.querySelectorAll('[data-forwarding]').forEach(function (box) {
    const form = box.querySelector('form'), status = box.querySelector('output');
    const enabled = form.elements.enabled, list = form.querySelector('fieldset');
    let version = 0;
    box.addEventListener('toggle', async function () {
      const current = ++version;
      form.hidden = true;
      list.replaceChildren(list.querySelector('legend'));
      if (!box.open) return;
      const saved=one('[data-forward-state]',box);
      saved.textContent='';
      status.textContent = 'Loading permissions…';
      try {
        const data = await window.panel.request(form.action);
        if (current !== version) return;
        if (!data.revision) throw new Error(data.error || 'Could not load forwarding permissions.');
        status.textContent = data.choices.length ? '' : data.enabled
          ? 'Destinations unavailable. You can still turn off forwarding.'
          : 'No eligible destinations. Link a local service or enable a localhost Docker relay.';
        if (data.unavailable?.length) {
          status.textContent = 'DeployCP cannot verify existing access to ' + data.unavailable.map(port => '127.0.0.1:' + port).join(', ') + '. Saving removes this access.';
        }
        saved.textContent=data.enabled?'Enabled · '+(data.choices.filter(c=>c.Selected).length+(data.unavailable?.length||0))+' allowed':'Off';
        if (!data.enabled && !data.choices.length) return;
        form.elements.revision.value = data.revision;
        enabled.checked = data.enabled;
        document.dispatchEvent(new Event('platform-fields'));
        box.querySelector('[data-reconnect]').hidden = !data.enabled;
        for (const choice of data.choices) {
          const label = document.createElement('label'), input = document.createElement('input');
          input.type = 'checkbox';
          input.name = 'destination';
          input.value = choice.Key;
          input.checked = choice.Selected;
          label.className = 'flex items-center gap-2';
          label.append(input, choice.Label + ' · 127.0.0.1:' + choice.Port);
          list.append(label);
          if (choice.Selected && form.dataset.ssh) {
            const row = document.createElement('div'), code = document.createElement('code'), copy = document.createElement('button');
            row.className = 'runtime-copy-row';
            code.textContent = form.dataset.ssh.replace(/^ssh /, 'ssh -NT -o ExitOnForwardFailure=yes -L 127.0.0.1:' + choice.Port + ':127.0.0.1:' + choice.Port + ' ');
            copy.type = 'button';
            copy.className = 'platform-copy-action';
            copy.dataset.copyValue = code.textContent;
            copy.textContent = 'Copy tunnel';
            row.append(code, copy);
            list.append(row);
            input.onchange = () => { row.hidden = !input.checked; };
          }
        }
        function syncForwarding() {
          list.disabled = !enabled.checked;
          list.hidden = !enabled.checked;
          const count=list.querySelectorAll('input:checked').length;
          const selected=one('[data-selected]',list);
          selected.textContent='· '+count+' selected'+(count>16?' (maximum 16)':'');
          selected.classList.toggle('pa-expiring',count>16);
          one('[type=search]',form).hidden=!enabled.checked||!data.choices.length;
          form.querySelector('button[type=submit]').disabled=enabled.checked&&(!count||count>16);
          if(data.enabled&&!enabled.checked)form.dataset.confirmMessage='Revoke all forwarding destinations and close existing SSH sessions for this login?';
          else if(data.unavailable?.length)form.dataset.confirmMessage=status.textContent+' Continue?';
          else delete form.dataset.confirmMessage;
        }
        form.onchange = syncForwarding;
        syncForwarding();
        form.hidden = false;
      } catch (err) {
        if (current === version) status.textContent = err.message;
      }
    });
  });
  const git=one('#git-config');
  if(git){
    const preset=git.elements.build_preset, restart=one('#restart-note');
    function deployOptions(){
      if(preset){
        git.elements.build_subdir.disabled=!preset.value;
        one('#build-note').hidden=!preset.value;
        const ci=one('#build-ci');
        if(ci)ci.hidden=!preset.value.startsWith('npm-ci-');
      }
      if(restart)restart.hidden=!git.elements.restart_after_deploy.checked;
    }
    git.addEventListener('change',deployOptions);
    deployOptions();
    const keyDialog=one('#git-import');
    const key=one('[name=deploy_key_private]',keyDialog);
    key.addEventListener('input',()=>key.setCustomValidity(key.value.trim()?'':'Enter a private key.'));
    keyDialog.addEventListener('close',()=>{
      key.value='';
      key.setCustomValidity('');
    });

    const backups=one('.platform-backups'), restoreDialog=one('#op-restore');
    const restore=restoreDialog?.querySelector('form');
    if(restore){
      const fields=restore.elements, ack=fields.confirm_data;
      const scopes=all('input[type=radio]',restore);
      function updateScope(){
        const scope=fields.scope?.value||'archive';
        const impact=one('[data-impact="'+scope+'"]',restore);
        for(const item of all('[data-impact]',restore))item.hidden=item!==impact;
        const runtimeNote=one('#restore-runtime-note',restore);
        if(runtimeNote)runtimeNote.hidden=scope==='data';
        if(ack){
          ack.checked=false;
          ack.closest('label').hidden=ack.disabled=scope==='files';
        }
        const what={files:'files',data:'data',full:'files and data',archive:'platform'}[scope];
        restore.dataset.confirmTitle='Restore '+restore.dataset.target+'?';
        restore.dataset.confirmMessage='Restore '+what+' from backup #'+fields.backup_id.value+'? '+impact.textContent+
          (scope==='archive'?'':' DeployCP creates a safety backup first.');
        one('[type=submit]',restore).textContent='Restore '+what;
      }
      for(const field of scopes)field.addEventListener('change',updateScope);
      for(const button of all('[data-restore]',backups)){
        button.onclick=()=>{
          restore.reset();
          fields.backup_id.value=button.dataset.restore;
          one('h3',restoreDialog).textContent='Restore backup #'+button.dataset.restore;
          one('#restore-target',restore).textContent=restore.dataset.target+' · '+button.dataset.created;
          if(ack){
            const filesOnly=!button.hasAttribute('data-with-data');
            one('#restore-options',restore).hidden=filesOnly;
            for(const field of scopes)field.disabled=filesOnly&&field.value!=='files';
            scopes[0].checked=true;
            scopes[0].dispatchEvent(new Event('change',{bubbles:true}));
          }else updateScope();
          openDialog(restoreDialog);
        };
      }
    }
    if(one('#git-progress')){
      git.addEventListener('submit',event=>{
        if(event.submitter?.value==='save_deploy')runJob(event,git.closest('[data-pane]'),'git.deploy','Deployment');
      });
      // The restore dialog moves into a portal. Match its actual form and wait
      // for the shared document-level confirmation to resubmit it.
      const create=one('form[action$="/backup"]',backups);
      window.addEventListener('submit',event=>{
        if(event.target===restore)runJob(event,backups,'site.restore','Restore');
        if(event.target===create)runJob(event,backups,'site.backup','Backup');
      });
    }

    async function runJob(event, section, kind, label) {
      if (event.defaultPrevented) return;
      event.preventDefault();
      if (section.hasAttribute('aria-busy')) return;
      const form = event.target;
      const prefix = form===git ? 'git' : 'backup';
      const status = one('#'+prefix+'-progress');
      const result = one('#'+prefix+'-result');
      const body = new URLSearchParams(new FormData(form));
      if (form===git) body.set('deploy_config_action', 'save_deploy');
      if (form===restore) {
        if(restoreDialog.open)restoreDialog.close();
        else document.dispatchEvent(new CustomEvent('platform-dialog-close',{detail:restoreDialog}));
      }
      const buttons = section.querySelectorAll('button[type=submit]:enabled,button[data-restore]:enabled,[data-pa-open]:enabled');
      buttons.forEach(button => { button.disabled = true; });
      section.setAttribute('aria-busy', 'true');
      result.hidden = true;
      status.classList.remove('is-error');
      status.textContent = 'Starting ' + label.toLowerCase() + '…';
      status.parentElement.scrollIntoView({block:'nearest'});
      let jobID;
      try {
        const response = await fetch(form.action, {
          method: 'POST', body: body, credentials: 'same-origin',
          headers: {Prefer: 'respond-async', Accept: 'application/json'}
        });
        const payload = await response.json().catch(()=>null);
        if (!response.ok && response.status < 500) {
          status.classList.add('is-error');
          status.textContent = window.panel.responseError(response,payload).message;
          return;
        }
        if (!response.ok||response.redirected)throw window.panel.responseError(response,payload);
        if (response.status !== 202 || !Number.isSafeInteger(payload?.job) || payload.job<1 || payload.ok===false) throw new Error();
        jobID=payload.job;
        status.textContent = label + ' in progress. You can leave this page.';
        // Data recovery has its own 30-minute allowance after a job timeout.
        const until = Date.now() + (kind === 'site.restore' ? 96 : 66) * 60 * 1000;
        while (Date.now() < until) {
          const job = await window.panel.jobStatus(jobID,kind);
          if (['complete','failed','timeout','interrupted'].includes(job.state)) {
            status.classList.toggle('is-error', job.state !== 'complete');
            const dataRestore = kind === 'site.restore' && body.has('confirm_data');
            if (job.state === 'complete') {
              status.textContent = label + ' completed.' + (dataRestore ? ' Verify the app before resuming writes.' : '');
            } else {
              const stage = job.stage && job.stage !== 'recovering previous data' ? ' during ' + job.stage : '';
              status.textContent = label + ' ' + (job.state === 'timeout' ? 'timed out' : job.state) +
                stage + '. ' + (job.detail || 'Check the result before retrying.') +
                ' Job #'+ job.id + (job.code?' · '+job.code:'') + (job.reference?' · Reference '+job.reference:'');
              if(dataRestore&&!/keep writes paused/i.test(status.textContent))
                status.textContent += ' Keep writes paused until you verify recovery.';
            }
            result.hidden = false;
            return;
          }
          if (job.state !== 'queued' && job.state !== 'running') throw new Error();
          if (job.stage) status.textContent = label + ' in progress · ' + job.stage;
          await new Promise(resolve => setTimeout(resolve, document.hidden ? 8000 : 2000));
        }
        throw new Error('Job #'+jobID+' may still be running. Check Recent jobs.');
      } catch (error) {
        status.classList.add('is-error');
        status.textContent = label + ' status unavailable. ' + (error.notice||jobID?error.message+' ':'') +
          (body.has('confirm_data') ? 'Keep writes paused. ' : '') + (jobID ? '' : 'Check the latest result before retrying.');
        result.hidden = false;
      } finally {
        section.removeAttribute('aria-busy');
        buttons.forEach(button => { button.disabled = false; });
      }
    }
  }

  const cronForm = one('#cron-job-form');
  if (cronForm) {
    const mode=one('#cron-builder-mode'), custom=one('#cron-custom'), grid=one('.cron-builder-grid');
    const command=cronForm.elements.command, preview=one('#cron-human-preview');
    const minute=one('#cron-minute'), hour=one('#cron-hour'), interval=one('#cron-hourly-interval');
    const weekday=one('#cron-weekday'), monthday=one('#cron-monthday');
    const shortcuts=new Map([
      ['@reboot','At startup'],['@hourly','Every hour'],['@daily','Daily at midnight'],
      ['@midnight','Daily at midnight'],['@weekly','Sunday at midnight'],['@monthly','First day of each month'],
      ['@yearly','January 1 at midnight'],['@annually','January 1 at midnight']
    ]);
    // Match hostops.ValidCronSchedule, including lists, ranges and bounded steps.
    function scheduleError(value){
      if(shortcuts.has(value))return '';
      const parts=value.split(' ');
      if(value.length>128)return 'Use at most 128 characters.';
      if(parts.length!==5)return 'Use five numeric fields or a shortcut such as @daily.';
      const limits=[['Minute',0,59],['Hour',0,23],['Day',1,31],['Month',1,12],['Weekday',0,7]];
      for(const [i,field] of parts.entries()){
        const [label,min,max]=limits[i];
        for(const term of field.split(',')){
          const m=/^(\*|\d+)(?:-(\d+))?(?:\/(\d+))?$/.exec(term);
          if(!m || (m[1]==='*' && m[2]) || (m[1]!=='*' && (+m[1]<min || +m[1]>max)) ||
             (m[2] && (+m[2]<+m[1] || +m[2]>max)))
            return label+' must use values from '+min+' to '+max+' or *. Check the range.';
          if(m[3] && (+m[3]<1||+m[3]>max-min+1||(m[1]!=='*'&&!m[2])))
            return label+' steps must follow * or a range and be between 1 and '+(max-min+1)+'.';
        }
      }
      return '';
    }
    function describeSchedule(value){
      if(shortcuts.has(value))return shortcuts.get(value);
      const [m,h,d,month,w]=value.split(' ');
      if(month!=='*')return 'Custom schedule';
      if(h==='*'&&d==='*'&&(w==='*'||w==='1-5')&&/^(\*|\*\/\d+)$/.test(m)){
        const step=Number(m.slice(2)||1);
        return (step===1?'Every minute':60%step===0?'Every '+step+' minutes':'Every '+step+' minutes within each hour')+(w==='1-5'?' on weekdays':'');
      }
      if(/^\d+$/.test(m)&&d==='*'&&w==='*'&&/^(\*|\*\/\d+)$/.test(h)){
        const step=Number(h.slice(2)||1);
        return (step===1?'Every hour':'Every '+step+' hours'+(24%step?' within each day':''))+' at minute '+m;
      }
      if(!/^\d+$/.test(h)||!/^\d+$/.test(m))return 'Custom schedule';
      const time=h.padStart(2,'0')+':'+m.padStart(2,'0');
      if(d==='*'&&w==='*')return 'Daily at '+time;
      if(w==='*'&&/^\d+$/.test(d))return 'Day '+d+' at '+time+(+d>28?' · Skips months without this day':' each month');
      if(d==='*'&&/^[0-7]$/.test(w))return 'Every '+one('option[value="'+(+w%7)+'"]',weekday).text+' at '+time;
      return 'Custom schedule';
    }
    for(const el of all('.cron-human-label'))el.textContent=describeSchedule(el.dataset.schedule);
    function build(){
      const hourly=mode.value==='hourly';
      return [minute.value,hourly?(interval.value==='1'?'*':'*/'+interval.value):hour.value,
        mode.value==='monthly'?monthday.value:'*','*',mode.value==='weekly'?weekday.value:'*'].join(' ');
    }
    // Preserve shorthand on a command-only edit. Only use a preset when its
    // controls can represent every field; leave lists and ranges untouched.
    const aliases={'@hourly':'0 * * * *','@daily':'0 0 * * *','@midnight':'0 0 * * *',
      '@monthly':'0 0 1 * *','@weekly':'0 0 * * 0'};
    let original='';
    function loadSchedule(value){
      custom.value=value;
      mode.value='custom';
      const [m,h,d,month,w]=(aliases[value]||value).split(' ');
      if(scheduleError(value)||month!=='*'||!/^\d+$/.test(m))return;
      if(d==='*'&&w==='*'&&/^(\*|\*\/(2|4|6|12))$/.test(h)){
        interval.value=h.slice(2)||'1';
        mode.value='hourly';
      }else if(/^\d+$/.test(h)){
        if(d==='*'&&w==='*')mode.value='daily';
        else if(/^\d+$/.test(d)&&w==='*'){
          mode.value='monthly';monthday.value=d;
        }else if(d==='*'&&/^[0-6]$/.test(w)){
          mode.value='weekly';weekday.value=w;
        }else return;
        hour.value=h;
      }else return;
      minute.value=m;
    }
    function refreshCron(){
      const type=mode.value;
      grid.hidden=type==='custom';
      for(const field of [minute,hour,interval,weekday,monthday,custom]){
        const active=field===custom?grid.hidden:!grid.hidden && (field===minute||
          field===hour&&type!=='hourly'||field===interval&&type==='hourly'||
          field===weekday&&type==='weekly'||field===monthday&&type==='monthly');
        field.closest('label').hidden=field.disabled=!active;
        field.required=active;
      }
      const pattern=grid.hidden?custom.value.trim().replace(/\s+/g,' '):build();
      const value=!grid.hidden && aliases[original]===pattern?original:pattern;
      const error=scheduleError(value);
      custom.setCustomValidity(grid.hidden?error:'');
      one('#cron-schedule-preview').value=cronForm.elements.schedule.value=value;
      preview.textContent=error||describeSchedule(value);
      preview.classList.toggle('op-error',!!error);
      const text=command.value.trim();
      const bytes=new TextEncoder().encode(text).length;
      const issue=bytes>4096?bytes+' bytes entered. Use at most 4096 bytes.':
        text.includes('\0')?'Remove null characters.':!text&&command.value?'Enter a command.':'';
      const hint=one('#cron-command-error');
      hint.hidden=!issue;
      hint.textContent=issue;
      command.setCustomValidity(issue);
      return !error && !issue;
    }
    for(const ev of ['input','change'])cronForm.addEventListener(ev,refreshCron);
    cronForm.addEventListener('submit',e=>{if(!refreshCron()){e.preventDefault();cronForm.reportValidity()}});
    function editCron(button){
      cronForm.reset();
      const row=button?.closest('.cron-job-card');
      cronForm.elements.job_id.value=button?.dataset.cronEdit||'';
      one('#cron-heading').textContent=row?'Edit cron job':'Create cron job';
      one('[type=submit]',cronForm).textContent=row?'Save changes':'Add job';
      original=row?one('[data-schedule]',row).dataset.schedule:'';
      if(row){
        loadSchedule(original);
        command.value=one('.cron-job-command',row).textContent;
      }
      refreshCron();
      document.dispatchEvent(new Event('platform-fields'));
      openDialog(one('#cron-dialog'));
    }
    one('[data-cron-new]').onclick=()=>editCron();
    for(const b of all('[data-cron-edit]'))b.onclick=()=>editCron(b);
    refreshCron();
  }

  // Keep the original controls in each POST. Disclosures only change visibility.
  const runtimePanel=one('.pm-runtime');
  if(runtimePanel){
    const launch=one('[name=launch_edit]',runtimePanel)?.form;
    function checkLaunch(){
      const {work_subdir:folder,entry,start_args:args,set_vars:set,remove_vars:remove}=launch.elements;
      const path=folder.value.trim(),preview=one('.rt-path',launch);
      const valid=validPublicFolder(path);
      folder.setCustomValidity(valid?'':'Use a relative folder such as src/api, without spaces or hidden folders.');
      preview.textContent=valid?preview.dataset.root+(path?'/'+path:''):'';
      entry.setCustomValidity(entry.value.trim()?'':'Enter the entry point or binary path.');
      args.setCustomValidity(/^[a-zA-Z0-9_.,=:/+ -]{0,512}$/.test(args.value.trim())?'':'Use plain arguments such as --workers=2. Quotes, shell operators and variable expansion are unsupported.');
      const names=new Set(['HOST','PORT','PATH','RUNTIME_VERSION']);
      const portName=one('[name=port_env]',runtimePanel)?.defaultValue;
      if(portName)names.add(portName);
      const encoder=new TextEncoder();
      let bytes=0;
      set.setCustomValidity('');
      remove.setCustomValidity('');
      for(const line of set.value.split('\n')){
        if(!line.trim())continue;
        const i=line.indexOf('='),key=line.slice(0,i).trim();
        if(i<1||!/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(key)||names.has(key)||key.startsWith('LD_')||/['\0]/.test(line)){
          set.setCustomValidity('Use one unique NAME=value per line. Avoid single quotes, managed names and the configured port variable.');
          break;
        }
        // Count NAME='value' plus newline. The server also checks saved secrets.
        bytes+=key.length+encoder.encode(line.slice(i+1)).length+4;
        if(bytes>4096){
          set.setCustomValidity('The submitted variables exceed the 4 KiB environment limit.');
          break;
        }
        names.add(key);
      }
      for(const key of remove.value.split(/[,\s]+/).filter(Boolean)){
        if(names.has(key)||!/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(key))remove.setCustomValidity('Remove only existing names, once each. Exclude managed variables and names being updated.');
        names.add(key);
      }
    }
    let errorID=0;
    function feedback(field){
      const label=field.closest('label');
      if(!label||!field.willValidate)return;
      let hint=one('.rt-error',label);
      const trigger=one('.pm-field [role=combobox]',label)||field;
      if(!hint){
        if(field.validity.valid)return;
        hint=document.createElement('div');
        hint.className='rt-error';
        hint.id='rt-error-'+(++errorID);
        hint.setAttribute('role','status');
        trigger.setAttribute('aria-describedby',((trigger.getAttribute('aria-describedby')||'')+' '+hint.id).trim());
        label.append(hint);
      }
      trigger.setAttribute('aria-invalid',String(!field.validity.valid));
      hint.textContent=field.validity.valid?'':field.name==='port_env'&&field.validity.patternMismatch?'Use a variable name such as APP_PORT, without spaces or dashes.':field.validationMessage;
    }
    runtimePanel.addEventListener('invalid',e=>{
      const group=e.target.closest('details');
      if(group)group.open=true;
      feedback(e.target);
    },true);
    if(launch)checkLaunch();
    for(const form of all('form',runtimePanel)){
      const footer=one('.rt-save',form);
      if(!footer)continue;
      const note=document.createElement('span');
      note.setAttribute('role','status');
      footer.prepend(note);
      const fields=all('input[name]:not([type=hidden]),select,textarea',form);
      const original=fields.map(f=>f.value);
      function edit(event){
        if(!fields.includes(event.target))return;
        if(event.target.name==='port_env'){
          const reserved=/^(HOST$|PATH$|RUNTIME_VERSION$|LD_)/.test(event.target.value);
          event.target.setCustomValidity(reserved?'Choose an unused variable such as APP_PORT. HOST, PATH, RUNTIME_VERSION and LD_* are reserved.':'');
        }
        if(event.target.name==='max_memory'){
          const memory=event.target.value.trim();
          event.target.setCustomValidity(!memory||/^\d+(?:\s*[kmg]b?)?$/i.test(memory)?'':'Enter a whole number with an optional K, M or G suffix, for example 512M.');
        }
        if(form===launch)checkLaunch();
        for(const f of fields)if(f===event.target||one('.rt-error',f.closest('label')||f))feedback(f);
        const dirty=fields.some((f,i)=>!f.disabled&&f.value!==original[i]);
        note.textContent=dirty?'Unsaved changes':'';
        form.toggleAttribute('data-rt-dirty',dirty);
      }
      form.addEventListener('input',edit);
      form.addEventListener('change',edit);
    }
    one('[data-rt-refresh]',runtimePanel)?.addEventListener('click',async()=>{
      if(one('[data-rt-dirty]',runtimePanel)&&!await window.panel.ask('Refreshing will discard unsaved runtime changes.',{title:'Refresh status?',cta:'Refresh'}))return;
      const drafts=all('form[data-rt-dirty]',runtimePanel);
      for(const form of drafts)form.removeAttribute('data-rt-dirty');
      if(drafts.length)onNavigationCancelled(()=>drafts.forEach(form=>form.setAttribute('data-rt-dirty','')));
      location.reload();
    });
    runtimePanel.addEventListener('submit',e=>{
      const form=e.target;
      if(form.dataset.busy || e.submitter?.disabled){e.preventDefault();return}
      if(form.id==='create-app-form'&&one('.rt-version [data-rt-dirty]',runtimePanel)){
        e.preventDefault();
        one('.rt-version',runtimePanel).open=true;
        one('.rt-version summary',runtimePanel).focus();
        window.panel.tell({kind:'error',title:'Version change pending',hint:'Save the platform version or restore your original choice before creating the runtime.'});
        return;
      }
      // Each action redirects. Warn about drafts in other forms before leaving.
      const port=one('[data-managed-port]',form);
      const changingPort=port&&port.value!==''&&Number(port.value)!==Number(port.defaultValue);
      const losingDraft=all('form[data-rt-dirty]',runtimePanel).some(other=>other!==form);
      if(changingPort||losingDraft){
        const message=e.submitter?.dataset.confirmMessage||form.dataset.confirmMessage;
        const warnings=[];
        if(message)warnings.push(message);
        if(changingPort)warnings.push('Changing the port from '+port.defaultValue+' to '+port.value+' revokes SSH forwarding permissions for this runtime.');
        if(losingDraft)warnings.push('Unsaved changes in other runtime sections will be lost.');
        form.dataset.confirm='';
        form.dataset.confirmOverride=warnings.join(' ');
      }else{
        delete form.dataset.confirm;
        delete form.dataset.confirmOverride;
      }
    });
  }
  // PM options allowed per runtime
  var pmByRuntime = {
    go:     ['systemd'],
    binary: ['systemd'],
    python: ['systemd', 'gunicorn', 'uwsgi'],
    node:   ['systemd', 'pm2']
  };

  function manager(prefix){
    const pm=one('#'+prefix+'-pm');
    if(!pm)return;
    if(pm.options.length===1){
      if(!pm.nextElementSibling?.classList.contains('pm-fixed'))pm.after(document.createElement('code'));
      pm.nextElementSibling.textContent=pm.value;
      pm.nextElementSibling.classList.add('pm-fixed');
      pm.hidden=true;
    }else if(pm.hidden&&pm.nextElementSibling?.classList.contains('pm-fixed')){
      pm.nextElementSibling.remove();
      pm.hidden=false;
    }
    const fork=pm.value==='pm2'&&one('[name=exec_mode]',pm.form)?.value==='fork';
    for(const group of all('.'+prefix+'-pm-field')){
      const active=group.classList.contains(prefix+'-pm-'+pm.value)&&!(fork&&one('[name=workers]',group));
      show(group,active);
      all('input,select,textarea,button',group).forEach(field=>field.disabled=!active);
    }
  }
  for(const field of all('#rt-pm,.rt-pm-field [name=exec_mode]'))field.addEventListener('change',()=>manager('rt'));
  manager('rt');
  const runtime=one('#ca-runtime');
  if(runtime){
    const pm=one('#ca-pm');
    const defaultEntryPoint={python:{gunicorn:'app:app',uwsgi:'app:app',systemd:'app.py'},node:{pm2:'index.js',systemd:'index.js'}};
    function configure(){
      const type=runtime.value;
      const interpreted=['python','node'].includes(type);
      show(one('#ca-entry-label'),interpreted);
      one('#ca-entry-label input').disabled=!interpreted;
      one('#ca-binary-input').required=!interpreted;
      for(const choice of all('.ca-version-choice')){
        const active=choice.classList.contains('ca-version-'+type);
        show(choice,active);
        all('.ca-version-control',choice).forEach(field=>{
          field.disabled=!active;
          if(active&&field.dataset.fieldName)field.name=field.dataset.fieldName;else field.removeAttribute('name');
        });
      }
      pm.replaceChildren(...(pmByRuntime[type]||['systemd']).map(name=>new Option(name,name)));
      update();
    }
    function update(){manager('ca');updateBinaryHints()}
    runtime.addEventListener('change',configure);
    for(const field of all('#ca-pm,.ca-pm-field [name=exec_mode]'))field.addEventListener('change',update);
function updateBinaryHints() {
      var rt = one('#ca-runtime').value;
      var pm = one('#ca-pm').value || 'systemd';
      var title, placeholder, hint;
      var hideBinary = rt === 'node' && pm === 'pm2';
      show(one('#ca-binary-label'),!hideBinary);
      one('#ca-binary-input').disabled=hideBinary;

      if (rt === 'go') {
        title = 'Binary Path';
        placeholder = runtime.dataset.root+'/app';
        hint = 'Build or upload the Go binary under htdocs, then point to it here';
      } else if (rt === 'binary') {
        title = 'Binary / Command Path';
        placeholder = runtime.dataset.root+'/app';
        hint = 'Absolute path to the compiled binary (required)';
      } else if (pm === 'gunicorn') {
        title = 'Gunicorn Command'; placeholder = 'gunicorn'; hint = 'DeployCP creates a per-site venv and installs gunicorn there';
      } else if (pm === 'uwsgi') {
        title = 'uWSGI Command'; placeholder = 'uwsgi'; hint = 'DeployCP creates a per-site venv and installs uwsgi there';
      } else if (pm === 'pm2') {
        title = 'PM2 Command'; placeholder = 'pm2'; hint = rt === 'node' ? 'DeployCP installs PM2 per-site; package.json dependencies are installed during setup' : 'Leave blank to default to "pm2"';
      } else if (rt === 'python') {
        title = 'Python Interpreter'; placeholder = 'python3'; hint = 'Add requirements.txt to use a managed virtual environment';
      } else if (rt === 'node') {
        title = 'Node Binary'; placeholder = 'node'; hint = 'DeployCP uses the selected Node version; add package.json to install app dependencies during setup';
      } else {
        title = 'Binary / Command Path'; placeholder = '/usr/local/bin/myapp'; hint = 'Absolute path to binary';
      }
      one('#ca-binary-title').textContent=title;
      one('#ca-binary-input').placeholder=placeholder;
      one('#ca-binary-hint').textContent=hint;
      var epInfo = (defaultEntryPoint[rt] || {})[pm] || '';
      var epTitle = 'Entry Point';
      var epHint = 'Main script file to execute';
      if (rt === 'node') {
        epTitle = 'Entry File';
        epHint = pm === 'pm2' ? 'File passed to pm2-runtime from the working directory' : 'File passed to the selected Node runtime';

      } else if (pm === 'gunicorn' || pm === 'uwsgi') {
        epTitle = 'WSGI Module';
        epHint = 'Python module target loaded by the process manager';
      }
      one('#ca-entry-title').textContent=epTitle;
      one('#ca-entry-hint').textContent=epHint;
      if (epInfo) {
        one('#ca-entry-label input').placeholder=epInfo;
      }
    }
	    
    configure();
  }
  for(const form of all('[data-db-validate]')){
    function validate(field){
      if(field.disabled||field.readOnly||['hidden','checkbox','radio'].includes(field.type))return true;
      const label=field.closest('label,.db-password');
      const name=label&&Array.from(label.childNodes).filter(node=>node.nodeType===3).map(n=>n.textContent).join('').replaceAll('*','').trim()||field.name.replaceAll('_',' ')||'This field';
      let message=field.required&&!field.value.trim()?name+' is required.':field.validationMessage;
      if(field.name==='password'&&form.dataset.managedDb&&field.required){
        if(new TextEncoder().encode(field.value).length>256)message='Use a password of up to 256 bytes.';
        if(form.dataset.managedDb!=='redis'&&field.value.includes('\\'))message='Backslashes are not allowed in local SQL passwords.';
      }
      if(field.value.trim()&&['database','username'].includes(field.name)&&!/^[a-zA-Z_][a-zA-Z0-9_]{0,62}$/.test(field.value.trim())){
        message='Use 1–63 letters, digits or underscores. Start with a letter or underscore.';
      }
      let error=label?one(':scope > .db-field-error',label):field.nextElementSibling;
      if(!error?.classList.contains('db-field-error')){
        if(!message)return true;
        error=document.createElement('span');error.className='pw-error db-field-error';error.setAttribute('aria-live','polite');
        if(label)label.append(error);else field.after(error);
      }
      field.classList.toggle('pw-input-error',!!message);
      if(message)field.setAttribute('aria-invalid','true');else field.removeAttribute('aria-invalid');
      error.textContent=message;
      return !message;
    }
    form.addEventListener('submit',e=>{
      const errors=all('input,select,textarea',form).filter(f=>!validate(f));
      if(errors.length){e.preventDefault();errors[0].focus()}
    });
    for(const ev of ['input','change'])form.addEventListener(ev,e=>{if(e.target.matches('input,select,textarea'))validate(e.target)});
  }
});
