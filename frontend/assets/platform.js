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
  function dialogFor(title){
    const dialog=document.createElement('dialog');
    dialog.className='pm-dialog pm-form-dialog';
    dialog.setAttribute('aria-label',title);
    const close=document.createElement('button'),heading=document.createElement('h3');
    close.type='button';
    close.className='btn pm-close';
    close.textContent='Close';
    close.dataset.closeDialog='';
    close.onclick=()=>dialog.close();
    heading.textContent=title;
    dialog.append(close,heading);
    return dialog;
  }
  // Use the same forms (and their original targets and CSRF fields) in dialogs.
  const db=one('[data-panel="databases"]');
  const additions=all('.db-add-section',db);
  if(additions.length){
    const dialog=dialogFor('Add connection'),engine=document.createElement('select');
    engine.className='field';
    engine.setAttribute('aria-label','Database engine');
    dialog.append(engine);
    const add=document.createElement('button');
    add.type='button';
    add.className='btn btn-primary';
    add.textContent='Add connection';
    add.onclick=()=>openDialog(dialog);
    additions.forEach((details,i)=>{
      engine.add(new Option(one('h3',details.closest('.surface')).textContent.trim(),String(i)));
      details.open=true;
      one('summary',details).hidden=true;
      dialog.append(details);
    });
    engine.onchange=()=>additions.forEach((d,i)=>d.hidden=i!==engine.selectedIndex);
    engine.onchange();
    dialog.addEventListener('close',()=>{
      for(const field of all('input[name=password]',dialog))field.value='';
    });
    const toolbar=document.createElement('div'),heading=document.createElement('h3');
    heading.textContent='Database connections';
    toolbar.className='pm-toolbar';
    toolbar.append(heading,add);
    db.prepend(toolbar,dialog);
  }
  for(const summary of all('[data-panel=ssh] summary,.db-card-expand summary')){
    const title=summary.textContent.trim();
    if(!/password|credentials/i.test(title))continue;
    const details=summary.parentElement,dialog=dialogFor(title);
    while(summary.nextSibling)dialog.append(summary.nextSibling);
    const button=document.createElement('button');
    button.type='button';
    button.className='pm-link';
    button.textContent=title;
    button.onclick=()=>openDialog(dialog);
    dialog.addEventListener('close',()=>one('form',dialog)?.reset());
    details.replaceWith(button,dialog);
  }
  for(const forwarding of all('[data-forwarding]')){
    const form=one('form',forwarding);
    const filter=document.createElement('input');
    filter.type='search';
    filter.className='field mt-3';
    filter.placeholder='Filter destinations';
    filter.setAttribute('aria-label',filter.placeholder);
    form.before(filter);
    filter.oninput=()=>{
      for(const field of all('input[type=checkbox]',form)){
        if(!field.name||field.name==='enabled')continue;
        const label=field.closest('label');
        if(label)label.hidden=!label.textContent.toLowerCase().includes(filter.value.trim().toLowerCase());
      }
    };
    forwarding.addEventListener('toggle',()=>{filter.value='';filter.oninput()});
  }
  // Only load Monaco on demand. Keep the named textarea as the payload.
  const directives=one('#site-directives');
  if(directives&&window.require){
    const toggle=document.createElement('button'),host=document.createElement('div'),error=document.createElement('p');
    toggle.type='button';
    toggle.className='pm-link mt-3';
    toggle.textContent='Open code editor';
    host.className='pm-editor';
    host.hidden=true;
    error.className='pm-editor-error';
    error.setAttribute('role','alert');
    directives.after(host,error,toggle);
    const theme=()=>document.body.classList.contains('light-theme')?'vs':'vs-dark';
    let editor;
    function sync(){
      directives.value=editor.getValue();
      const tooLong=directives.value.length>directives.maxLength;
      error.textContent=tooLong?'Shorten these directives to '+directives.maxLength+' characters.':'';
      directives.setCustomValidity(error.textContent);
      directives.hidden=!host.hidden;
    }
    function flip(){
      host.hidden=!host.hidden;
      directives.hidden=!host.hidden;
      toggle.textContent=host.hidden?'Open code editor':'Use plain text';
      toggle.disabled=false;
      if(host.hidden)directives.focus();
      else {editor.setValue(directives.value);editor.layout();editor.focus()}
    }
    directives.addEventListener('input',()=>{directives.setCustomValidity('');error.textContent=''});
    directives.addEventListener('invalid',e=>{if(directives.hidden){e.preventDefault();editor.focus()}});
    toggle.onclick=()=>{
      if(editor)return flip();
      toggle.disabled=true;
      window.require(['vs/editor/editor.main'],()=>{
        editor=monaco.editor.create(host,{language:'plaintext',theme:theme(),automaticLayout:true,
          fontSize:13,wordWrap:'on',minimap:{enabled:false},scrollBeyondLastLine:false,ariaLabel:'Server directives'});
        editor.onDidChangeModelContent(sync);
        addEventListener('dc-theme',()=>monaco.editor.setTheme(theme()));
        flip();
      },()=>{error.textContent='Editor unavailable. Continue in the text field.';toggle.disabled=false});
    };
  }
  const pageKey='deploycp_manage_tab_'+location.pathname;
  const tabs=all('#manage-tabs .manage-tab');
  const panels=all('.manage-panel');
  // Only register destinations actually rendered for this platform and role.
  const destinations=new Map();
  function tabKeys(buttons,vertical=false){
    buttons.forEach((button,i)=>button.addEventListener('keydown',e=>{
      const count=buttons.length;
      const next={Home:0,End:count-1,[vertical?'ArrowUp':'ArrowLeft']:(i+count-1)%count,[vertical?'ArrowDown':'ArrowRight']:(i+1)%count}[e.key];
      if(next===undefined)return;
      e.preventDefault();
      buttons[next].focus();
      buttons[next].click();
    }));
  }
  tabKeys(tabs,true);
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
    for(const panel of panels)panel.classList.toggle('manage-panel-active',panel.dataset.panel===name);
    one('.manage-panel-active').dataset.destination=destination;
    if(name==='logs'||name==='file-manager')document.dispatchEvent(new Event(name==='logs'?'deploycp:logs':'deploycp:files'));
    document.dispatchEvent(new Event('platform-section'));
    try{localStorage.setItem(pageKey,name)}catch{}
  }
  function navigate(name){
    history.replaceState(history.state,'','#'+name);
    activateTab(name);
    if(!one('.manage-tab-active').getClientRects().length&&document.activeElement?.matches('.manage-tab'))one('#pm-switch button')?.focus({preventScroll:true});
    if(one('.manage-panel-active').getBoundingClientRect().top<0)one('.manage-shell').scrollIntoView({block:'start'});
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
  let saved='';
  try{saved=localStorage.getItem(pageKey)||''}catch{}
  function readLocation(){activateTab(location.hash.slice(1)||new URLSearchParams(location.search).get('tab')||saved||'settings')}
  readLocation();
  window.addEventListener('hashchange',readLocation);
  document.addEventListener('click',async e=>{
    const button=e.target.closest('.manage-header-copy,.platform-copy-action');
    if(!button)return;
    const value=button.dataset.copyValue;
    if(!value){window.panel.tell({kind:'error',title:'Nothing to copy'});return}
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
      window.panel.tell({kind:'success',title:button.dataset.copySuccess||(button.matches('.manage-header-copy')?'Server address copied':'Copied')});
    }catch{window.panel.tell({kind:'error',title:'Could not copy. Select the text and copy it manually.'})}
  });
  for(const port of all('[data-redis-port]')){
    const form=port.form,host=one('[name=host]',form);
    const sync=()=>{
      const local=['','localhost','127.0.0.1','::1'].includes(host.value.trim().toLowerCase());
      port.placeholder=local?'Automatic (6380+)':'6379';
      const database=one('[name=db]',form);
      if(local)database.max='255';else database.removeAttribute('max');
      const password=one('[name=password]',form);
      password.required=local;
      password.placeholder=local?'Required':'Optional';
      one('[data-redis-help]',form).textContent=local?'Local instances use an available port from 6380 and a private DB number from 0 to 255.':'External connections default to port 6379. A used DB number advances to the next free number.';
    };
    host.addEventListener('input',sync);sync();
  }
  document.addEventListener('submit',event=>{
    const form=event.target;
    if(event.defaultPrevented||!form.matches('form[data-runtime-loading]'))return;
    const button=event.submitter||one('[type=submit]',form);
    if(!button)return;
    if(button.name){
      const field=document.createElement('input');
      Object.assign(field,{type:'hidden',name:button.name,value:button.value});
      form.append(field);
    }
    button.textContent=button.dataset.loadingLabel||form.dataset.loadingLabel||'Working…';
    for(const control of all('[type=submit]',form))control.disabled=true;
  });
  one('#varnish-policy [name=enabled]:enabled')?.addEventListener('change',function(){
    const form=this.form;
    one('fieldset',form).disabled=!this.checked;
    one('[data-cache-off]',form).hidden=this.checked;
    const save=one('button[type=submit]',form);
    save.disabled=!this.checked&&!this.defaultChecked;
    save.textContent=!this.checked&&this.defaultChecked?'Disable policy':'Save';
  });
  const ipForm = document.getElementById('site-ip-access');
  if (ipForm) {
    const mode = ipForm.elements.mode, entries = ipForm.elements.addresses;
    const add = document.getElementById('site-ip-add');
    const initial = mode.value;
    let previous = initial;
    // Keep drafts separate so an existing deny list never becomes an allowlist.
    const drafts = {public: '', block: '', allow: ''};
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
    }
    if (add) {
      add.addEventListener('click', function () {
        const ip = add.dataset.ip;
        const lines = entries.value.trim().split(/\s+/);
        if (!lines.includes(ip)) entries.value = [entries.value.trim(), ip].filter(Boolean).join('\n');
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
          form.querySelector('button[type=submit]').disabled = enabled.checked && !list.querySelector('input:checked');
        }
        form.onchange = syncForwarding;
        syncForwarding();
        form.hidden = false;
      } catch (err) {
        if (current === version) status.textContent = err.message;
      }
    });
  });
  var cronForm = one('#cron-job-form');
  if (cronForm) {
    function describeSchedule(value) {
      var parts = value.split(' ');
      var minute = parts[0], hour = parts[1], day = parts[2], weekday = parts[4];
      if (parts.length !== 5 || !/^\d+$/.test(minute) || parts[3] !== '*') return '';
      if (day === '*' && weekday === '*' && (hour === '*' || /^\*\/\d+$/.test(hour))) {
        return (hour === '*' ? 'Every hour' : 'Every ' + hour.slice(2) + ' hours') + ' at minute ' + minute;
      }
      if (!/^\d+$/.test(hour)) return '';
      var time = hour.padStart(2,'0') + ':' + minute.padStart(2,'0');
      if (day === '*' && weekday === '*') return 'Daily at ' + time;
      if (weekday === '*' && /^\d+$/.test(day)) return 'Day ' + day + ' of each month at ' + time;
      if (day === '*' && /^[0-7]$/.test(weekday)) {
        return 'Every ' + one('#cron-weekday option[value="' + (Number(weekday)%7) + '"]').textContent + ' at ' + time;
      }
      return '';
    }
    all('.cron-human-label').forEach(function(el) {
      el.textContent=describeSchedule(el.dataset.schedule)||'Custom schedule';
    });
    function refreshCron() {
      var mode = one('#cron-builder-mode').value;
      var custom = mode === 'custom';
      var grid = one('.cron-builder-grid',cronForm);
      show(grid,!custom);
      all('label',grid).forEach(function(el) {
        var field = one('input,select',el);
        var id = field.id;
        var active = !custom && (id === 'cron-minute' ||
          (id === 'cron-hour' && mode !== 'hourly') ||
          (id === 'cron-hourly-interval' && mode === 'hourly') ||
          (id === 'cron-weekday' && mode === 'weekly') ||
          (id === 'cron-monthday' && mode === 'monthly'));
        show(el,active);
        field.disabled=!active;field.required=active;
      });
      all('.cron-custom-field').forEach(el=>el.classList.toggle('hidden',!custom));
      var expression = one('#cron-custom');expression.disabled=!custom;expression.required=custom;
      var minute = one('#cron-minute').value, hour = one('#cron-hour').value;
      var schedule, preview;
      if (custom) {
        schedule = expression.value.trim().replace(/\s+/g,' ');
        expression.setCustomValidity(schedule ? '' : 'Enter a cron expression.');
        preview = 'Use five numeric fields or a preset such as @daily.';
      } else {
        expression.setCustomValidity('');
        var day = '*', weekday = '*';
        if (mode === 'hourly') {
          var interval = one('#cron-hourly-interval').value;
          hour = interval === '1' ? '*' : '*/' + interval;
        } else if (mode === 'weekly') {
          weekday = one('#cron-weekday').value;
        } else if (mode === 'monthly') {
          day = one('#cron-monthday').value;
        }
        schedule = [minute,hour,day,'*',weekday].join(' ');
        preview = describeSchedule(schedule);
        preview = preview ? preview + ' (server time).' : 'Enter a valid time.';
      }
      all('#cron-schedule, #cron-schedule-preview').forEach(el=>el.value=schedule);
      one('#cron-human-preview').textContent=preview;
    }
    for(const ev of ['input','change','submit'])cronForm.addEventListener(ev,refreshCron);
    function editCron(button){
      cronForm.reset();
      const row=button?.closest('.cron-job-card');
      cronForm.elements.job_id.value=button?.dataset.cronEdit||'';
      one('#cron-heading').textContent=row?'Edit cron job':'Create Cron Job';
      one('[type=submit]',cronForm).textContent=row?'Save changes':'Add Cron Job';
      if(row){
        one('#cron-builder-mode').value='custom';
        one('#cron-custom').value=one('[data-schedule]',row).dataset.schedule;
        cronForm.elements.command.value=one('.cron-job-command',row).dataset.command;
      }
      refreshCron();
      document.dispatchEvent(new Event('platform-fields'));
      openDialog(one('#cron-dialog'));
    }
    one('[data-cron-new]').onclick=()=>editCron();
    for(const b of all('[data-cron-edit]'))b.onclick=()=>editCron(b);
    refreshCron();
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
      all('.ca-interpreted').forEach(el=>show(el,['python','node'].includes(type)));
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
      if (hideBinary) {
        one('#ca-binary-input').value='';
      }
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
        if (pm === 'pm2') {
          epInfo = '.next/standalone/server.js';
        }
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
      const label=field.closest('label');
      const name=label&&Array.from(label.childNodes).filter(node=>node.nodeType===3).map(n=>n.textContent).join('').replaceAll('*','').trim()||field.name.replaceAll('_',' ')||'This field';
      let message=field.value.trim()?(field.validationMessage||''):field.required?name+' is required.':'';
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
