(() => {
  const form=document.querySelector('#dc-database');
  const get=selector=>form.querySelector(selector);
  const tables=get('[data-tables]'), block=get('[data-results]'), status=get('output'), result=get('pre');
  const session=get('[data-session]');
  let busy=false;
  function show(message,text='',error=false){
    block.hidden=false;
    status.toggleAttribute('data-error',error);
    status.textContent=message;
    result.hidden=!text;
    result.textContent=text;
  }
  function reset(){
    session.textContent='No credentials verified';
    block.hidden=true;
    result.textContent=status.textContent='';
    tables?.replaceChildren();
  }
  form.addEventListener('reset',reset);
  window.addEventListener('pagehide',()=>form.reset());
  form.addEventListener('input',event=>{
    if(['database','user','password'].includes(event.target.name))reset();
  });
  form.addEventListener('submit',async event=>{
    event.preventDefault();
    const button=event.submitter;
    if(busy || !button?.value)return;
    const mode=button.value;
    const data=new FormData();
    for(const name of ['_csrf','user','password','database']){
      const field=form.elements.namedItem(name);
      if(field)data.set(name,field.value);
    }
    data.set('mode',mode);
    if(mode==='preview')data.set('table',button.dataset.table);
    if(mode==='query'){
      const sql=form.elements.sql.value;
      if(!sql.trim())return show('Enter SQL first.','',true);
      const question='Execute this SQL against '+data.get('database')+'? It may change data.';
      if(!(window.panel.ask?await window.panel.ask(question,{title:'Run SQL?',cta:'Run SQL'}):confirm(question)))return;
      data.set('sql',sql);
      data.set('confirm','RUN');
    }
    if(mode==='import'){
      const file=form.elements.dump.files[0];
      if(!file || !file.size || file.size>3*1024*1024)return show('Select a SQL file up to 3 MiB.','',true);
      const question='Import into '+data.get('database')+'? This can replace existing data.';
      if(!(window.panel.ask?await window.panel.ask(question,{title:'Import SQL?',cta:'Import SQL',expected:'IMPORT'}):prompt(question+' Type IMPORT to continue.')==='IMPORT'))return;
      data.set('dump',file);
      data.set('confirm','IMPORT');
    }
    if(busy)return;
    busy=true;
    session.textContent='Checking access…';
    form.setAttribute('aria-busy','true');
    form.querySelectorAll('input,textarea,button').forEach(el=>el.disabled=true);
    show('Contacting database…');
    try{
      const response=await fetch(location.pathname,{method:'POST',body:data,cache:'no-store',redirect:'error',headers:{Accept:'application/json','X-CSRF-Token':data.get('_csrf')}});
      if(mode==='export' && response.ok && response.headers.get('content-type')?.startsWith('application/octet-stream')){
        const dump=await response.blob();
        if(!dump.size)throw window.panel.responseError(response);
        const a=document.createElement('a');
        a.href=URL.createObjectURL(dump);
        a.download=data.get('database')+'.sql';
        a.click();
        setTimeout(()=>URL.revokeObjectURL(a.href),30000);
        session.textContent='Access verified';
        show('SQL export download started.');
        return;
      }
      const reply=await response.json().catch(()=>null);
      if(!response.ok || reply?.ok===false || mode==='export' || typeof reply?.result!=='string')throw window.panel.responseError(response,reply);
      session.textContent='Access verified';
      if(mode==='tables'){
        tables.replaceChildren();
        const rows=reply.result.split(/\r?\n/).filter(Boolean);
        for(const name of rows.slice(0,500)){
          const b=document.createElement('button');
          b.type='submit';b.value='preview';b.dataset.table=name;b.textContent=name;b.className='btn btn-ghost';
          if(!/^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,62}$/.test(name)){b.disabled=true;b.title='Use SQL editor for this table';}
          tables.append(b);
        }
        show(rows.length+' tables found.'+(reply.truncated||rows.length>500?' List shortened.':''));
      }else{
        show((mode==='preview'?'Preview of '+button.dataset.table:'Completed')+(reply.truncated?' · Output limited to 32 KiB':''),reply.result);
        if(mode==='import'){form.elements.dump.value='';tables.replaceChildren();}
      }
    }catch(err){
      session.textContent='Request failed';
      const uncertain=!err.notice||err.status>=500||err.notice.code==='UNCONFIRMED';
      const check=uncertain&&['import','query'].includes(mode)?' Verify the database contents before submitting again.':'';
      show((err.notice?err.message:'Could not confirm the database request. Check your connection.')+check,'',true);
    }
    finally{
      busy=false;
      form.removeAttribute('aria-busy');
      form.querySelectorAll('input,textarea,button:not([title])').forEach(el=>el.disabled=false);
    }
  });
})();
