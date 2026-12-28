// Shared web and standalone runtime controls. Keep the original POST forms.
document.addEventListener('DOMContentLoaded',()=>{
  const one=(sel,root=document)=>root.querySelector(sel);
  const all=(sel,root=document)=>Array.from(root.querySelectorAll(sel));
  const show=(element,on)=>{if(element) element.style.display=on?'':'none'};
  const pageKey='deploycp_manage_tab_'+location.pathname;
  const tabs=all('#manage-tabs .manage-tab')
  function activateTab(name){
    if(!tabs.some(tab=>tab.dataset.tab===name))return;
    for(const tab of tabs){
      const active=tab.dataset.tab===name;
      tab.classList.toggle('manage-tab-active',active);
      tab.setAttribute('aria-selected',String(active));
    }
    for(const panel of all('.manage-panel'))panel.classList.toggle('manage-panel-active',panel.dataset.panel===name);
    if(name==='logs'||name==='file-manager')document.dispatchEvent(new Event(name==='logs'?'deploycp:logs':'deploycp:files'));
    try{localStorage.setItem(pageKey,name)}catch{}
  }
  for(const tab of tabs)tab.addEventListener('click',()=>{
    history.replaceState(null,'','#'+tab.dataset.tab);
    activateTab(tab.dataset.tab);
  });
  let saved='';
  try{saved=localStorage.getItem(pageKey)||''}catch{}
  activateTab(location.hash.slice(1)||new URLSearchParams(location.search).get('tab')||saved||'settings');
  window.addEventListener('hashchange',()=>activateTab(location.hash.slice(1)));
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
      window.panel.tell({kind:'success',title:button.dataset.copySuccess||(button.matches('.manage-header-copy')?'Server IP copied':'Copied')});
    }catch{window.panel.tell({kind:'error',title:'Could not copy. Select the text and copy it manually.'})}
  });
  for(const port of all('[data-redis-port]')){
    const form=port.form,host=one('[name=host]',form);
    const sync=()=>{
      const local=['','localhost','127.0.0.1','::1'].includes(host.value.trim().toLowerCase());
      port.placeholder=local?'Automatic (6380+)':'6379';
      const database=one('[name=db]',form);
      if(local)database.max='255';else database.removeAttribute('max');
      one('[name=password]',form).required=local;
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
