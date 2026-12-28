// Keep the Docker client independent of the host shell and Docker socket.
document.querySelectorAll('[data-docker]').forEach(root => {
  const $ = s => root.querySelector(s);
  const site = root.dataset.docker === 'site', settings = root.dataset.docker === 'settings';
  const setup = root.dataset.docker === 'setup';
  const admin = setup || settings || root.dataset.role === 'admin';
  const url = site ? '/websites/' + root.dataset.id + '/docker' : '/settings/docker';
  let busy = false, reading = false, loaded = false, last = 0, logs = '', logging = false, dirty = false, queued = false;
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
  async function request(path, opts) {
    const res = await fetch(path, {cache:'no-store',...opts});
    const data = await res.json().catch(() => null);
    if (!data || !res.ok) throw Object.assign(Error(data?.error || (res.status===409 ? 'Another operation is running.' : 'Request failed. Check your session and the host service.')), {status:res.status});
    return data;
  }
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
        [m.Status,m.Running+'/'+m.Total+' running',m.Available ? m.CPU.toFixed(1)+'% CPU · '+m.Memory.toFixed(1)+' MiB' : '',new Date(m.At).toLocaleString()].filter(Boolean).join(' · ')));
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
  function versions(sel, ids, active, op, exported) {
    $(sel).replaceChildren(...(ids||[]).map(id => {
      const line=node('div',null,'dc-row dc-bar');
      line.append(node('span',(op==='restore'?'Backup ':'Release ')+id));
      line.append(id===active ? node('strong','Active') : command(op==='restore'?'Restore':'Roll back',op,'',id));
      if(op==='restore' && id!==exported)line.append(command('Delete backup','forget','',id));
      return line;
    }));
  }
  function row(r,active) {
    const line=node('div',null,'dc-row');
    const bar=node('div',null,'dc-bar');
    bar.append(node('strong',r.Name),node('span',r.State+' · '+r.Health,'badge '+(r.State==='running'&&r.Health!=='unhealthy'?'badge-ok':'badge-neutral')));
    if(r.Engine && active && r.State==='running' && root.dataset.tools?.split(' ').includes(r.Engine)){
      const manage=node('a',r.Engine==='redis'?'Redis diagnostics':'Manage database','btn btn-primary');
      manage.href=url+'/'+r.Engine+'/'+encodeURIComponent(r.Name)+'/'+active;
      bar.append(manage);
    }
    if (root.dataset.role!=='user' && !r.Job) {
      if(r.State==='running') {
        bar.append(command('Restart','restart',r.Name),command('Stop','stop',r.Name));
      } else bar.append(command('Start','start',r.Name));
      if(admin) bar.append(command('Recreate','recreate',r.Name));
    }
    line.append(bar,node('small',[r.Image,r.Job?'Job':r.Required?'Required':'Optional',r.Restarts+' restarts',r.OOM?'Out of memory':'',r.Exit?'Exit '+r.Exit:'',r.Started?'Started '+new Date(r.Started).toLocaleString():''].filter(Boolean).join(' · ')));
    line.append(node('small',[r.CPU?'CPU '+r.CPU:'',r.Memory?'RAM '+r.Memory:'',r.Network?'Network '+r.Network:'',r.IO?'Disk I/O '+r.IO:'',r.Pids?'PIDs '+r.Pids:'',r.Size?(Number(r.Size)/1048576).toFixed(2)+' MiB writable':''].filter(Boolean).join(' · ')));
    return line;
  }
  const relayBox=$('[data-relays]'), relayForm=$('[data-relay-form]');
  let relayRows=[], relayActive='', relayVersion=0, portTimer, editing, checkingPort=Promise.resolve();
  function relayMessage(text,error=false){message(text,error,$('[data-relay-message]'));}
  function portCheck(text,error=false){message(text,error,$('[data-port-check]'));}
  function relayButton(text,click){
    const button=node('button',text,'btn btn-ghost');
    button.type='button';
    button.onclick=click;
    return button;
  }
  function closeRelay(){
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
    $('[data-public-access]').hidden=privateOnly;
    $('[data-local-help]').hidden=!privateOnly;
  }
  function editRelay(service,existing){
    closeRelay();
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
    (existing?(existing.Local?target:sources):target.value?port:target).focus();
  }
  function relayPost(action,fields){
    const body=new URLSearchParams(fields);
    body.set('action','relay-'+action);
    body.set('_csrf',root.dataset.token);
    return request(url,{method:'POST',body,headers:{Accept:'application/json'}});
  }
  async function saveRelay(action,fields){
    if(busy)return;
    if(action==='edit' && editing.existing.Local && Number(fields.target)===editing.existing.Target){
      closeRelay();
      relayMessage('Destination unchanged. SSH permissions were preserved.');
      return;
    }
    if(action==='remove' && !confirm('Remove the relay on port '+fields.port+'? This closes connections, revokes associated SSH access and firewall rules and releases the port.'))return;
    if(action==='disable' && !confirm('Close active connections and revoke associated SSH access and firewall rules? Port '+fields.port+' stays reserved.'))return;
    if(action==='edit' && editing.existing.Enabled && !confirm(editing.existing.Local?'Changing this destination revokes its SSH permissions and closes affected sessions. Continue?':'Apply the new settings and reconnect the relay? Existing connections will close.'))return;
    clearTimeout(portTimer);
    busy=true;
    relayVersion++;
    last++;
    relayBox.inert=true;
    relayMessage('Applying relay settings…');
    try{
      await checkingPort;
      await relayPost(action,fields);
      closeRelay();
      relayMessage('Port '+fields.port+' · '+({add:'Relay enabled',edit:'Changes saved',enable:'Relay enabled',disable:'Disabled, port reserved',remove:'Relay removed'})[action]);
    }catch(e){relayMessage(e.message,true);}
    finally{busy=false;relayBox.inert=false;loadRelays();}
  }
  if(relayBox){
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
        block.append(actions);
        list.append(block);
      }
      if(relays.some(r=>!r.Local))list.append(node('small','Use the server IP if the panel hostname is proxied. Check any provider firewall separately.'));
    }catch(e){
      if(version!==relayVersion)return;
      relayBox.hidden=false;
      $('[data-relay-count]').textContent='Unavailable';
      $('[data-relay-list]').replaceChildren(node('p',e.message));
    }
  }
  const plan=$('[data-plan]');
  const directory=plan?.elements.Directory, manual=$('[data-directory]');
  const folders=new Map();
  const edited=new Set();
  let scan=0, autoDirectory=false, saved;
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
  }
  function draw(s) {
    if(s.Stage){$('[data-state]').textContent=s.Stage;return;}
    $('[data-state]').textContent=s.Stage||s.Status;
    const interrupted=s.Status==='Interrupted';
    $('[data-release]').textContent=interrupted?'Check Backups and recovery before resuming.':s.Active?s.Primary+' · localhost '+(s.Port||'offline')+' → '+s.Target:'';
    root.querySelectorAll('[data-live]').forEach(el=>el.hidden=!s.Active||interrupted);
    const rows=s.Rows||[];
    $('[data-rows]').replaceChildren(...rows.map(r=>row(r,interrupted?null:s.Active)));
    if ($('[data-log]')) {
      const sel=$('[data-log]'), prev=sel.value;
      sel.replaceChildren(new Option('Deployment',''),...rows.map(r=>new Option(r.Name,r.Name)));
      if(rows.some(r=>r.Name===prev))sel.value=prev;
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
    $('[data-action=resume]').hidden=!!s.Restoring;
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
      autoDirectory=!s.Active&&!s.Pending;
      folderChoices(s.Options?.Directory||'');
      if (s.Active||s.Pending) for(const [k,v] of Object.entries(s.Options)) {
        const field=plan.elements.namedItem(k);
        if (!field||k==='Env'||k==='Vars'||k==='ClearEnv') continue;
        if(field.type==='checkbox') field.checked=v;
        else field.value=v;
      }
      $('[data-config]').open=!s.Active&&!s.Pending;
      imageMode(); loaded=true;
    }
    $('[data-env]').textContent='Service overrides · '+((s.EnvKeys||[]).join(', ')||'none')+'   /   Compose variables · '+((s.VarKeys||[]).join(', ')||'none');
    $('[data-review]').hidden=!s.Pending||dirty||interrupted;
    $('[data-review] span').textContent=[s.Source,(s.Services||[]).join(', '),'Snapshot '+s.Pending,'Panel variables '+((s.PendingKeys||[]).join(', ')||'none')].join(' · ');
    $('[data-action=deploy]').dataset.revision=s.Pending;
    $('[data-events]').textContent=(s.Events||[]).join('\n')||'No events yet';
    $('[data-volumes]').textContent='Named volumes · '+((s.Volumes||[]).join(', ')||'none');
    versions('[data-revisions]',interrupted?[]:s.History,s.Active,'rollback');
    const backups=interrupted?(s.Backups||[]).filter(id=>id===s.Restoring||id===s.RestoreSafety):s.Backups;
    versions('[data-backups]',backups,null,'restore',s.Exported);
    if(interrupted)root.querySelectorAll('[data-action=forget]').forEach(b=>b.hidden=true);
  }
  async function refresh(view='status') {
    if (busy) return;
    if (reading) {queued=true;return;}
    const stamp=last;
    reading=true;
    try {
      const s=await request(url+'?view='+view);
      if(stamp===last)draw(s);
    }catch(e){if(stamp===last){$('[data-state]').textContent='Unavailable';fail(e);relayActive='';relayRows=[];loadRelays();}}
    finally{reading=false;if(queued){queued=false;refresh();}}
  }
  async function history() {
    const data=(await request(url+'?view=history')).reverse().filter(m=>m.Available);
    const el=$('[data-history]');
    el.textContent=data.length?'Samples from '+new Date(data[0].At).toLocaleString()+' to '+new Date(data.at(-1).At).toLocaleString():'Waiting for a running container sample.';
    for (const key of ['CPU','Memory']) {
      if(!data.length)break;
      const vals=data.map(m=>m[key]), max=Math.max(...vals), unit=key==='CPU'?'%':' MiB';
      const canvas=node('canvas');canvas.width=960;canvas.height=120;
      const ctx=canvas.getContext('2d');ctx.fillStyle=getComputedStyle(el).getPropertyValue('--primary');
      vals.forEach((v,i)=>ctx.fillRect(960*i/vals.length,120,Math.ceil(960/vals.length),-Math.max(1,118*v/(max||1))));
      el.append(node('p',key+' · '+vals.at(-1).toFixed(1)+unit+' now · peak '+max.toFixed(1)+unit),canvas);
    }
  }
  function filter(){
    const q=$('[data-filter]').value.toLowerCase(), pre=$('[data-output]');
    pre.textContent=logs.split('\n').filter(l=>l.toLowerCase().includes(q)).join('\n')||'No matching lines';
    if($('[data-follow]').checked)pre.scrollTop=pre.scrollHeight;
  }
  async function tail(){
    if(logging||!$('[data-logbox]')?.open)return;
    const name=$('[data-log]').value, lines=$('[data-lines]').value;
    logging=true;
    try{
      const s=await request(url+'?view=logs&service='+encodeURIComponent(name)+'&lines='+lines);
      if(name===$('[data-log]').value && lines===$('[data-lines]').value && !s.Stage){logs=s.Logs||'';filter();}
    }catch(e){fail(e);}
    finally{logging=false;if(name!==$('[data-log]').value||lines!==$('[data-lines]').value)tail();}
  }
  async function run(action,fields) {
    if(busy)return;
    const data=new URLSearchParams(fields);
    data.set('action',action);data.set('_csrf',root.dataset.token);
    const headers={Accept:'application/json'};
    if(settings && action!=='install'){
      const ids=Array.from(root.querySelectorAll('input:checked'),el=>el.value);
      if(!ids.length)return message('Select at least one application.',true);
      if(!confirm(action+' all services in '+ids.length+' selected applications?'))return;
      data.set('ids',ids.join(','));data.set('confirm','BULK');
    } else if (['purge','remove','restore','install','forget'].includes(action)) {
      const word=action.toUpperCase();
      const why={forget:'Permanently delete backup '+data.get('revision')+'.',purge:'Permanently delete project volumes and backups.',remove:'Remove project containers, networks, TCP relays and their firewall rules.',restore:'Replace application data from backup '+data.get('revision')+'.',install:'Set up a dedicated rootless engine. DeployCP may add Docker’s signed repository and install Docker CE, Compose and Buildx.'};
      if(prompt(why[action]+' Type '+word+' to continue.')!==word)return;
      data.set('confirm',word);
    } else if(!['validate','pull','start'].includes(action)) {
      if(!confirm(action+' '+(data.get('service')||'the application')+'? This can interrupt traffic. Rollback leaves volume data unchanged.'))return;
    }
    if(admin && ['install','deploy','rebuild','redeploy','pull','backup','restore','rollback','resume','recreate'].includes(action))headers.Prefer='respond-async';
    clearTimeout(portTimer);
    busy=true;last++;
    let complete=false;
    if(setup){
      root.setAttribute('aria-busy','true');
      root.closest('form').querySelector('[type=submit]').disabled=true;
    }
    if(plan)plan.inert=true;
    const validation=action==='validate' ? $('[data-validation]') : null;
    if(validation){
      dirty=true;
      if(!directory.disabled)autoDirectory=false;
      $('[data-review]').hidden=true;
      message('');
      message('Validating snapshot…',false,validation);
    }else message('Working on '+action+'…');
    root.querySelectorAll('button').forEach(b=>b.disabled=true);
    try{
      await checkingPort;
      const result=await request(url,{method:'POST',body:data,headers});
      if(result.job){
        for(;;){
          await new Promise(resolve=>setTimeout(resolve,2500));
          const job=(await request('/settings/jobs')).find(j=>j.id===result.job);
          if(!job)throw Error('Check operation history for job '+result.job);
          if(job.state==='complete')break;
          if(!['running','queued'].includes(job.state))throw Error(job.detail||'Operation failed. Check deployment logs.');
          let phase=job.stage||job.state;
          if(site){
            const snapshot=await request(url+'?view=check');
            if(snapshot.Stage)phase=snapshot.Stage;
          }
          message('Job '+job.id+' · '+phase);
        }
      }
      if(validation){
        message('',false,validation);
        dirty=false;plan.elements.Env.value='';plan.elements.Vars.value='';plan.elements.ClearEnv.checked=false;$('[data-config]').open=false;
      }
      if(['restore','rollback','deploy','purge','remove','rebuild'].includes(action)){
        scan++;
        $('[data-config]').open=false;
        $('[data-config]').hidden=true;
        plan.reset();loaded=false;dirty=false;
        message('',false,$('[data-validation]'));
      }
      complete=true;
      message('Completed · '+action);
    }catch(err){
      if(admin && action==='stop' && err.message.includes('required by') && confirm(err.message+' Override and stop this dependency?')){
        data.set('override','yes');
        try{await request(url,{method:'POST',body:data,headers});message('Dependency stopped.');}catch(e){fail(e);}
      }else if(validation)message(err.message,true,validation);
      else fail(err);
    }finally{
      busy=false;if(plan)plan.inert=false;
      root.querySelectorAll('button').forEach(b=>b.disabled=false);
      if(setup){
        root.removeAttribute('aria-busy');
        root.closest('form').querySelector('[type=submit]').disabled=false;
      }
      if(site)refresh();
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
      document.querySelector('.sa-tile[data-kind=docker]')?.addEventListener('click',engine);
    }else{
      overview().catch(fail);
      if(settings && root.closest('.settings-panel-active'))engine();
    }
    return;
  }
  if(plan)window.addEventListener('pagehide',()=>{
    plan.elements.Env.value='';
    plan.elements.Vars.value='';
  });
  plan?.addEventListener('input',e=>{
    dirty=true;
    if(folders.has(directory.value))autoDirectory=false;
    edited.add(e.target.name);
    $('[data-review]').hidden=true;
    message('',false,$('[data-validation]'));
  });
  if(plan){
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
    manual.oninput=projectDefaults;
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
      run('validate',data);
    });
  }
  $('[data-refresh]').onclick=()=>refresh();
  if($('[data-storage]'))$('[data-storage]').onclick=()=>refresh('storage');
  $('[data-history]').parentElement.ontoggle=e=>{if(e.target.open)history().catch(fail);};
  if($('[data-logbox]')){
    $('[data-logbox]').ontoggle=tail;
    $('[data-log]').onchange=$('[data-lines]').onchange=()=>{logs='';filter();tail();};
    $('[data-filter]').oninput=filter;
    $('[data-download]').onclick=()=>{
      const a=node('a');a.href=URL.createObjectURL(new Blob([logs],{type:'text/plain'}));a.download='docker.log';a.click();setTimeout(()=>URL.revokeObjectURL(a.href),1000);
    };
  }
  function visible(){return !document.hidden && root.getClientRects().length>0;}
  const panel=root.closest('[data-panel]');
  const checkVisible=()=>{if(visible()&&!loaded&&!reading)refresh();};
  if(panel)new MutationObserver(checkVisible).observe(panel,{attributes:true,attributeFilter:['class','hidden','style']});
  checkVisible();
  setInterval(()=>{if(visible()&&!busy){refresh();if($('[data-follow]')?.checked)tail();}},15000);
});
