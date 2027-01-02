// Keep the Docker client independent of the host shell and Docker socket.
document.addEventListener('DOMContentLoaded', () => document.querySelectorAll('[data-docker]').forEach(root => {
  const $ = s => root.querySelector(s);
  const site = root.dataset.docker === 'site', settings = root.dataset.docker === 'settings';
  const setup = root.dataset.docker === 'setup';
  const admin = setup || settings || root.dataset.role === 'admin';
  const url = site ? '/websites/' + root.dataset.id + '/docker' : '/settings/docker';
  let busy = false, reading = false, loaded = false, last = 0, logs = '', logging = false, dirty = false, queued = false;
  let ready = !site;
  const node = (tag, text, cls) => {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    return el;
  };
  function message(value, error = false, output = $('output')) {
    if (!output) return;
    output.textContent = value;
    output.toggleAttribute('data-error', error);
  }
  const fail = err => message(err.message, true);
  if (!window.panel) {
    message('Reload this page to use Docker controls.', true);
    return;
  }
  const request = window.panel.request;
  const ask=(message,cta,expected)=>window.panel.ask
    ? window.panel.ask(message,{cta,expected})
    : expected ? prompt(message+' Type '+expected+' to continue.')===expected : confirm(message);
  const command = (label, action, service='', revision='') => {
    const b = node('button',label,'btn btn-ghost');
    Object.assign(b.dataset,{action,service,revision});
    return b;
  };
  async function overview() {
    const rows = await request(url);
    if (!settings) root.hidden = !rows.length;
    if (settings) $('[data-bulk]').hidden = !rows.length;
    $('[data-apps]').replaceChildren(...rows.map(r => {
      const line = node('div',null,'dc-row dc-bar');
      const a = node('a',r.Name); a.href = r.URL;
      if (settings) {
        const box=node('input'); box.type='checkbox'; box.value=r.ID; box.ariaLabel=r.Name; line.append(box);
      }
      const m=r.Sample;
      line.append(a,node('small',!m.Status ? 'Awaiting sample' :
        [m.Status,m.Running+'/'+m.Total+' running',m.Available ? m.CPU.toFixed(1)+'% CPU · '+m.Memory.toFixed(1)+' MiB' : '',new Date(m.At).toLocaleString(undefined,{timeZone:document.body.dataset.timezone})].filter(Boolean).join(' · ')));
      return line;
    }));
  }
  async function engine() {
    if(busy || reading)return;
    reading=true;
    const install=$('[data-action=install]');
    install.hidden=true;
    message('Checking the dedicated engine…');
    try {
      const s = await request(url+'?view=engine');
      message('Ready · Engine '+s.Version+' · Compose '+s.Compose+' · '+s.Buildx);
    } catch(e) {
      install.hidden=e.status!==422;
      if(!install.hidden && e.message.startsWith('Enable rootless Docker'))message('Docker hosting is available to install.');
      else fail(e);
    } finally { reading=false; }
  }
  function stamp(id){
    // Current IDs are decimal nanoseconds. Keep the original string for every action.
    if(!/^\d{13}(\d{6})?$/.test(id))return '';
    return new Date(Number(id.slice(0,13))).toLocaleString(undefined,{timeZone:document.body.dataset.timezone});
  }
  function versions(sel, ids, active, op, exported) {
    const target=$(sel),key=JSON.stringify([ids,active,exported]);
    if(target.dataset.revisionsKey===key)return;
    target.dataset.revisionsKey=key;
    target.replaceChildren(...(ids||[]).map(id => {
      const line=node('div',null,'dc-row dc-bar');
      const label=node('span');
      if(stamp(id))label.append(node('strong',stamp(id)));
      label.append(node('small',(op==='restore'?'Backup ':'Release ')+id));
      line.append(label);
      line.append(id===active ? node('strong','Active') : command(op==='restore'?'Restore':'Roll back',op,'',id));
      if(op==='restore' && id!==exported)line.append(command('Delete backup','forget','',id));
      return line;
    }));
  }
  const relayBox=$('[data-relays]'), relayForm=$('[data-relay-form]');
  const relayDialog=$('[data-relay-dialog]');
  let relayRows=[], relayActive='', relayVersion=0, portTimer, editing, checkingPort=Promise.resolve();
  function relayMessage(text,error=false){message(text,error,$('[data-relay-message]'));}
  function portCheck(text,error=false){message(text,error,relayForm.querySelector('[data-port-check]'));}
  function relayButton(text,click){
    const button=node('button',text,'btn btn-ghost');
    button.type='button';
    button.onclick=click;
    return button;
  }
  function closeRelay(){
    if(relayDialog.open)relayDialog.close();
    document.dispatchEvent(new CustomEvent('platform-dialog-close',{detail:relayDialog}));
    clearTimeout(portTimer);
    relayForm.hidden=true;
    relayForm.reset();
    editing=null;
    portCheck('');
    relayMessage('');
  }
  function relayAccess(){
    const {local,sources}=relayForm.elements;
    const privateOnly=local.value==='on';
    sources.disabled=privateOnly;
    relayForm.querySelector('[data-public-access]').hidden=privateOnly;
    relayForm.querySelector('[data-local-help]').hidden=!privateOnly;
  }
  function editRelay(service,existing){
    if(!ready||busy||editing)return;
    relayMessage('');
    const ports=relayRows.find(r=>r.Name===service)?.TCPPorts||[];
    editing={service,existing,active:relayActive};
    $('[data-relay-title]').textContent=(existing?'Edit relay for ':'Add relay for ')+service;
    $('#relay-ports').replaceChildren(...ports.map(p=>new Option(p,p)));
    const {port,target,sources}=relayForm.elements;
    target.value=existing?.Target||(ports.length===1?ports[0]:'');
    port.readOnly=!!existing;
    port.value=existing?.Port||'';
    relayForm.elements.local.value=existing && !existing.Local?'off':'on';
    relayForm.elements.local.disabled=!!existing;
    relayAccess();
    sources.value=existing?.Sources?.join('\n')||'';
    relayForm.querySelector('[type=submit]').textContent=existing?'Save changes':'Enable relay';
    relayForm.hidden=false;
    document.dispatchEvent(new Event('platform-fields'));
    const focus=existing?(existing.Local?target:sources):target.value?port:target;
    relayDialog.setAttribute('aria-label',$('[data-relay-title]').textContent);
    if(document.dispatchEvent(new CustomEvent('platform-dialog',{detail:relayDialog,cancelable:true})))relayDialog.showModal();
    requestAnimationFrame(()=>focus.focus());
  }
  function relayPost(action,fields){
    const body=new URLSearchParams(fields);
    body.set('action','relay-'+action);
    body.set('_csrf',root.dataset.token);
    return request(url,{method:'POST',body,headers:{Accept:'application/json'}}).then(result=>{
      if(result?.ok!==true)throw Error('Could not confirm the relay change. Refresh the relay list before retrying.');
      return result;
    });
  }
  async function saveRelay(action,fields){
    if(busy)return;
    if(action==='edit' && editing.existing.Local && Number(fields.target)===editing.existing.Target){
      closeRelay();
      relayMessage('Destination unchanged. SSH permissions were preserved.');
      return;
    }
    const edit=editing;
    if(action==='remove' && !await ask('Remove the relay on port '+fields.port+'? This closes connections, revokes associated SSH access and firewall rules and releases the port.'))return;
    if(action==='disable' && !await ask('Close active connections and revoke associated SSH access and firewall rules? Port '+fields.port+' stays reserved.'))return;
    if(action==='edit' && editing.existing.Enabled && !await ask(editing.existing.Local?'Changing this destination revokes its SSH permissions and closes affected sessions. Continue?':'Apply the new settings and reconnect the relay? Existing connections will close.'))return;
    if(!ready||busy||edit!==editing)return;
    clearTimeout(portTimer);
    busy=true;
    relayVersion++;
    last++;
    relayBox.inert=relayForm.inert=true;
    relayMessage('Applying relay settings…');
    if(editing)portCheck('Applying relay settings…');
    try{
      await checkingPort;
      await relayPost(action,fields);
      closeRelay();
      relayMessage('Port '+fields.port+' · '+({add:'Relay enabled',edit:'Changes saved',enable:'Relay enabled',disable:'Disabled, port reserved',remove:'Relay removed'})[action]);
    }catch(e){if(editing)portCheck(e.message,true);else relayMessage(e.message,true);}
    finally{busy=false;relayBox.inert=relayForm.inert=false;loadRelays();}
  }
  if(relayBox){
    relayDialog.addEventListener('close',()=>{if(editing)closeRelay()});
    $('[data-relay-cancel]').onclick=closeRelay;
    relayForm.elements.local.onchange=()=>{relayAccess();relayForm.elements.port.oninput();};
    relayForm.elements.port.oninput=()=>{
      clearTimeout(portTimer);
      const input=relayForm.elements.port, port=input.value, state=editing;
      portCheck('');
      if(!input.validity.valid || input.readOnly)return;
      const local=relayForm.elements.local.value;
      portTimer=setTimeout(()=>{
        checkingPort=checkingPort.then(async()=>{
          const current=()=>!busy && editing===state && input.value===port && relayForm.elements.local.value===local;
          if(!current())return;
          portCheck('Checking port…');
          try{
            await relayPost('check',{port,local});
            if(current())portCheck('Port '+port+' is available.');
          }catch(e){if(current())portCheck(e.message,true);}
        });
      },450);
    };
    relayForm.onsubmit=e=>{
      e.preventDefault();
      if(!editing)return;
      const fields=Object.fromEntries(new FormData(relayForm));
      fields.local=relayForm.elements.local.value;
      fields.service=editing.service;
      fields.active=editing.active;
      if(editing.existing)fields.revision=editing.existing.Revision;
      saveRelay(editing.existing?'edit':'add',fields);
    };
  }
  let relayKey='';
  async function loadRelays(){
    if(!relayBox || busy)return;
    const version=++relayVersion;
    try{
      const relays=await request(url+'?view=relays');
      if(version!==relayVersion)return;
      if(editing?.existing && !relays.some(r=>r.Port===editing.existing.Port && r.Revision===editing.existing.Revision)){
        const previous=$('[data-relay-message]').textContent;
        closeRelay();
        relayMessage(previous || 'This relay changed. Review the current settings before editing again.',true);
      }
      const services=relayRows.filter(r=>!r.Job);
      relayBox.hidden=!services.length && !relays.length && !editing;
      $('[data-relay-count]').textContent=relays.length?relays.filter(r=>r.Status==='Active').length+' active · '+relays.length+' configured':'';
      const list=$('[data-relay-list]');
      const key=JSON.stringify([relayActive,services.map(r=>[r.Name,r.State,r.TCPPorts]),relays]);
      if(key===relayKey)return;
      relayKey=key;
      list.replaceChildren();
      if(services.length){
        const table=node('table',null,'dc-ports');
        const header=table.createTHead().insertRow();
        for(const h of ['Service','TCP ports','Access'])header.append(node('th',h));
        const body=table.createTBody();
        for(const r of services){
          const line=body.insertRow();
          line.insertCell().textContent=r.Name;
          line.insertCell().textContent=r.TCPPorts?.join(', ')||'Undeclared';
          const action=line.insertCell();
          if(r.State==='running')action.append(relayButton('Add relay',()=>editRelay(r.Name)));
          else action.textContent='Offline';
        }
        list.append(table);
      }
      for(const r of relays){
        const block=node('div',null,'dc-row');
        const bar=node('div',null,'dc-bar');
        bar.append(node('strong',(r.Local?'127.0.0.1':location.hostname)+':'+r.Port+' → '+r.Service+':'+r.Target),
          node('span',r.Status,'badge '+(r.Status==='Active'?'badge-ok':'badge-neutral')));
        block.append(bar,node('small',r.Local?'Localhost only · SSH forwarding is managed in SSH/FTP':'Allowed from '+r.Sources.join(', ')));
        if(r.Status==='Suspended')block.append(node('small','Check service health, the container port and any firewall rules. DeployCP retries automatically.'));
        if(r.Status==='Check firewall')block.append(node('small','UFW or its saved rules differ from this relay. Check Firewall settings, then disable and re-enable the relay.'));
        if(r.Pending)block.append(node('small','Check the relay unit and any firewall rules before retrying removal.'));
        const actions=node('div',null,'dc-bar');
        if(!r.Pending){
          if(relayActive)actions.append(relayButton('Edit',()=>editRelay(r.Service,r)));
          if(r.Enabled)actions.append(relayButton('Disable',()=>saveRelay('disable',{port:r.Port,revision:r.Revision})));
          else if(relayActive)actions.append(relayButton('Enable',()=>saveRelay('enable',{port:r.Port,revision:r.Revision,active:relayActive})));
        }
        actions.append(relayButton('Remove',()=>saveRelay('remove',{port:r.Port,revision:r.Revision})));
        const endpoint=(r.Local?'127.0.0.1':location.hostname)+':'+r.Port;
        const copy=relayButton('Copy address',()=>{});
        copy.classList.add('platform-copy-action');
        copy.dataset.copyValue=endpoint;
        actions.append(copy);
        block.append(actions);
        list.append(block);
      }
      if(relays.some(r=>!r.Local))list.append(node('small','Use the server IP if the panel hostname is proxied. Check any provider firewall separately.'));
    }catch(e){
      if(version!==relayVersion)return;
      relayBox.hidden=false;
      relayKey='';
      $('[data-relay-count]').textContent='Unavailable';
      $('[data-relay-list]').replaceChildren(node('p',e.message));
    }
  }
  const plan=$('[data-plan]');
  const directory=plan?.elements.Directory, manual=$('[data-directory]');
  const folders=new Map();
  const edited=new Set();
  let scan=0, autoDirectory=false, saved, draftBase, reviewing, variableBase='', changeCheck='';
  function changedDraft(){
    dirty=true;
    plan.setAttribute('data-unsaved','');
    $('[data-review]').hidden=true;
    message('',false,$('[data-validation]'));
  }
  function variableRow(scope='Env',key=''){
    const row=node('div',null,'dc-variable'), savedKey=!!key;
    const kind=node('select'), name=node('input'), value=node('input');
    kind.setAttribute('aria-label','Variable scope');
    kind.append(new Option('Service','Env'),new Option('Shared','Vars'));
    kind.value=scope;
    kind.disabled=savedKey;
    name.value=key;name.readOnly=savedKey;name.required=true;
    name.placeholder='app.KEY or KEY';name.setAttribute('aria-label','Variable name');
    value.type='password';value.autocomplete='new-password';value.placeholder=savedKey?'Saved · leave blank to keep':'Value';
    value.setAttribute('aria-label',key?'New value for '+key:'Variable value');
    const remove=relayButton('Remove',()=>{
      if(!savedKey)row.remove();
      else {
        row.toggleAttribute('data-removed');
        value.disabled=row.hasAttribute('data-removed');
        remove.textContent=value.disabled?'Undo':'Remove';
        variableMode();
      }
      changedDraft();
    });
    for(const control of [kind,name,value])control.addEventListener('input',changedDraft);
    row.append(kind,name,value,remove);
    row.fields={kind,name,value,savedKey};
    $('[data-vars]').append(row);
    if(!savedKey){changedDraft();name.focus()}
  }
  function variableMode(){
    const replace=plan.elements.ReplaceEnv.checked, clear=plan.elements.ClearEnv.checked;
    $('[data-variable-hint]').textContent=clear?'All saved panel variables will be removed on deployment.':replace?'Only newly entered variables will be deployed. Both saved lists will be replaced.':'Leave a saved value blank to keep it encrypted.';
    for(const row of $('[data-vars]').children){
      const {value,savedKey}=row.fields;
      if(!savedKey)continue;
      row.inert=(clear||replace)&&!value.value&&!value.disabled;
      row.querySelector('button').hidden=row.inert;
      value.placeholder=row.inert?'Excluded':'Saved · leave blank to keep';
    }
  }
  function variableFields(data){
    const replace=plan.elements.ReplaceEnv.checked, clear=plan.elements.ClearEnv.checked;
    const merge=!!(draftBase||variableBase) && !replace && !clear;
    if(merge&&variableBase)data.set('MergeFrom',variableBase);
    for(const row of $('[data-vars]').children){
      const {kind,name,value,savedKey}=row.fields;
      const key=name.value,scope=kind.value;
      if(savedKey && (replace||clear) && (value.value||value.disabled))throw Error('Undo individual edits before clearing or replacing both lists.');
      if(savedKey&&value.disabled){
        data.set('Remove'+scope,((data.get('Remove'+scope)||'')+' '+key).trim());
      }else if(!savedKey||value.value){
        if(!/^(?:[a-z0-9][a-z0-9_-]{0,47}\.)?[a-zA-Z_][a-zA-Z0-9_]{0,127}$/.test(key)||scope==='Vars'&&key.includes('.'))throw Error('Use KEY for shared variables and service.KEY or KEY for service overrides.');
        data.set(scope,[data.get(scope),key+'='+value.value].filter(Boolean).join('\n'));
      }
    }
    if(merge)data.set('MergeEnv','on');
    if(replace&&clear)throw Error('Choose either Replace both lists or Clear all saved panel variables.');
    if(replace && !data.get('Env') && !data.get('Vars'))throw Error('Provide replacement values or choose Clear all saved panel variables.');
    data.set('revision',draftBase||'new');
  }
  function renderDeployment(s,source){
    const review=$('[data-review]'),info=s.Review;
    const changed=info&&info.Base!==(s.Active||'');
    if(!reviewing&&s.Pending&&!dirty)reviewing=s.Pending;
    if(reviewing===s.Pending&&reviewing&&info&&!changed&&variableBase!==reviewing&&!dirty&&(!s.Active||review.dataset.requested===reviewing)){
      variableBase=reviewing;
      $('[data-vars]').replaceChildren();
      for(const key of info.Overrides||[])variableRow('Env',key);
      for(const key of info.Shared||[])variableRow('Vars',key);
    }
    variableMode();
    const stale=reviewing&&reviewing!==s.Pending&&!dirty;
    review.hidden=!s.Pending||dirty||s.Status==='Interrupted'||!!stale;
    if(stale)message('The saved review changed. Reload the page before editing.',true);
    $('[data-review-info]').textContent=[s.Source,(s.Services||[]).join(', '),stamp(s.Pending),'Variables '+((s.PendingKeys||[]).join(', ')||'none')].filter(Boolean).join(' · ');
    $('[data-summary]').textContent=changed?'Live release changed. Review the latest files again.':info?.ImageOnly?'This deployment uses registry images. Local application edits are not built.':info?.Base?info.Count+(info.Count===1?' file changed':' files changed')+' since the live release.':'Check the source, HTTP service and port before deploying.';
    $('[data-diff]').replaceChildren(...(info?.Changes||[]).map(line=>node('li',line)));
    $('[data-impact]').textContent=[info?.Count>20?'Showing the first 20 changes.':'',info?.Jobs?'One-time jobs will run: '+info.Jobs:''].filter(Boolean).join(' ');
    const deploy=$('[data-action=deploy]');
    deploy.dataset.revision=s.Pending||'';
    deploy.disabled=!!changed||!ready;
    $('[data-source-title]').textContent=source;
    $('[data-latest]').textContent=s.Options?.File==='image'?'Review image deployment':'Deploy latest changes';
    $('[data-recheck]').textContent=variableBase?'Review files again':'Review from current settings';
    if(variableBase)$('[data-env]').textContent='Editing reviewed variables. Untouched values stay in this review.';
    const recent=$('[data-recent]');
    const event=(s.Events||[]).find(entry=>/ (deploy|rollback|rebuild|redeploy) /.test(entry));
    const eventTime=event?new Date(event.split(' ')[0]):null;
    recent.hidden=!s.Active||s.Status==='Interrupted';
    recent.firstElementChild.textContent=eventTime&&!Number.isNaN(eventTime.valueOf())?'Last action · '+event.slice(event.indexOf(' ')+1).replace(/ +/g,' ')+' · '+eventTime.toLocaleString(undefined,{timeZone:document.body.dataset.timezone}):'Live release · '+(stamp(s.Active)||s.Active||'');
    if(changeCheck!==s.Active){
      changeCheck=s.Active;
      const hint=$('[data-changes]');
      hint.textContent='Review current server files before deploying.';
      if(!s.Active||s.Status==='Interrupted')return;
      if(s.Options?.File==='image'){hint.textContent='Registry image · local files are skipped.';return}
      request(url+'?view=changes&'+new URLSearchParams({directory:s.Options?.Directory||'',release:s.Active})).then(result=>{
        if(changeCheck===s.Active&&result.Changed)hint.textContent='Newer files detected. Review changes before going live.';
      }).catch(()=>{});
    }
  }
  function progress(phase,output=''){
    const box=$('[data-progress]');
    if(!box)return;
    box.hidden=!phase;
    $('[data-step]').textContent=phase||'';
    $('[data-build]').hidden=!output;
    const pre=$('[data-build-output]');
    if(pre.textContent!==output){pre.textContent=output;pre.scrollTop=pre.scrollHeight}
  }
  function projectDefaults(){
    if(!saved)return;
    const path=directory.value==='*'?manual.value:directory.value;
    const same=path===(saved.Directory||'');
    for(const key of ['Primary','Port','Path','Optional','Jobs','Storage','Recover']){
      if(edited.has(key))continue;
      const field=plan.elements[key];
      if(field.type==='checkbox')field.checked=same && !!saved[key];
      else field.value=same ? saved[key]??field.defaultValue : field.defaultValue;
    }
  }
  function sourceHint(){
    const names=folders.get(directory.value)||[];
    const compose=names.filter(n=>n!=='Dockerfile');
    const file=plan.elements.File.value;
    let hint='No Docker sources detected here. Upload your files and rescan.';
    if(directory.value==='*')hint='Enter a relative folder such as apps/shop.';
    else if(!names.length && folders.size)hint='Choose a folder containing a Compose file or Dockerfile.';
    else if(names.length){
      hint='Found '+names.join(', ')+'.';
      if(file && !names.includes(file))hint+=' Check your Source selection.';
      if(!file && compose.length>1)hint+=' Choose a file under Source.';
      if(!file && compose.length===1 && names.length>1)hint+=' Using '+compose[0]+'.';
    }
    $('#dc-detected').textContent=hint;
  }
  function folderChoices(value){
    const dirs=new Set(folders.keys());
    if(value && value!=='*' && value!=='?')dirs.add(value);
    const prompt=autoDirectory && folders.size>1;
    const first=new Option('Choose a project folder…','?');
    first.disabled=true;
    directory.replaceChildren(...(prompt?[first]:[]),new Option('htdocs/',''),...[...dirs].filter(Boolean).map(d=>new Option('htdocs/'+d,d)),new Option('Enter a path…','*'));
    directory.value=prompt?'?':value;
    directory.setCustomValidity(prompt?'Choose a project folder.':'');
  }
  async function discover(){
    if(!plan || directory.disabled || !plan.closest('details').open || busy)return;
    const token=++scan;
    if(autoDirectory)directory.setCustomValidity('Wait for the folder scan to finish.');
    $('#dc-detected').textContent='Checking htdocs…';
    try{
      const result=await request(url+'?view=sources');
      if(token!==scan)return;
      folders.clear();
      for(const path of result.Sources||[]){
        const split=path.lastIndexOf('/'), dir=path.substring(0,split);
        if(!folders.has(dir))folders.set(dir,[]);
        folders.get(dir).push(path.slice(split+1));
      }
      let value=directory.value;
      if(autoDirectory)value=folders.size===1?folders.keys().next().value:'';
      folderChoices(value);
      sourceHint();
    }catch(err){
      if(token!==scan)return;
      folders.clear();
      folderChoices(directory.value==='?'?'':directory.value);
      $('#dc-detected').textContent=err.message;
    }
  }
  function imageMode(){
    const file=plan.elements.File.value, isImage=file==='image';
    $('[data-compose-help]').hidden=isImage||file==='Dockerfile';
    plan.elements.Image.parentElement.hidden=!isImage;
    plan.elements.Image.disabled=!isImage;
    plan.elements.Image.required=isImage;
    directory.disabled=directory.parentElement.hidden=$('[data-discovery]').hidden=isImage;
    manual.disabled=manual.parentElement.hidden=isImage||directory.value!=='*';
    manual.required=!manual.disabled;
    document.dispatchEvent(new Event('platform-fields'));
  }
  // Preserve drafts and keep the refresh control available while operations are paused.
  function availability(stage,detail=''){
    ready=!stage;
    root.querySelectorAll('[data-action],[data-latest],[data-recheck],[data-plan] [type=submit]').forEach(b=>b.disabled=!ready);
    if(relayBox){
      relayBox.inert=!ready;
      relayForm.querySelector('[type=submit]').disabled=!ready;
      if(editing)portCheck(stage?detail||stage:'',!!stage);
    }
    if(!stage)return;
    if(logsReady){
      logsReady=false;
      resetLogSource();
      $('[data-log-note]').textContent='Log downloads resume when the project is ready.';
    }
    root.snapshot={...root.snapshot,Stage:stage};
    root.dispatchEvent(new Event('docker-status'));
    const badge=document.querySelector('[data-docker-status]');
    if(badge)badge.textContent=stage;
    $('[data-release]').textContent=detail||stage;
  }
  function draw(s) {
    if(s.Stage){progress(s.Stage,s.Logs);return availability(s.Stage)}
    progress('');
    if(!s.Status)throw Error('No Docker status received. Refresh to retry.');
    if(!ready)availability('');
    const status=document.querySelector('[data-docker-status]');
    const releaseChanged=root.snapshot?.Active!==s.Active;
    if(releaseChanged&&$('[data-output]')){
      resetLogSource();
      logs=''; $('[data-output]').textContent='';
    }
    if(loaded&&plan&&draftBase!==(s.Active||'')&&!dirty){loaded=false;reviewing=''}
    root.snapshot={Rows:s.Rows,Status:s.Status,Active:s.Active,Pending:s.Pending};
    root.dispatchEvent(new Event('docker-status'));
    if(status)status.textContent=s.Status;
    const interrupted=s.Status==='Interrupted';
    $('[data-release]').textContent=interrupted?'Check Backups and recovery before resuming.':s.Active?s.Primary+' · localhost '+(s.Port||'offline')+' → '+s.Target:'';
    root.querySelectorAll('[data-live]').forEach(el=>el.hidden=!s.Active||interrupted);
    const rows=s.Rows||[];
    const running=rows.filter(r=>r.State==='running'&&!r.Job).length;
    const total=rows.filter(r=>!r.Job).length;
    if($('[data-running]')){
      $('[data-running]').textContent=running+' / '+total+' running';
      $('[data-live] [data-action=start]').hidden=total>0&&running===total;
    }
    if(s.Active||interrupted)delete root.closest('.manage-panel').dataset.deployment;
    if(admin&&!loaded&&!s.Active&&!interrupted){
      const panel=root.closest('.manage-panel');
      panel.dataset.deployment='empty';
      panel.dispatchEvent(new Event('docker-setup'));
    }
    if ($('[data-log]')) {
      const sel=$('[data-log]');
      const prev=initialLog||sel.value;
      initialLog='';
      const sourcesChanged=rows.length!==sel.options.length-2||rows.some((r,i)=>sel.options[i+2].value!==r.Name);
      if(sourcesChanged){
        resetLogSource();
        sel.replaceChildren(new Option('Deployment',''),new Option('All services','*'),...rows.map(r=>new Option(r.Name,r.Name)));
        if(prev==='*'||rows.some(r=>r.Name===prev))sel.value=prev;
        logs=''; $('[data-output]').textContent='';
        document.dispatchEvent(new Event('platform-fields'));
      }
      const resume=!logsReady;
      logsReady=true;
      if(logsVisible()&&(resume||releaseChanged||sourcesChanged))tail();
    }
    if (!admin) {loaded=true;return;}
    relayActive=interrupted?'':s.Active||'';
    if(editing && editing.active!==relayActive){
      closeRelay();
      relayMessage('The deployment changed. Review the service before configuring a relay.',true);
    }
    relayRows=interrupted?[]:rows;
    loadRelays();
    $('[data-config]').hidden=interrupted;
    $('[data-action=resume]').hidden=!!s.Restoring||(!interrupted&&!s.Active);
    const resume=$('[data-action=resume]');
    resume.textContent=interrupted?'Resume interrupted operation':'Reapply service state and routing';
    $('[data-repair]').hidden=interrupted||!s.Active;
    const home=interrupted?$('[data-backup-actions]'):$('[data-repair]');
    if(resume.parentElement!==home)home.append(resume);
    $('[data-deploy-title]').textContent=s.Active?'Active deployment':'Set up deployment';
    const source=s.Options?.File==='image'?s.Options.Image:'htdocs/'+(s.Options?.Directory?s.Options.Directory+'/':'')+(s.Options?.File||s.File||'');
    $('[data-active-release]').textContent=s.Active?[source,s.Primary,stamp(s.Active)].filter(Boolean).join(' · '):'Select your project folder. We’ll check the files and show you what will run.';
    $('[data-revisions-title]').hidden=interrupted||!s.History?.length;
    $('[data-routing]').textContent=s.Active?'Nginx → '+s.Primary+' · localhost '+(s.Port||'offline')+' → '+s.Target:'Deploy a service to view routing and available TCP ports.';
    $('.dk-danger').hidden=interrupted;
    $('[data-action=remove]').hidden=interrupted||!s.Active;
    $('[data-action=purge]').hidden=interrupted||!!s.Active;
    if(s.Restoring){
      $('[data-release]').textContent='Restore interrupted. Retry backup '+s.Restoring+(s.RestoreSafety?' or restore safety backup '+s.RestoreSafety:'')+'.';
    }
    if (!loaded && !interrupted && !dirty) {
      scan++;
      folders.clear();
      edited.clear();
      saved=s.Active||s.Pending?s.Options:null;
      draftBase=s.Active||'';variableBase='';
      $('[data-vars]').replaceChildren();
      for(const k of s.EnvKeys||[])variableRow('Env',k);
      for(const k of s.VarKeys||[])variableRow('Vars',k);
      autoDirectory=!s.Active&&!s.Pending;
      folderChoices(s.Options?.Directory||'');
      if (s.Active||s.Pending) for(const [k,v] of Object.entries(s.Options)) {
        const field=plan.elements.namedItem(k);
        if (!field||['Env','Vars','ClearEnv'].includes(k)) continue;
        if(!v&&['LogSize','LogFiles'].includes(k)){field.value=field.defaultValue;continue}
        if(field.type==='checkbox') field.checked=v;
        else field.value=v;
      }
      $('[data-config]').open=!s.Active&&!s.Pending;
      imageMode(); loaded=true;
      document.dispatchEvent(new Event('platform-fields'));
    }
    $('[data-env]').textContent='Service overrides · '+((s.EnvKeys||[]).join(', ')||'none')+'   /   Compose variables · '+((s.VarKeys||[]).join(', ')||'none');
    renderDeployment(s,source);
    $('[data-events]').textContent=(s.Events||[]).join('\n')||'No events yet';
    $('[data-volumes]').textContent='Named volumes · '+((s.Volumes||[]).join(', ')||'none');
    versions('[data-revisions]',interrupted?[]:s.History,s.Active,'rollback');
    const backups=interrupted?(s.Backups||[]).filter(id=>id===s.Restoring||id===s.RestoreSafety):s.Backups;
    versions('[data-backups]',backups,null,'restore',s.Exported);
    if(!backups?.length)$('[data-backups]').textContent=interrupted?'':'No application backups yet.';
    root.querySelectorAll('[data-action=forget]').forEach(b=>b.hidden=interrupted);
  }
  async function refresh(view='status') {
    if (busy) return;
    if (reading) {queued=true;return;}
    const stamp=last;
    reading=true;
    try {
      const s=await request(url+'?view='+view);
      if(stamp===last){
        draw(s);
        const review=$('[data-review]');
        if(reviewing&&s.Pending===reviewing&&review.dataset.requested===reviewing&&!review.hidden&&review.dataset.focus!==reviewing){
          review.dataset.focus=reviewing;
          review.focus();
        }
      }
    }catch(e){
      if(stamp===last)availability('Unavailable',e.message+' Refresh to check the current state.');
    }
    finally{reading=false;if(queued){queued=false;refresh();}}
  }
  let initialLog=location.hash==='#docker-logs'?new URLSearchParams(location.search).get('service'):'';
  let logsReady=false;
  function logsVisible(){return logsReady&&panel?.dataset.destination==='docker-logs'&&$('[data-logbox]')?.getClientRects().length>0;}
  let logVersion=0;
  function resetLogSource(){
    logVersion++;
    const archive=$('[data-archive]');
    archive.hidden=true;
    archive.removeAttribute('href');
    archive.dispatchEvent(new Event('change'));
  }
  function filtered(){
    const q=$('[data-filter]').value.toLowerCase(),level=$('[data-level]').value;
    const rules={error:/\b(error|exception|fatal|critical|panic)\b|HTTP\/[\d.]+"?\s+[45]\d\d\b/i,warn:/\bwarn(ing)?\b/i,info:/\binfo\b/i,debug:/\bdebug\b/i};
    return logs.split('\n').filter(line=>line.toLowerCase().includes(q)&&(!level||rules[level].test(line))).join('\n');
  }
  function filter(){
    const pre=$('[data-output]');
    const follow=$('[data-follow]').checked&&pre.scrollHeight-pre.scrollTop-pre.clientHeight<24;
    const y=pre.scrollTop;
    pre.textContent=filtered()||(logs?'No matching lines':'No log lines yet.');
    pre.scrollTop=follow?pre.scrollHeight:y;
  }
  async function tail(){
    if(logging||!logsVisible())return;
    const name=$('[data-log]').value, lines=$('[data-lines]').value, release=root.snapshot?.Active;
    const version=logVersion,range=$('[data-range]').value;
    const query=new URLSearchParams({view:'logs',service:name==='*'?'':name,lines});
    const note=$('[data-log-note]'),archive=$('[data-archive]');
    $('[data-custom]').hidden=range!=='custom';
    if(!name)query.set('deployment','1');
    if(name==='*')query.set('all','1');
    if(name&&release)query.set('release',release);
    query.set('period',range);
    if(range==='custom'){
      const from=$('[data-from]').value,to=$('[data-to]').value;
      if(!from||!to||from>to){archive.hidden=true;note.textContent='Choose a start and end date in order.';return}
      query.set('from',from);
      query.set('to',to);
    }
    function enableArchive(){
      archive.hidden=Boolean(name&&!release);
      if(!archive.hidden)archive.href=url+'?'+query+'&download=1';
    }
    logging=true;
    try{
      const s=await request(url+'?'+query);
      if(version!==logVersion||release!==root.snapshot?.Active)return;
      if(s.Stage){
        archive.hidden=true;
        if(!name&&!range){logs=s.Logs||'';filter()}
        note.textContent='Deployment in progress. Downloads resume when it finishes.';
        return;
      }
      if(typeof s.Logs!=='string')throw Error('Could not verify log output. Refresh the source or choose another range.');
      logs=s.Logs;
      filter();
      note.textContent=(s.Truncated?'Preview shortened. ':'')+'Dates use '+(document.body.dataset.timezone||'UTC')+'. Timestamps are UTC. '+
        (name?'Downloads include all matching retained lines before search and level filters (gzip, up to 256 MiB).':'Deployment retains the latest 32 KiB. Choose All retained to include older undated output.');
      enableArchive();
    }catch(e){
      if(version===logVersion&&release===root.snapshot?.Active){
        archive.hidden=true;
        if(e.notice?.code==='TIMEOUT'||e.status===408||e.status===504){
          // Historical queries can exceed the preview timeout. The export
          // has a longer deadline and verifies the same release and dates.
          enableArchive();
          note.textContent='Preview timed out. Try Download range or choose a shorter period.';
          return;
        }
        if(e.status===401||e.status===403||e.details?.login){
          resetLogSource();
          logs='';
          filter();
          $('[data-follow]').checked=false;
          logsReady=false;
        }
        note.textContent=e.message;
      }
    }
    finally{logging=false;if(version!==logVersion||release!==root.snapshot?.Active)tail()}
  }
  async function run(action,fields) {
    if(busy||!ready)return;
    const active=root.snapshot?.Active;
    const resetsPlan=['restore','rollback','deploy','purge','remove','rebuild'].includes(action);
    const draftWarning=resetsPlan&&dirty?' This will discard your unreviewed deployment edits.':'';
    const data=new URLSearchParams(fields);
    data.set('action',action);data.set('_csrf',root.dataset.token);
    const headers={Accept:'application/json'};
    if(settings && action!=='install'){
      const ids=Array.from(root.querySelectorAll('input:checked'),el=>el.value);
      if(!ids.length)return message('Select at least one application.',true);
      if(!await ask(action+' all services in '+ids.length+' selected applications?'))return;
      data.set('ids',ids.join(','));data.set('confirm','BULK');
    } else if (['purge','remove','restore','install','forget'].includes(action)) {
      const word=action.toUpperCase();
      const why={forget:'Permanently delete backup '+data.get('revision')+'.',purge:'Permanently delete project volumes and backups.',remove:'Remove project containers, networks, TCP relays and their firewall rules.',restore:'Replace application data from backup '+data.get('revision')+'.',install:'Set up a dedicated rootless engine. DeployCP may add Docker’s signed repository and install Docker CE, Compose and Buildx.'};
      if(!await ask(why[action]+draftWarning,word,word))return;
      data.set('confirm',word);
    } else if(!['validate','pull','start'].includes(action)) {
      const impact={rebuild:'Rebuild from the saved live files? This skips your latest edits and may interrupt traffic.',redeploy:'Restart the pinned release without building or reading new files? Traffic may be interrupted.',backup:'Services stop briefly while named volumes are copied.',rollback:'Roll back to release '+data.get('revision')+'? Volume data will not change.',resume:'Reapply the saved service state and routing. This may interrupt traffic.',deploy:'Deploy the validated snapshot? Traffic may be interrupted.'};
      const verb=action[0].toUpperCase()+action.slice(1);
      if(action!=='deploy'&&!await ask((impact[action]||verb+' '+(data.get('service')||'all services')+'? This may interrupt traffic.')+draftWarning,verb))return;
    }
    if(busy||!ready)return;
    if(action==='deploy'&&(dirty||!data.get('revision')||data.get('revision')!==root.snapshot?.Pending||$('[data-review]').hidden))return;
    if(site&&active!==root.snapshot?.Active)return message('The deployment changed. Review it before retrying.',true);
    if(admin && ['install','deploy','rebuild','redeploy','pull','backup','restore','rollback','resume','recreate'].includes(action))headers.Prefer='respond-async';
    clearTimeout(portTimer);
    busy=true;last++;
    let complete=false;
    if(setup){
      root.closest('form').querySelector('#sa-tiles').disabled=true;
      root.closest('form').querySelector('[type=submit]').disabled=true;
    }
    if(plan)plan.inert=true;
    root.setAttribute('aria-busy','true');
    root.dispatchEvent(new Event('docker-busy'));
    const validation=action==='validate' ? $('[data-validation]') : null;
    if(validation){
      dirty=true;
      if(!directory.disabled)autoDirectory=false;
      $('[data-review]').hidden=true;
      message('');
      reviewing='';
      progress('Collecting files and validating the deployment…');
      message('Checking project files…',false,validation);
    }else message('Working on '+action+'…');
    const buttons=Array.from(root.querySelectorAll('button:enabled:not([role=switch],[role=combobox],[role=tab])'));
    buttons.forEach(b=>b.disabled=true);
    try{
      await checkingPort;
      const result=await request(url,{method:'POST',body:data,headers});
      if(validation&&(result.ok!==true||typeof result.reviewed!=='string'||!/^\d{10,20}$/.test(result.reviewed)))
        throw Error('Could not confirm the review. Your edits are still here. Check the project and review again.');
      if(result.job===undefined?result.ok!==true:!Number.isSafeInteger(result.job)||result.job<1)
        throw Error('Could not confirm the result. Check the current status before retrying.')
      if(result.job){
        const deadline=Date.now()+96*60*1000;
        for(;;){
          if(Date.now()>=deadline)throw Error('Job #'+result.job+' may still be running. Check Recent jobs before retrying.');
          await new Promise(resolve=>setTimeout(resolve,2500));
          const job=await window.panel.jobStatus(result.job,'docker.'+action);
          if(job.state==='complete')break;
          if(!['running','queued'].includes(job.state))throw Error(window.panel.jobFailure(job));
          let phase=job.stage||job.state;
          if(site){
            // Progress is optional. The job remains authoritative during a worker restart.
            const snapshot=await request(url+'?view=check').catch(()=>null);
            if(snapshot?.Stage)phase=snapshot.Stage;
            progress(phase,snapshot?.Logs);
          }
          message('Job '+job.id+' · '+phase);
        }
      }
      if(validation){
        message('',false,validation);
        reviewing=result.reviewed;
        $('[data-review]').dataset.requested=reviewing;
        plan.removeAttribute('data-unsaved');
        dirty=false;plan.elements.Env.value='';plan.elements.Vars.value='';plan.elements.ClearEnv.checked=false;plan.elements.ReplaceEnv.checked=false;
        for(const row of Array.from($('[data-vars]').children)){
          if(!row.fields.savedKey){row.remove();continue}
          row.fields.value.value='';
          row.fields.value.disabled=false;
          row.removeAttribute('data-removed');
          row.querySelector('button').textContent='Remove';
        }
        $('[data-config]').open=false;
      }
      if(resetsPlan){
        scan++;
        $('[data-config]').open=false;
        $('[data-config]').hidden=true;
        plan.removeAttribute('data-unsaved');
        plan.reset();loaded=false;dirty=false;reviewing='';changeCheck='';
        message('',false,$('[data-validation]'));
      }
      complete=true;
      const done={validate:'Files checked. Review the services before deploying.',deploy:'Deployment complete. Check the live release and service health below.',backup:'Application backup created.',rollback:'Release restored. Volume data is unchanged.',resume:'Service state and routing reapplied.'};
      message(site?(done[action]||action[0].toUpperCase()+action.slice(1)+' completed.'):'Completed · '+action);
    }catch(err){
      if(admin && action==='stop' && data.get('service') && err.status===422 && err.notice?.code==='DOCKER_DEPENDENCY' && await ask(err.message+' Override and stop this dependency?','Override and stop')){
        data.set('override','yes');
        try{
          const response=await request(url,{method:'POST',body:data,headers});
          if(response?.ok!==true)throw Error('Could not confirm the stop. Check container status.');
          message('Dependency stopped.');
        }catch(e){fail(e);}
       }else if(validation){
        $('[data-config]').open=true;
        message(err.message,true,validation);
        validation.scrollIntoView({block:'nearest'});
      }
      else {
        fail(err);
        window.panel.tell(err.notice||{kind:'error',title:err.message});
      }
    }finally{
      busy=false;progress('');if(plan)plan.inert=false;
      root.removeAttribute('aria-busy');
      root.dispatchEvent(new Event('docker-busy'));
      buttons.forEach(b=>b.disabled=false);
      if(setup){
        root.closest('form').querySelector('#sa-tiles').disabled=false;
        root.closest('form').querySelector('[type=submit]').disabled=false;
      }
      if(site){
        availability('Refreshing');
        refresh();
      }
      else if(action==='install'){if(complete)engine();}
      else overview().catch(fail);
    }
  }
  root.addEventListener('click',e=>{
    const b=e.target.closest('button[data-action]');
    if(b)run(b.dataset.action,{service:b.dataset.service||'',revision:b.dataset.revision||''});
  });
  if (!site) {
    $('[data-engine]')?.addEventListener('click',engine);
    if(setup){
      document.querySelector('.sa-tile[data-kind=docker]')?.addEventListener('change',engine);
    }else{
      overview().catch(fail);
      if(settings && root.closest('.settings-panel-active'))engine();
    }
    return;
  }
  if(plan)window.addEventListener('pagehide',()=>{
    plan.elements.Env.value='';
    plan.elements.Vars.value='';
    $('[data-vars]').querySelectorAll('input[type=password]').forEach(el=>el.value='');
  });
  plan?.addEventListener('input',e=>{
    // Reka's search text is temporary. Only submitted options and the manual path change the snapshot.
    if(!e.target.name&&e.target!==manual)return;
    changedDraft();
    if(folders.has(directory.value))autoDirectory=false;
    edited.add(e.target.name);
  });
  if(plan){
    $('[data-add-var]').onclick=()=>variableRow();
    plan.elements.ReplaceEnv.onchange=plan.elements.ClearEnv.onchange=variableMode;
    $('[data-latest]').onclick=$('[data-recheck]').onclick=()=>{
      if(busy||!ready)return;
      document.dispatchEvent(new CustomEvent('platform-navigate',{detail:'docker-deployment'}));
      if(!plan.checkValidity())$('[data-config]').open=true;
      plan.requestSubmit();
    };
    $('[data-config]').addEventListener('toggle',discover);
    $('[data-rescan]').onclick=discover;
    directory.onchange=()=>{
      autoDirectory=false;
      directory.setCustomValidity('');
      projectDefaults();
      const names=folders.get(directory.value);
      if(names && !names.includes(plan.elements.File.value))plan.elements.File.value='';
      imageMode();
      sourceHint();
    };
    manual.oninput=()=>{
      projectDefaults();
      document.dispatchEvent(new Event('platform-fields'));
    };
    plan.elements.File.onchange=()=>{
      imageMode();
      if(!directory.disabled){
        if(!folders.size)discover();
        else sourceHint();
      }
    };
    plan.addEventListener('submit',e=>{
      e.preventDefault();
      const data=new FormData(plan);
      if(!manual.disabled)data.set('Directory',manual.value);
      if(!ready||busy)return;
      try{variableFields(data)}catch(err){$('[data-config]').open=true;return message(err.message,true,$('[data-validation]'))}
      run('validate',data);
    });
  }
  root.addEventListener('docker-action',e=>{
    const {action,service}=e.detail;
    if(['start','stop','restart','recreate'].includes(action)&&service)run(action,{service});
  });
  $('[data-refresh]').onclick=()=>{changeCheck='';refresh();if(logsVisible())tail()};
  const check=document.getElementById('pg-check');
  if(site&&check){
    const state=document.getElementById('pg-deployment');
    root.addEventListener('docker-status',()=>{
      state.textContent=root.snapshot.Stage||root.snapshot.Status||'Unavailable';
    });
    check.onclick=async()=>{
      if(busy||reading)return;
      check.disabled=true;
      state.textContent='Checking…';
      try{await refresh()}finally{check.disabled=false}
    };
  }
  if($('[data-storage]'))$('[data-storage]').onclick=()=>refresh('storage');
  if($('[data-logbox]')){
    document.addEventListener('platform-section',()=>requestAnimationFrame(()=>{if(logsVisible())tail()}));
    document.addEventListener('docker-logs',event=>{
      const sel=$('[data-log]');
      sel.value=event.detail;
      sel.dispatchEvent(new Event('change'));
      document.dispatchEvent(new CustomEvent('platform-navigate',{detail:'docker-logs'}));
    });
    for(const a of root.querySelectorAll('[data-build-link]'))a.onclick=e=>{
      e.preventDefault();
      document.dispatchEvent(new CustomEvent('docker-logs',{detail:''}));
    };
    $('[data-follow]').onchange=()=>{if($('[data-follow]').checked){const pre=$('[data-output]');pre.scrollTop=pre.scrollHeight;tail();}};
    $('[data-copy-log]').onclick=async()=>{
      try{
        const text=filtered();
        if(!text)return message('No matching lines to copy.');
        await navigator.clipboard.writeText(text);
        message('Log copied.');
      }catch{message('Select the log and copy it manually.',true);}
    };
    $('[data-log]').onchange=$('[data-lines]').onchange=$('[data-range]').onchange=$('[data-from]').onchange=$('[data-to]').onchange=()=>{
      resetLogSource();
      logs='';filter();tail();
      const address=new URL(location.href);
      if($('[data-log]').value)address.searchParams.set('service',$('[data-log]').value);
      else address.searchParams.delete('service');
      history.replaceState(history.state,'',address);
    };
    $('[data-filter]').oninput=$('[data-level]').onchange=filter;
    $('[data-download]').onclick=()=>{
      const text=filtered();
      if(!text)return message('No matching lines to download.');
      const a=node('a');a.href=URL.createObjectURL(new Blob([text],{type:'text/plain'}));a.download='docker.log';a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1000);
    };
  }
  function visible(){return !document.hidden && root.getClientRects().length>0;}
  const panel=root.closest('[data-panel]');
  const checkVisible=()=>{if(visible()&&!loaded&&!reading)refresh();};
  if(panel)new MutationObserver(checkVisible).observe(panel,{attributes:true,attributeFilter:['class','hidden','style']});
  checkVisible();
  setInterval(()=>{if(visible()&&!busy)refresh()},15000);
  if($('[data-logbox]'))setInterval(()=>{if(visible()&&!busy&&$('[data-follow]').checked)tail()},4000);
}));
