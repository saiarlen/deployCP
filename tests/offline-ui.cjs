// Run with generated test fixtures, playwright-core and a local Chrome.
// The test browser receives no real panel data or external network access.
const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const path = require("node:path");
const {readFile} = require("node:fs/promises");
const fixtures = process.env.DEPLOYCP_RENDER_FIXTURES;
assert(fixtures && path.isAbsolute(fixtures), "Set DEPLOYCP_RENDER_FIXTURES");
const assets = path.resolve(process.env.DEPLOYCP_TEST_ASSETS || path.join(__dirname, "../frontend/assets"));
const cases = [
  ["docker","docker","Docker"],
  ["postgresdb","","Connection"],
  ["redisdb","","Connection"],
  ["create", "", "#sa-tiles"],
  ["services", "services", "#service-search"],
  ["general", "general", "Panel identity"],
  ["users", "users", "Add user"],
  ["events", "events", "Panel access logs"],
  ["panel-log", "", "#ui-root [data-log-export]"],
  ["ports", "ports", "Runtime usage"],
  ["security", "security", "Database tools"],
  ["firewall", "firewall", "Sync SSH ports"],
  ["enroll", "", "Two-factor authentication required"],
  ["profile", "", "Account details"],
  ["access", "settings", "Site access"],
  ["legacy-site", "settings", "Website directory"],
  ["site", "ssl", "Domains"],
  ["node", "ssl", "Domains"],
  ["site", "security", "IP Access Control"],
  ["site", "varnish", "Purge Cache"],
  ["site", "vhost", "Nginx Vhost Configuration"],
  ["site", "databases", "Redis"],
  ["site", "ssh", "SSH Users"],
  ["site", "file-manager", "#fm-btn-upload"],
  ["site", "cron-jobs", "#cron-panel-title"],
  ["site-limited", "cron-jobs", "#cron-panel-title"],
  ["site", "logs", "#log-viewer"],
  ["node", "runtime", "Resource limits and restart policy"],
  ["node", "security", "IP Access Control"],
  ["node", "operations", "Git deploy"],
  ["go", "operations", "Git deploy"],
  ["php", "runtime", "PHP Runtime"],
  ["phpcustom", "runtime", "PHP Runtime"],
  ["phpcustom", "varnish", "Purge Cache"],
  ["python", "runtime", "Python environment"],
  ["pending", "runtime", "Runtime Setup"],
  ["operations", "operations", "Health overview"],
];

async function check(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 860}, offline: true});
  const failures = [];
  page.on("console", message => { if(message.text().includes("icon name was not found")) failures.push(message.text()); });
  page.on("pageerror", error => failures.push(error.message));
  let fileRequests = [], certificatePosts = 0;
  let relays=[], relayRevision=0, checkingPort=false, holdPortCheck;
  let freshProject=false, freshPending='', sources=['apps/shop/compose.yaml','apps/shop/Dockerfile','tools/Dockerfile'];
  let rejectComposeName=true;
  const backupPosts = [], sqlPosts = [], edits = [];
  const quoted = 'draft "A" <b>v1.txt';
  let testFolders = false, slowFolder;
  const replacements = [];
  let current, attempts = 0, logLists = 0, interrupted=false, validated=false, bulkActions=0, installs=0, engineReady=false, settingsReady=false;
  let sample, logFailure = 0;
  const accessLine = '  127.0.0.1 "GET /path?a=1&b=2 HTTP/1.1" 200 54 <em>literal</em>  ';
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== "http://deploycp.invalid") {
      failures.push("Unexpected remote origin " + url.origin);
      return route.abort();
    }
    if(url.searchParams.get('download')==='1' && (url.pathname.endsWith('/log-content') || url.pathname==='/panel-log' || url.searchParams.get('view')==='logs' || url.searchParams.get('tab')==='events')){
      return route.fulfill({contentType:'application/gzip',headers:{'Content-Disposition':'attachment; filename="worker.log.gz"'},body:require('node:zlib').gzipSync('full fixture')});
    }
    if(url.pathname.endsWith('/forwarding')){
      assert.equal(req.method(),'GET');
      return route.fulfill({json:{enabled:true,revision:'reviewed',unavailable:[13307],choices:[{Key:"mariadb:3306:1:studio:",Label:"MariaDB",Port:3306,Selected:true},{Key:"redis:6381:1::",Label:"Redis",Port:6381,Selected:false}]}});
    }
    if (['/postgresdb','/redisdb'].includes(url.pathname) && req.method()==='POST'){
      const body=req.postDataBuffer().toString();
      assert.match(body,/name="password"/);
      assert.match(body,/name="_csrf"/);
      const mode=body.match(/name="mode"\r\n\r\n(\w+)/)[1];
      if(mode==='query') assert.match(body,/RUN/);
      if(mode==='import') assert.match(body,/IMPORT/);
      if(mode==='export')return route.fulfill({contentType:'application/octet-stream',body:'SELECT 1;'});
      return route.fulfill({json:{result:mode==='tables'?'orders\n':mode+' <em>literal</em>'}});
    }
    if (/^\/websites\/\d+\/docker$/.test(url.pathname)) {
      if(req.method()==='POST'){
        const form=new URLSearchParams(req.postData());
        assert(form.get('_csrf'));
        if(form.get('action').startsWith('relay-')){
          const port=Number(form.get('port'));
          if(port===32100)return route.fulfill({status:422,json:{error:'Port 32100 belongs to studio.test.'}});
          assert.equal(port,13306);
          assert(!checkingPort,'Overlapping port check and relay action');
          if(['relay-add','relay-enable','relay-edit'].includes(form.get('action')))assert.equal(form.get('active'),'1827791095001');
          else assert(!form.has('active'));
          if(relays.length)assert.equal(form.get('revision'),relays[0].Revision);
          switch(form.get('action')){
            case 'relay-check':
              checkingPort=true;
              if(holdPortCheck)await holdPortCheck;
              checkingPort=false;
              break;
            case 'relay-add':
              assert.equal(form.get('target'),'5432');
              assert.equal(form.get('service'),'worker');
              if(form.get('local')==='on'){
                assert(!form.has('sources'));
                relays=[{Port:port,Service:'worker',Target:5432,Enabled:true,Local:true,Status:'Active',Sources:null}];
                break;
              }
              assert.equal(form.get('local'),'off');
              assert.equal(form.get('sources'),'203.0.113.10, 192.168.1.0/24');
              relays=[{Port:port,Service:'worker',Target:5432,Enabled:true,Status:'Active',Sources:['203.0.113.10','192.168.1.0/24']}];
              break;
            case 'relay-edit':relays[0].Sources=[form.get('sources')];break;
            case 'relay-disable':Object.assign(relays[0],{Enabled:false,Status:'Disabled'});break;
            case 'relay-enable':Object.assign(relays[0],{Enabled:true,Status:'Active'});break;
            case 'relay-remove':relays=[];break;
            default:assert.fail('unexpected relay operation');
          }
          if(relays.length)relays[0].Revision=String(++relayRevision);
          return route.fulfill({json:{ok:true}});
        }
        if(form.get('action')==='deploy'){
          assert.equal(form.get('revision'),'1827791095100');
          return route.fulfill({json:{ok:true}});
        }
        assert.equal(form.get('action'),'validate');
        if(form.get('File')==='compose.yaml'&&form.get('Directory')===''){
          assert.equal(form.get('revision'),'1827791095001');
          assert.equal(form.get('MergeEnv'),'on');
          assert.equal(form.get('Vars'),'');
          if(validated)assert.equal(form.get('MergeFrom'),'1827791095100');
          validated=true;
          return route.fulfill({json:{ok:true,reviewed:'1827791095100'}});
        }
        if(freshProject){
          assert.deepEqual(form.getAll('Directory'),['deep/project']);
          assert.equal(form.get('File'),'Dockerfile');
          freshPending='1827791095101';
          return route.fulfill({json:{ok:true,reviewed:freshPending}});
        }
        if(form.get('MergeEnv')==='on'){
          assert.equal(form.get('RemoveEnv'),'web.SECRET');
          return route.fulfill({status:422,json:{error:'The project directory or image repository changed. Replace or explicitly clear saved variables before validating.'}});
        }
        assert.equal(form.get('ReplaceEnv'),'on');
        assert.equal(form.get('RemoveEnv'),null);
        assert.equal(form.get('Vars'),'DB_PASSWORD=ui-test');
        assert.equal(form.get('Env'),'worker.LOG=warn\nweb.EXTRA=fixture-value');
        assert.equal(form.get('Directory'),'apps/shop');
        assert.equal(form.get('File'),'');
        assert.equal(form.get('Port'),'0');
        assert.equal(form.get('Primary'),'');
        if(rejectComposeName){
          rejectComposeName=false;
          return route.fulfill({status:422,json:{error:'Remove the top-level name: field from the Compose file and validate again. DeployCP assigns the project name.'}});
        }
        validated=true;
        return route.fulfill({json:{ok:true,reviewed:'1827791095100'}});
      }
      if(url.searchParams.get('view')==='relays')return route.fulfill({json:relays});
      if(url.searchParams.get('view')==='changes')return route.fulfill({json:{Changed:true}});
      if(url.searchParams.get('view')==='sources')return route.fulfill({json:{Sources:sources}});
      if(freshProject)return route.fulfill({json:{Status:'Awaiting deployment',Pending:freshPending,Review:{Base:''},Options:{File:'Dockerfile',Directory:'deep/project'}}});
      if(url.searchParams.get('view')==='history')return route.fulfill({json:[{At:new Date(Date.now()-7200000),CPU:4,Memory:120,Available:true}]});
      if(url.searchParams.get('view')==='logs')return route.fulfill({json:{Logs:'<em>literal</em>\n[web] ERROR fixture timeout\n[worker] INFO healthy'}});
      if(interrupted)return route.fulfill({json:{Status:'Interrupted',Restoring:'1827791095100',RestoreSafety:'1827791095200',Backups:['1827791095200','1827791095100','1827791094900'],History:['1827791095001']}});
      return route.fulfill({json:{Pending:validated?'1827791095100':'',Review:{Base:'1827791095001',Overrides:['web.SECRET'],Changes:['Modified  api/settings.py'],Count:1},EnvKeys:['web.SECRET'],PendingKeys:['worker.LOG','DB_PASSWORD'],Services:['web','worker'],Source:'apps/shop/compose.yaml · web',Active:'1827791095001',Status:'Healthy',Primary:'web',Port:32100,Target:8080,Options:{Port:8080,File:'compose.yaml',Primary:'web'},History:['1827791095001','1827791094001'],Rows:['web','worker'].map(Name=>({Name,TCPPorts:Name==='worker'?[5432]:[8080],Engine:Name==='worker'?'postgres':'',State:'running',Health:'healthy',Restarts:0,Required:true,Image:'studio:stable',CPU:'4%',Memory:'120 MiB / 512 MiB',Network:'1 MB / 2 MB',IO:'8 MB / 4 MB',Pids:8}))}});
    }
    if (url.pathname==='/settings/jobs' && current==='services' && installs===3) {
      settingsReady=true;
      return route.fulfill({json:[{id:81,kind:'docker.install',state:'complete'}]});
    }
    if (url.pathname==='/settings/jobs' && current==='create') {
      engineReady=installs===2;
      return route.fulfill({json:[{id:81,kind:'docker.install',state:engineReady?'complete':'failed',detail:'Check package sources.'}]});
    }
    if (url.pathname==='/settings/docker') {
      if(req.method()==='POST'){
        const f=new URLSearchParams(req.postData());
        if(f.get('action')==='install'){
          assert.equal(current,installs===2?'services':'create');
          assert.equal(f.get('confirm'),'INSTALL');
          assert.equal(req.headers().prefer,'respond-async');
          assert(f.get('_csrf')); installs++;
          return route.fulfill({json:{job:81}});
        }
        assert.equal(++bulkActions,1);assert.equal(f.get('confirm'),'BULK');assert.equal(f.get('ids'),'7');
        assert.equal(f.get('action'),'start');assert(f.get('_csrf'));
        return route.fulfill({json:{ok:true}});
      }
      if(url.searchParams.get('view')==='engine' && ((current==='create' && !engineReady) || (current==='services' && !settingsReady)))return route.fulfill({status:422,json:{error:'Enable rootless Docker hosting in Settings → Services first.'}});
      if(url.searchParams.get('view')==='engine')return route.fulfill({json:{Version:'28.1',Compose:'2.37',Buildx:'buildx'}});
      return route.fulfill({json:[{ID:7,URL:'/platforms/7#docker',Name:'studio.test',Sample:{Status:'Healthy',Running:2,Total:2,At:new Date()}}]});
    }
    if (url.pathname.endsWith('/elfinder')) {
      if (req.headers()['content-type'].startsWith('multipart/form-data')) {
        const body = req.postDataBuffer();
        assert(body.length < 1024 * 1024);
        const fields = body.subarray(0, 1100).toString();
        assert.match(fields,/name="_csrf"\r\n\r\n[^\r]+/);
        if (fields.includes('filename="invalid.txt"')) return route.fulfill({json:{added:'invalid'}});
        if (fields.includes('filename="draft.txt"')) {
          const replace = /name="overwrite"\r\n\r\n1/.test(fields);
          const offset = Number(fields.match(/name="offset"\r\n\r\n(\d+)/)?.[1] || 0);
          replacements.push([offset,replace]);
          if (testFolders) assert.match(fields, /name="target"\r\n\r\nfast\r\n/);
          if (!replace) return route.fulfill({json:{conflict:true,error:'File exists'}});
          if (fields.includes('upload-chunk') && !offset) return route.fulfill({json:{next:786432}});
          if (testFolders) return route.fulfill({json:{error:'Write failed'}});
          return route.fulfill({json:{added:[{name:'draft.txt'}]}});
        }
        assert.match(fields, /upload-chunk/);
        const offset = Number(fields.match(/name="offset"\r\n\r\n(\d+)/)[1]);
        fileRequests.push(offset);
        return route.fulfill({json:offset === 5 * 768 * 1024 ? {added:[{name:'test.bin'}]} : {next:offset+768*1024}});
      }
      const body = new URLSearchParams(req.postData());
      const cmd = body.get('cmd');
      assert(body.get('_csrf'));
      fileRequests.push(cmd);
      if (cmd === 'rename' || cmd === 'mkfile') return route.fulfill({json:{error:'That name is already in use. Choose another name.'}});
      if (cmd === 'rm') return route.fulfill({json:{removed:[],error:'Deletion stopped. Check the remaining items and folder permissions.'}});
      if (cmd === 'chmod') return route.fulfill({json:{changed:[]}});
      if (cmd === 'open' && testFolders) {
        const folder = body.get('target');
        if (folder === 'slow') { slowFolder = route; return; }
        if (folder === 'fast') return route.fulfill({json:{cwd:{hash:'fast',phash:'l1_Lw'},options:{path:'/fast'},
          files:[{name:quoted,hash:'quoted',mime:'text/plain'}]}});
        return route.fulfill({json:{cwd:{hash:'l1_Lw'},options:{path:'/'},
          files:['fast','slow'].map(name=>({name,hash:name,mime:'directory'}))}});
      }
      if (cmd === 'get') return route.fulfill({json:{content:'\ufefforiginal', revision:'r1'}});
      if (cmd === 'put') {
        assert.equal(body.get('revision'),edits.length < 2 ? 'r1' : 'r2');
        edits.push(body.get('content'));
        return route.fulfill({json:edits.length === 1 ? {error:'File changed on disk. Copy your edits and reopen the file to compare.'} :
          {revision:'r2',changed:[{name:'draft.txt',hash:'draft'}]}});
      }
      return route.fulfill({json:{cwd:{name:'Root',hash:'l1_Lw'},files:cmd === 'open' ?
        [{name:'draft.txt',hash:'draft',mime:'text/plain',size:8,phash:'l1_Lw'}] : []}});
    }
    if (req.method() === 'POST' && url.pathname.endsWith('/ssl/self-signed')) {
      certificatePosts++;
      return route.fulfill({status:204});
    }
    if (/\/database\/\d+\/delete$/.test(url.pathname)) {
      sqlPosts.push(new URLSearchParams(req.postData()).get('confirm_database'));
      return route.fulfill({status:204});
    }
    if (/\/ops\/(backup|restore)$/.test(url.pathname)) {
      const body = new URLSearchParams(req.postData());
      assert.equal(req.headers().prefer,'respond-async');
      assert(body.get('_csrf'));
      backupPosts.push([body.get('scope'),body.get('confirm_data'),body.get('backup_id')]);
      return route.fulfill({status:202,json:{job:backupPosts.length}});
    }
    if (url.pathname === '/settings/jobs' && current === 'operations') {
      return route.fulfill({json:[{id:1,kind:'site.backup',state:'complete'},
        {id:2,kind:'site.restore',state:'failed',stage:'safety backup'},
        {id:3,kind:'site.restore',state:'complete'},
        {id:4,kind:'site.restore',state:'failed',stage:'recovering previous data',
          detail:'Data rollback was incomplete. Keep writes paused and review safety backup #73.'}]});
    }
    if (url.pathname.endsWith('/deploy-config')) {
      const body = new URLSearchParams(req.postData());
      if (body.get('deploy_config_action') !== 'save_deploy') return route.fulfill({status:204});
      assert.equal(req.headers().prefer, 'respond-async');
      assert(body.get('_csrf') && body.get('build_preset'));
      assert(!body.has('deploy_key_private'));
      return route.fulfill({status:202,json:{job:72}});
    }
    if (url.pathname === '/settings/jobs' && ['go','node'].includes(current)) {
      return route.fulfill({json:[{id:72,kind:'git.deploy',state:current === 'go' ? 'complete' : 'failed'}]});
    }
    if (url.pathname === "/platforms" && req.method() === "POST") {
      const data = new URLSearchParams(req.postData());
      assert.equal(req.headers()["x-deploycp-async"], "platform");
      assert.equal(data.get("application_domain"), "demo.test");
      assert.equal(data.get("site_username"), "demo");
      assert.equal(data.get("site_password"), "Fixture-only&+126");
      assert(data.get("_csrf"));
      if (++attempts === 1) {
        return route.fulfill({status:409, json:{error:"Another operation is running. Wait for it to finish, then deploy again."}});
      }
      if(attempts===2)return route.fulfill({status:403,json:{notice:{kind:'error',code:'SESSION_EXPIRED',title:'Your security token expired.',hint:'Reload this page.',reference:'abc-123'}}});
      if(attempts===3)return route.fulfill({status:400,json:{notice:{kind:'error',title:'Username already exists.',fields:{site_username:'Choose another site username.'}}}});
      return route.fulfill({json:{redirect:"/platforms/fixture"}});
    }
    if (url.pathname.startsWith("/settings/runtime-versions/")) {
      return route.fulfill({status: 400, json: {ok:false, error:"Fixture request refused"}});
    }
    if (url.pathname.endsWith('/log-files')) {
      if (++logLists === 1) return route.fulfill({status:503,json:{error:'fixture unavailable'}});
      const files = [{name:'runtime-info.json',type:'runtime'}];
      if (logLists >= 3) files.unshift({name:'logs/worker.log',type:'custom'});
      return route.fulfill({json:{files}});
    }
    if (url.pathname.endsWith('/log-content')) {
      if (logFailure) return route.fulfill({status:logFailure,json:{error:'Unavailable'}});
      return route.fulfill({json:{content:sample ?? (url.searchParams.get('lines') === '100' ? accessLine : 'fixture <em>literal</em> log')}});
    }
    if (req.resourceType() === "document") {
      const file = path.join(fixtures, current + ".html");
      if (current === "profile") {
        const html = await readFile(file, "utf8");
        const flash = '<div hidden id="app-flash" data-flash="Example &lt;b&gt;label&lt;/b&gt; &amp; text"></div>';
        return route.fulfill({contentType:"text/html", body: html.replace("</main>", flash + "</main>")});
      }
      return route.fulfill({path: file});
    }
    if (url.pathname.startsWith("/assets/")) {
      const file = path.resolve(assets, "." + url.pathname.slice(7));
      if (file.startsWith(assets + path.sep)) {
        try {
          return await route.fulfill({path: file});
        } catch {
          failures.push("Missing asset " + url.pathname);
          return route.abort();
        }
      }
    }
    return route.fulfill({json: []});
  });
  const triggerFor=field=>field.locator('xpath=preceding-sibling::*[1]').getByRole('combobox')
  async function pick(field,value){
    const text=await field.evaluate((s,v)=>Array.from(s.options).find(o=>o.value===v)?.text,value)
    assert(text,'Missing option '+value)
    const button=triggerFor(field)
    await button.click({timeout:4000})
    await page.getByRole('option',{name:text,exact:true}).click({timeout:4000})
    assert.equal(await field.inputValue(),value)
    assert.equal(await button.evaluate(el=>(el.value||el.innerText).trim()),text)
  }
  const acceptAction=()=>page.getByRole('alertdialog').locator('#confirm-modal-submit').click({timeout:4000})
  for (const [view, tab, label] of cases) {
    current = view;
    fileRequests = [];
    logLists = 0;
    await page.goto("http://deploycp.invalid/" + view + "?tab=" + tab);
    if(await page.locator('#dc-settings').count()){
      await page.locator('#dc-settings .settings-tab-active').waitFor({timeout:5000});
    }
    if (tab) {
      const active = page.locator(".manage-tab-active, .settings-tab-active").first();
      assert.equal(await active.getAttribute("data-tab"), tab);
    }
    console.log("Checking",view,tab,width);
    const pane = name=>page.getByRole('tab',{name,exact:true}).click({timeout:4000});
    const section = async (key,name)=>{
      await page.locator('.manage-tab[data-tab="'+key+'"]').click();
      await page.locator('.manage-panel-active[data-panel="'+key+'"]').waitFor({timeout:3000});
    };
    if(tab==='operations'&&view!=='operations')await pane('Git deploy');
    const heading = view==='docker'?page.locator('[data-docker=site] h3').first():label.startsWith("#") ? page.locator(label) : page.getByText(label, {exact: true}).filter({visible:true}).first();
    await heading.waitFor({state: "visible", timeout: 5000});
    await heading.evaluate(el => el.scrollIntoView({block:"center"}));
    if(view==='events'||view==='panel-log'){
      const form=page.locator('form[data-log-export]');
      await form.scrollIntoViewIfNeeded();
      assert.equal(await form.locator('select[name=period]').inputValue(),'today');
      const [exportReq, activity]=await Promise.all([page.waitForRequest(r=>r.url().includes('download=1'),{timeout:4000}),
        page.waitForEvent('download',{timeout:4000}),form.locator('[type=submit]').click()]);
      assert.equal(activity.suggestedFilename(),'worker.log.gz');
      const target=new URL(exportReq.url());
      assert.equal(target.searchParams.get('period'),'today');
      if(view==='events')assert.equal(target.searchParams.get('tab'),'events');
      await form.screenshot({path:path.join(fixtures,view+'-download'+width+'.png')});
    }
    if(view==='postgresdb'||view==='redisdb'){
      const f=page.locator('#dc-database');
      await f.locator('[name=user]').fill('app');
      await f.locator('[name=password]').fill('ui-test');
      if(view==='postgresdb'){
        assert(await f.locator('[role=tab]').evaluateAll(tabs=>tabs.length===4&&tabs.every(tab=>{
          const panel=document.getElementById(tab.getAttribute('aria-controls'))
          return panel&&!/\s/.test(tab.id+panel.id)&&panel.getAttribute('aria-labelledby')===tab.id
        })))
        await f.locator('[name=database]').fill('shop');
        await f.locator('[value=tables]').click();
        await f.getByText('orders',{exact:true}).click();
        await f.locator('pre').getByText('preview <em>literal</em>').waitFor({timeout:4000});
        await pane('SQL editor');
        await f.locator('textarea').fill('SELECT 1;');
        await f.locator('[value=query]').click();
        await acceptAction();
        await f.locator('pre').getByText('query <em>literal</em>').waitFor({timeout:4000});
        await pane('Import SQL');
        await f.locator('[type=file]').setInputFiles({name:'input.sql',mimeType:'text/plain',buffer:Buffer.from('SELECT 1;')});
        await f.locator('[value=import]').click();
        await page.locator('#confirm-modal-input').fill('import');
        assert(await page.locator('#confirm-modal-submit').isDisabled());
        await page.locator('#confirm-modal-input').fill('IMPORT');
        await acceptAction();
        await f.locator('pre').getByText('import <em>literal</em>').waitFor({timeout:4000});
        await pane('Export SQL');
        const download=page.waitForEvent('download',{timeout:4000});
        await f.locator('[value=export]').click();
        assert.equal((await download).suggestedFilename(),'shop.sql');
      }else{
        await f.locator('[value=info]').click();
        await f.locator('pre').getByText('info <em>literal</em>').waitFor({timeout:4000});
      }
      assert.equal(await f.locator('pre em').count(),0);
      await f.locator('[type=reset]').click();
      assert.equal(await f.locator('[name=password]').inputValue(),'');
      await heading.evaluate(el=>el.scrollIntoView({block:'center'}));
    }
    if(view==='docker'){
      await page.locator('[data-rows] strong').first().waitFor({timeout:4000});
      await section('settings','General');
      assert.equal(await page.innerText('#pg-deployment'),await page.innerText('[data-docker-status]'));
      const generalCheck=page.waitForResponse(r=>r.url().includes('/docker?view=status'),{timeout:4000});
      await page.click('#pg-check');
      await generalCheck;
      await page.locator('#pg-check:enabled').waitFor({timeout:3000});
      await page.locator('.pm-general a[href="#docker"]').click();
      await page.locator('[data-rows] strong').first().waitFor({timeout:4000});
      await page.getByText(/Newer files detected/).waitFor({timeout:4000});
      await page.locator('[data-docker=site]').screenshot({path:path.join(fixtures,'docker-overview'+width+'.png')});
      const limits=page.locator('[data-plan]');
      await limits.locator('[name=LogFiles]').evaluate(el=>el.value=0);
      assert.equal(await limits.evaluate(el=>el.checkValidity()),false);
      await limits.locator('[name=LogFiles]').evaluate(el=>el.value=3);
      await limits.locator('[name=CPU]').evaluate(el=>el.value=0.25);
      assert(await limits.evaluate(el=>el.checkValidity()));
      await page.getByRole('button',{name:'Deploy latest changes'}).click();
      await page.locator('[data-diff]').getByText(/settings.py/).waitFor({timeout:4000});
      await page.locator('[data-docker=site]').screenshot({path:path.join(fixtures,'review'+width+'.png')});
      await page.locator('[data-recheck]').click();
      await page.locator('[data-action=deploy]:enabled').waitFor({timeout:4000});
      await page.getByRole('button',{name:'Confirm deployment'}).click();
      await page.getByText(/Deployment complete/).waitFor({timeout:4000});
      validated=false;
      await pane('Containers');
      const web=page.locator('[data-rows] .dk-service-toggle').first();
      await web.click();
      const refreshed=page.waitForResponse(r=>r.url().includes('/docker?view=status'));
      await page.locator('[data-refresh]').evaluate(b=>b.click());
      await refreshed;
      await page.waitForFunction(()=>document.querySelector('.dk-service-toggle')===document.activeElement);
      assert.equal(await web.getAttribute('aria-expanded'),'true');
      await web.click();
      const actions=page.getByRole('button',{name:'Actions for web'});
      await actions.click();
      await page.getByRole('menuitem',{name:'Restart',exact:true}).click();
      await page.getByRole('alertdialog').getByText(/Restart web/).waitFor({timeout:4000});
      await page.keyboard.press('Escape');
      await actions.click();
      await page.getByRole('menuitem',{name:'View logs'}).click();
      await page.locator('[data-output]').getByText('<em>literal</em>').waitFor({timeout:4000});
      assert.equal(await page.locator('[data-log]').inputValue(),'web');
      assert.equal(new URL(page.url()).searchParams.get('service'),'web');
      await pick(page.locator('[data-range]'),'today');
      await page.waitForFunction(()=>document.querySelector('[data-archive]').href.includes('period=today'));
      await pick(page.locator('[data-log]'),'');
      await page.waitForFunction(()=>document.querySelector('[data-archive]').href.includes('deployment=1'));
      assert((await page.getAttribute('[data-archive]','href')).includes('period=today'));
      const [deploymentLog]=await Promise.all([page.waitForEvent('download',{timeout:4000}),page.click('[data-archive]')]);
      assert.equal(deploymentLog.suggestedFilename(),'worker.log.gz');
      await pick(page.locator('[data-log]'),'*');
      await page.waitForFunction(()=>document.querySelector('[data-archive]').href.includes('all=1'));
      const logRefresh=page.waitForRequest(r=>new URL(r.url()).searchParams.get('view')==='logs',{timeout:3000});
      await page.locator('[data-docker=site] [data-refresh]').click();
      assert.equal(new URL((await logRefresh).url()).searchParams.get('period'),'today');
      assert(await page.locator('[data-archive]').isVisible());
      await pick(page.locator('[data-level]'),'error');
      assert.equal(await page.locator('[data-output]').textContent(),'[web] ERROR fixture timeout');
      await pick(page.locator('[data-level]'),'');
      await page.locator('[data-logbox]').screenshot({path:path.join(fixtures,'logbox'+width+'.png')});
      await page.route('**/docker?*download=1*',r=>r.fulfill({status:422,json:{error:'No log entries found for this period.'}}),{times:1});
      await page.click('[data-archive]');
      await page.locator('[data-export-status]').getByText(/No log entries found/).waitFor({timeout:4000});
      await page.locator('[data-docker=site] [data-refresh]').click();
      await page.waitForFunction(()=>document.querySelector('[data-log-note]').textContent.includes('UTC'));
      assert.match(await page.locator('[data-export-status]').textContent(),/No log entries found/);
      await pick(page.locator('[data-range]'),'custom');
      await page.getByText(/Choose a start and end date/).waitFor();
      assert.equal(await page.locator('[data-export-status]').textContent(),'');
      assert(await page.locator('[data-archive]').isHidden());
      await page.route('**/docker?view=logs*period=7d*',r=>r.fulfill({status:504,json:{error:'Preview timeout'}}),{times:1});
      await pick(page.locator('[data-range]'),'7d');
      await page.getByText(/Preview timed out/).waitFor({timeout:4000});
      assert(await page.locator('[data-archive]').isVisible());
      assert.match(await page.getAttribute('[data-archive]','href'),/period=7d/);
      await page.route('**/docker?view=logs*period=24h*',r=>r.fulfill({status:408,json:{notice:{kind:'error',title:'Timeout',code:'TIMEOUT'}}}),{times:1});
      await pick(page.locator('[data-range]'),'24h');
      await page.waitForFunction(()=>document.querySelector('[data-archive]').href.includes('period=24h'));
      assert(await page.locator('[data-archive]').isVisible());
      await pick(page.locator('[data-log]'),'web');
      await pane('Containers');
      await page.locator('[data-history]').locator('..').locator('summary').click();
      await page.locator('[data-history] canvas').first().waitFor({timeout:5000});
      assert.equal(await page.locator('[data-history] canvas').count(),2);
      const chart=page.locator('[data-history]');
      await chart.getByRole('button',{name:'1h',exact:true}).click();
      await chart.getByText('No measurements in this period.',{exact:true}).waitFor({timeout:3000});
      assert.equal(await chart.locator('canvas').count(),0);
      await chart.getByRole('button',{name:'6h',exact:true}).click();
      await chart.getByText(/120.0 MiB/).waitFor({timeout:3000});
      await pane('Networking');
      await page.reload();
      await page.locator('.manage-panel-active [data-section="docker-networking"]').waitFor();
      const box=page.locator('[data-relays]');
      const relay=page.getByRole('dialog',{name:/relay for/});
      await box.locator('tr').filter({hasText:'worker'}).getByText('Add relay').click();
      assert.equal(await relay.getByLabel('Container port').inputValue(),'5432');
      const external=relay.getByLabel('Server port');
      const mode=relay.locator('select[name=local]');
      assert.equal(await mode.inputValue(),'on');
      assert(await relay.locator('textarea').isDisabled());
      await relay.screenshot({path:path.join(fixtures,'local-relay'+width+'.png'),animations:'disabled'});
      await external.fill('13306');
      await relay.getByText('Enable relay',{exact:true}).click();
      await box.getByText('127.0.0.1:13306 → worker:5432').waitFor({timeout:4000});
      await box.getByText('Edit',{exact:true}).click();
      assert(await mode.isDisabled());
      await relay.getByText('Save changes',{exact:true}).click();
      await box.getByText(/Destination unchanged/).waitFor({timeout:4000});
      assert.equal(relayRevision,1);
      await box.getByText('Remove',{exact:true}).click();
      await acceptAction();
      await box.getByText('Port 13306 · Relay removed',{exact:true}).waitFor({timeout:4000});
      await box.locator('tr').filter({hasText:'worker'}).getByText('Add relay').click();
      await pick(mode,'off');
      await external.fill('32100');
      await relay.getByText(/Port 32100 belongs/).waitFor({timeout:4000});
      await external.fill('13306');
      await relay.getByText(/Port 13306 is available/).waitFor({timeout:4000});
      await relay.locator('textarea').fill('203.0.113.10, 192.168.1.0/24');
      await relay.screenshot({path:path.join(fixtures,'relay-form'+width+'.png'),animations:'disabled'});
      // Keep the check in flight through submission, even on slow CI machines.
      let releasePortCheck;
      holdPortCheck=new Promise(resolve=>{releasePortCheck=resolve});
      try{
        await external.clear();
        await external.fill('13306');
        await relay.getByText('Checking port…').waitFor({timeout:4000});
        await relay.getByText('Enable relay',{exact:true}).click();
        await box.getByText('Applying relay settings…').waitFor({timeout:4000});
        assert(checkingPort);
      }finally{releasePortCheck();holdPortCheck=null}
      await box.getByText(/13306 → worker:5432/).waitFor({timeout:4000});
      await box.screenshot({path:path.join(fixtures,'relay'+width+'.png'),animations:'disabled'});
      await box.getByText('Edit',{exact:true}).click();
      assert(await external.evaluate(x=>x.readOnly));
      await relay.locator('textarea').fill('203.0.113.22');
      await relay.getByText('Save changes',{exact:true}).click();
      await acceptAction();
      await box.getByText('Allowed from 203.0.113.22').waitFor({timeout:4000});
      for(const action of ['Disable','Enable','Remove']){
        await box.getByRole('button',{name:action,exact:true}).click({timeout:4000});
        if(action!=='Enable')await acceptAction();
        await box.getByText(action==='Disable'?'Disabled':action==='Enable'?'Active':'Port 13306 · Relay removed',{exact:true}).waitFor({timeout:4000});
      }
      await pane('Logs');
      await page.locator('[data-output]').getByText('<em>literal</em>').waitFor({timeout:4000});
      assert.equal(await page.locator('[data-output] em').count(),0);
      assert.equal(new URL(page.url()).hash,'#docker-logs');
      await pane('Deployment');
      await page.locator('[data-config] > summary').click();
      const folder=page.locator('[data-plan] select[name=Directory]');
      const source=page.locator('[data-plan] select[name=File]');
      const port=page.locator('[data-plan] [name=Port]');
      const primary=page.locator('[data-plan] [name=Primary]');
      const composeHelp=page.locator('[data-compose-help]');
      assert.match(await composeHelp.innerText(),/top-level name:/);
      await folder.locator('option[value="apps/shop"]').waitFor({state:'attached',timeout:4000});
      assert.equal(await folder.inputValue(),'');
      assert.equal(await port.inputValue(),'8080');
      await pick(folder,'apps/shop');
      assert.equal(await port.inputValue(),'0');
      assert.equal(await primary.inputValue(),'');
      await pick(folder,'');
      assert.equal(await port.inputValue(),'8080');
      assert.equal(await primary.inputValue(),'web');
      await pick(folder,'apps/shop');
      assert.equal(await source.inputValue(),'compose.yaml');
      await pick(folder,'tools');
      assert.equal(await source.inputValue(),'');
      assert.match(await page.locator('#dc-detected').innerText(),/Found Dockerfile/);
      await pick(source,'image');
      assert(await triggerFor(folder).isHidden());
      assert(await composeHelp.isHidden());
      assert(await page.getByLabel('Public image').isVisible());
      await pick(source,'');
      await pick(folder,'*');
      const manual=page.getByLabel('Path inside htdocs');
      await manual.fill('deep/project');
      await pick(folder,'apps/shop');
      assert(await manual.isDisabled());
      await page.locator('#dc-detected').getByText(/Using compose.yaml/).waitFor({timeout:4000});
      await page.locator('[data-config]').screenshot({path:path.join(fixtures,'folders'+width+'.png'),animations:'disabled'});
      assert.match(await page.getByText('Manage database').getAttribute('href'),/\/docker\/postgres\/worker\/1827791095001$/);
      await page.locator('[data-plan] summary').first().click();
      await page.locator('[data-vars]').getByText('Remove',{exact:true}).first().click();
      await page.getByRole('button',{name:'Add variable',exact:true}).click();
      const row=page.locator('[data-vars] .dc-variable').last();
      await row.getByLabel('Variable name').fill('web.EXTRA');
      await row.getByLabel('Variable value').fill('fixture-value');
      await page.locator('[data-plan] [name=Vars]').fill('DB_PASSWORD=ui-test');
      await page.locator('[data-plan] [name=Env]').fill('worker.LOG=warn');
      const canLeave=()=>page.evaluate(()=>dispatchEvent(new Event('beforeunload',{cancelable:true})));
      assert(!await canLeave(),'Unreviewed Docker changes should warn on leave');
      await page.locator('[data-plan] button[type=submit]').click();
      const validation=page.locator('[data-validation][data-error]');
      await validation.getByText(/explicitly clear saved variables/).waitFor({timeout:4000});
      await page.locator('[data-vars]').getByText('Undo',{exact:true}).click();
      await page.getByText('Replace both lists',{exact:true}).click();
      await page.getByText(/Both saved lists will be replaced/).waitFor({timeout:3000});
      assert.equal(await page.locator('[data-vars] [placeholder="Excluded"]').count(),1);
      assert(await page.locator('[data-vars] .dc-variable').first().getByRole('button').isHidden());
      await page.locator('[data-plan] button[type=submit]').click();
      await validation.getByText(/Remove the top-level name:/).waitFor({timeout:4000});
      assert.equal(await page.locator('[data-plan] [name=Vars]').inputValue(),'DB_PASSWORD=ui-test');
      assert(!await canLeave(),'Failed validation should keep draft protection');
      await page.locator('[data-config]').screenshot({path:path.join(fixtures,'validation'+width+'.png'),animations:'disabled'});
      await page.route('**/websites/*/docker',r=>r.fulfill({json:{ok:true}}),{times:1});
      await page.locator('[data-plan] button[type=submit]').click();
      await validation.getByText(/Could not confirm the review/).waitFor({timeout:4000});
      assert.equal(await row.getByLabel('Variable value').inputValue(),'fixture-value');
      assert(!await canLeave());
      assert(await page.locator('[data-review]').isHidden());
      await page.locator('[data-plan] button[type=submit]').click();
      await page.getByText(/Files checked. Review the services/).waitFor({timeout:4000});
      assert.equal(await page.locator('[data-validation]').textContent(),'');
      assert.equal(await page.locator('[data-plan] [name=Vars]').inputValue(),'');
      assert.equal(await page.locator('[data-plan] [name=Env]').inputValue(),'');
      assert(await canLeave(),'A reviewed Docker draft should not block navigation');
      const deploy=page.locator('[data-action=deploy]');
      await deploy.waitFor({state:'visible',timeout:4000});
      assert.match(await page.locator('[data-review]').innerText(),/worker.LOG, DB_PASSWORD/);
      assert((await page.locator('[data-review]').innerText()).includes('apps/shop/compose.yaml'));
      assert(!((await page.locator('[data-review]').innerText()).includes('ui-test')));
      assert.equal(await deploy.getAttribute('data-revision'),'1827791095100');
      await page.locator('[data-config] > summary').click();
      await pick(folder,'tools');
      assert(await deploy.isHidden());
      await port.fill('8081');
      await pick(folder,'');
      assert.equal(await port.inputValue(),'8081');
      assert(await deploy.isHidden());
      await page.locator('[data-config] > summary').click();
      interrupted=true;
      await page.locator('[data-refresh]').click();
      await page.locator('[data-release]').getByText(/safety backup 1827791095200/).waitFor({timeout:4000});
      await pane('Recovery');
      const recovery=page.getByText('Backups and recovery',{exact:true});
      await recovery.waitFor();
      assert.equal(await page.locator('[data-action=restore]').count(),2);
      assert.equal(await page.locator('[data-action=rollback]').count(),0);
      assert.equal(await page.locator('[data-action=forget]:visible').count(),0);
      assert(await page.locator('[data-action=resume]').isHidden());
      await recovery.click();
      await pane('Containers');
      interrupted=false;
      await page.locator('[data-refresh]').click();
      await page.locator('[data-rows] strong').first().waitFor({timeout:4000});
      freshProject=true;
      sources=['project/inner/Dockerfile'];
      await page.goto('http://deploycp.invalid/docker?tab=docker&first=1');
      await page.locator('#dc-detected').getByText('Found Dockerfile.',{exact:true}).waitFor({timeout:4000});
      assert.equal(await folder.inputValue(),'project/inner');
      await port.fill('9090');
      sources.push('other/compose.yaml');
      await page.getByText('Rescan folders',{exact:true}).click();
      await folder.locator('option[value="other"]').waitFor({state:'attached',timeout:4000});
      assert.equal(await folder.inputValue(),'project/inner');
      assert.equal(await port.inputValue(),'9090');
      await page.reload();
      await folder.locator('option[value="other"]').waitFor({state:'attached',timeout:4000});
      assert.equal(await folder.inputValue(),'?');
      assert.equal(await folder.evaluate(el=>el.checkValidity()),false);
      sources.push('Dockerfile');
      await page.getByText('Rescan folders',{exact:true}).click();
      await page.locator('#dc-detected').getByText(/Choose a folder/).waitFor({timeout:4000});
      assert.equal(await folder.evaluate(el=>el.checkValidity()),false);
      await pick(folder,'');
      assert.equal(await folder.evaluate(el=>el.checkValidity()),true);
      assert.match(await page.locator('#dc-detected').innerText(),/Found Dockerfile/);
      await pick(folder,'other');
      assert.equal(await folder.evaluate(el=>el.checkValidity()),true);
      sources.push('new/Dockerfile','other/docker-compose.yml');
      await page.getByText('Rescan folders',{exact:true}).click();
      await folder.locator('option[value="new"]').waitFor({state:'attached',timeout:4000});
      assert.equal(await folder.inputValue(),'other');
      assert.match(await page.locator('#dc-detected').innerText(),/Choose a file under Source/);
      await pick(folder,'*');
      await manual.fill('deep/project');
      await pick(source,'Dockerfile');
      assert(await composeHelp.isHidden());
      await page.locator('[data-plan] button[type=submit]').click();
      await page.getByText(/Files checked. Review the services/).waitFor({timeout:4000});
      await page.locator('[data-review]:visible').waitFor();
      assert.equal(await deploy.getAttribute('data-revision'),freshPending);
      sources.push(...Array.from({length:10},(_,i)=>'project-'+i+'/Dockerfile'));
      await page.locator('[data-config] > summary').click();
      const search=triggerFor(folder);
      await page.locator('[data-plan] .pm-files input').waitFor();
      await search.fill('project-7');
      await page.getByRole('option',{name:'htdocs/project-7',exact:true}).click();
      assert.equal(await folder.inputValue(),'project-7');
      assert(await manual.isDisabled());
      assert(await deploy.isHidden());
      freshProject=false;
      await page.goto('http://deploycp.invalid/docker?tab=docker#docker-deployment');
      await deploy.waitFor();
      await page.locator('[data-config] > summary').click();
      await page.locator('[data-plan] .pm-files input').waitFor();
      await search.fill('project-7');
      await page.keyboard.press('Escape');
      assert.equal(await folder.inputValue(),'');
      assert(await deploy.isVisible(),'Searching alone must not invalidate the reviewed snapshot');
      await search.fill('project-7');
      await page.getByRole('option',{name:'htdocs/project-7',exact:true}).click();
      assert(await deploy.isHidden());

      // Do not offer stale controls during a job or after an unsuccessful status read.
      const statusRoute='**/docker?view=status';
      let staged=true;
      await page.route(statusRoute,r=>r.fulfill(staged?{json:{Stage:'Deploying'}}:{status:503,json:{error:'Temporary outage',notice:{kind:'error',code:'UNAVAILABLE',title:'Temporary outage'}}}));
      await pane('Recovery');
      await page.locator('[data-refresh]').click();
      await page.locator('[data-release]').getByText('Deploying').waitFor();
      assert(await page.locator('[data-action=remove]').isDisabled());
      assert(await page.locator('[data-action=backup]').isDisabled());
      staged=false;
      await page.reload();
      await page.locator('[data-release]').getByText(/Temporary outage/).waitFor();
      assert(await page.locator('.dk-danger').isHidden());
      assert(await page.locator('[data-action=resume]').isHidden());
      await page.unroute(statusRoute);
      await page.locator('[data-refresh]').click();
      await page.locator('[data-action=backup]').waitFor();
      assert(await page.locator('[data-action=backup]').isEnabled());
      assert(await page.locator('[data-action=purge]').isHidden());
      await pane('Containers');
      await heading.evaluate(el => el.scrollIntoView({block:'start'}));
    }
    if (view === "site" && tab !== "file-manager") assert.deepEqual(fileRequests,[]);
    if (tab === "file-manager") {
      await page.waitForFunction(() => document.querySelector("#fm-btn-upload") !== null);
      const parent=page.getByRole('button',{name:'Parent folder'});
      assert(await parent.isDisabled());
      await page.locator('.fm-actions-menu').waitFor();
      const fileAction = async label=>{
        await page.click('.fm-actions-menu',{timeout:4000});
        await page.getByRole('menuitem',{name:label,exact:true}).click({timeout:4000});
      };
      assert(await page.locator('.fm-main').evaluate(el=>el.scrollWidth<=el.clientWidth));
      assert(await page.locator('#fm-statusbar').evaluate(el=>el.getBoundingClientRect().bottom<=innerHeight));
      const trigger = page.locator('.fm-actions-menu');
      const context = page.locator('#fm-context');
      await trigger.click();
      await context.waitFor();
      assert(await page.locator('#fm-bulk').isHidden());
      await trigger.click();
      await context.waitFor({state:'hidden',timeout:2000});
      await trigger.press('Enter');
      await context.waitFor();
      await page.keyboard.press('ArrowDown');
      await page.locator('#fm-context [role=menuitem]:focus').waitFor({timeout:2000});
      await page.keyboard.press('Escape');
      await page.locator('.fm-actions-menu:focus').waitFor({timeout:2000});
      if(width===1280){
        await page.click('#fm-toggle-tree');
        const viewport=page.viewportSize();
        await page.setViewportSize({...viewport,width:390});
        assert(await page.locator('#fm-sidebar').isHidden());
        await page.click('#fm-toggle-tree');
        assert(await page.locator('#fm-sidebar').isVisible());
        await page.setViewportSize(viewport);
        await page.locator('#fm-sidebar').waitFor({state:'hidden',timeout:2000});
        await page.click('#fm-toggle-tree');
      }
      await page.locator('#fm-btn-upload').click();
      await page.locator('#fm-upload-input').setInputFiles({name:'test.bin',mimeType:'application/octet-stream',buffer:Buffer.alloc(4194305)});
      await page.locator('#fm-upload-start').click();
      await page.locator('#fm-upload-start').waitFor({state:'hidden', timeout:6000});
      assert.deepEqual(fileRequests.slice(0,8),['open','tree',0,786432,1572864,2359296,3145728,3932160]);
      const queue = async size => {
        await page.click('#fm-btn-upload');
        await page.locator('#fm-upload-input').setInputFiles({name:'draft.txt',mimeType:'text/plain',buffer:Buffer.alloc(size)});
      };
      await queue(10);
      await page.click('#fm-upload-cancel');
      await page.click('#fm-btn-upload');
      assert.equal(await page.locator('.fm-upload-item').count(),0);
      await page.click('#fm-upload-cancel');
      for (const accept of [false,true]) {
        await queue(accept ? 800000 : 10);
        await page.click('#fm-upload-start');
        const dialog=page.getByRole('alertdialog');
        assert.match(await dialog.innerText({timeout:4000}),/Replace .*draft.txt/);
        assert(await page.isDisabled('#fm-upload-cancel'));
        assert(await page.isDisabled('#fm-upload-dropzone'));
        if (accept) await acceptAction(); else await dialog.locator("[data-confirm-cancel]").click();
        await page.locator('#fm-upload-start').waitFor({state:'hidden',timeout:4000});
      }
      assert.deepEqual(replacements,[[0,false],[0,false],[0,true],[786432,true]]);
      await page.click('#fm-btn-upload');
      await page.locator('#fm-upload-input').setInputFiles({name:'invalid.txt',mimeType:'text/plain',buffer:Buffer.from('test')});
      await page.click('#fm-upload-start');
      await page.locator('.fm-upload-meta').filter({hasText:'Upload failed'}).waitFor({timeout:3000});
      await page.click('#fm-upload-cancel');
      await page.getByRole('button',{name:'Fullscreen'}).click();
      await fileAction('Edit');
      await page.waitForFunction(() => window.monaco?.editor?.getEditors().length === 1,null,{timeout:6000});
      const status = page.locator('#fm-editor-status');
      const edit = text => page.evaluate(value => monaco.editor.getEditors()[0].setValue(value),text);
      await edit('é'.repeat(131073));
      await page.click('#fm-editor-save');
      assert.match(await status.innerText(), /256 KiB/);
      assert.equal(edits.length,0);
      await edit('\ufeffchanged');
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Save failed'}).waitFor({timeout:3000});
      await page.screenshot({path:path.join(fixtures,'editor'+width+'.png'),animations:'disabled'});
      await page.keyboard.press('Escape');
      const discard=page.getByRole('alertdialog')
      assert.match(await discard.innerText({timeout:4000}),/Discard your unsaved changes/)
      await discard.getByRole('button',{name:'Cancel'}).click()
      assert(await status.isVisible());
      assert.equal(await page.getAttribute('#fm [data-pm-fullscreen]','aria-pressed'),'true');
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Editor limit'}).waitFor({timeout:3000});
      await page.evaluate(() => monaco.editor.getEditors()[0].trigger('keyboard','type',{text:'!'}));
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Editor limit'}).waitFor({timeout:3000});
      assert.deepEqual(edits,['\ufeffchanged','\ufeffchanged','\ufeff!changed']);
      await page.click('#fm-editor-close');
      await page.locator('.fm-actions-menu:focus').waitFor({timeout:3000});
      await page.getByRole('button',{name:'Exit fullscreen'}).click();
      assert(await status.isHidden());
      // History navigation must not auto-cancel or accept a pending discard.
      await page.evaluate(()=>{location.hash='logs'});
      await page.locator('#panel-logs.manage-panel-active').waitFor();
      await page.evaluate(()=>{location.hash='file-manager'});
      await fileAction('Edit');
      await page.waitForFunction(()=>monaco.editor.getEditors().length===1);
      await edit('unsaved draft');
      await page.goBack();
      await discard.getByRole('button',{name:'Cancel'}).click({timeout:3000});
      await page.locator('#panel-file-manager.manage-panel-active').waitFor({timeout:3000});
      assert.equal(await page.evaluate(()=>monaco.editor.getEditors()[0].getValue()),'unsaved draft');
      await page.goBack();
      await discard.getByRole('button',{name:'Discard changes'}).click({timeout:3000});
      await page.locator('#panel-logs.manage-panel-active').waitFor({timeout:3000});
      assert(await status.isHidden());
      await page.goForward();
      await trigger.waitFor();
      // A delayed read must not reopen the editor after leaving and returning.
      let hold;
      const read = new Promise(resolve=>{hold=resolve;});
      await page.route('**/elfinder',route=>hold(route),{times:1});
      await page.locator('.fm-file-name button').click();
      await page.locator('.fm-actions-menu:disabled').waitFor({timeout:3000});
      const pending = await read;
      assert.equal(new URLSearchParams(pending.request().postData()).get('cmd'),'get');
      await page.goBack();
      await page.locator('#panel-logs.manage-panel-active').waitFor();
      await page.goForward();
      await trigger.waitFor();
      await pending.fulfill({json:{content:'late reply',revision:'r3'}});
      await page.waitForFunction(()=>!document.querySelector('#fm[aria-busy=true]'));
      assert(await status.isHidden());
      assert(await trigger.isEnabled());
      await page.locator('.notice.success').last().waitFor({state:'hidden',timeout:5000});
      const input = page.locator('.fm-rename-input');
      const startRename = async () => {
        await fileAction('Rename');
        await input.fill('taken.txt');
      };
      await startRename();
      await input.press('Escape');
      assert(!fileRequests.includes('rename'));
      await startRename();
      await input.press('Enter');
      await page.locator('.fm-file-size').click();
      const collision = page.locator('.notice-message').filter({hasText:'already in use'});
      await collision.first().waitFor({timeout:3000});
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(fileRequests.filter(cmd => cmd === 'rename').length, 1);
      assert.equal(await page.innerText('.fm-file-name span'), 'draft.txt');
      await page.screenshot({path:path.join(fixtures,'rename'+width+'.png'),animations:'disabled'});
      await startRename();
      await input.blur();
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(fileRequests.filter(cmd => cmd === 'rename').length, 2);
      await page.click('#fm-new');
      await page.getByRole('menuitem',{name:'New File'}).click({timeout:4000});
      await page.fill('#fm-create-name','draft.txt');
      await page.click('#fm-modal-confirm');
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert(fileRequests.includes('mkfile'));
      assert.equal(await page.inputValue('#fm-create-name'),'draft.txt');
      assert(await page.locator('#fm-create-name').isVisible());
      await page.click('#fm-modal-cancel');
      const opens = fileRequests.filter(cmd => cmd === 'open').length;
      await fileAction('Delete');
      assert.match(await page.getByRole('alertdialog').innerText({timeout:4000}),/draft.txt/);
      await acceptAction();
      await page.locator('.notice-message').filter({hasText:'Deletion stopped'}).waitFor({timeout:3000});
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(fileRequests.filter(cmd => cmd === 'open').length,opens+1);
      assert.equal(await page.innerText('.fm-file-name span'),'draft.txt');
      assert.equal(await page.locator('.notice-message').filter({hasText:'Item deleted'}).count(),0);

      // Persistent notices stay until the user dismisses them.
      const dismissNotices=async()=>{
        const close=page.locator('#dc-feedback [aria-label="Dismiss notification"]');
        while(await close.count())await close.first().click({timeout:2000});
      };
      await dismissNotices();
      // Deliberately return the earlier folder after the new one.
      testFolders = true;
      await page.click('#fm-btn-refresh');
      const row = name => page.locator('.fm-file-row').filter({hasText:name});
      const request = page.waitForRequest(req => req.postData()?.includes('target=slow'));
      await row('slow').locator('.fm-file-name button').click();
      await request;
      assert(await page.locator('#fm-btn-upload').isDisabled());
      await row('fast').locator('.fm-file-name button').click();
      await row(quoted).waitFor({timeout:3000});
      await slowFolder.fulfill({json:{cwd:{hash:'slow'},options:{path:'/slow'},files:[]}});
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(await page.innerText('.fm-file-name span'),quoted);
      // A failed replacement must stop the busy state and ask again on retry.
      await queue(800000);
      for (const retry of [false,true]) {
        await page.click('#fm-upload-start');
        const dialog=page.getByRole('alertdialog');
        assert.match(await dialog.innerText({timeout:4000}),/\/fast\/draft\.txt/);
        if (retry) await page.keyboard.press("Escape"); else await acceptAction();
        if (!retry) {
          await page.locator('.fm-upload-meta').filter({hasText:'Write failed'}).waitFor({timeout:3000});
          assert.doesNotMatch(await page.innerText('#fm-statusbar'),/Uploading/);
          assert.equal(await page.locator('.fm-upload-bar span').evaluate(el => el.style.width),'0%');
        }
      }
      await page.locator('#fm-upload-start').waitFor({state:'hidden',timeout:4000});
      assert.deepEqual(replacements.slice(4),[[0,false],[0,true],[786432,true],[0,false]]);
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      const menu = async action => {
        if (action === 'Compress') {
          const {width, height} = page.viewportSize();
          await row(quoted).evaluate(el => el.dispatchEvent(new MouseEvent('contextmenu', {
            bubbles: true, cancelable: true, button: 2, clientX: innerWidth - 1, clientY: innerHeight - 1
          })));
          await page.locator('#fm-context').waitFor({timeout:3000});
          const box = await page.locator('#fm-context').boundingBox();
          assert(box && box.x >= 0 && box.y >= 0 && box.x + box.width <= width && box.y + box.height <= height,
            'File menu exceeds the viewport: ' + JSON.stringify(box));
        } else {
          await row(quoted).click({button:'right'});
        }
        await page.locator('#fm-context').getByText(action,{exact:true}).click({timeout:3000});
      };
      await menu('Compress');
      assert.equal(await page.inputValue('#fm-archive-name'),quoted+'.zip');
      await page.click('#fm-modal-cancel');
      await menu('Copy');
      await page.locator('.notice-message').filter({hasText:'Copied '+quoted}).waitFor({timeout:3000});
      await menu('Change Permissions');
      await page.fill('#fm-perm-mode','0888');
      assert(!await page.locator('#fm-perm-mode').evaluate(input=>input.checkValidity()));
      assert(await page.getByLabel('Owner write',{exact:true}).isDisabled());
      await page.fill('#fm-perm-mode','0644');
      assert(await page.getByLabel('Owner write',{exact:true}).isChecked());
      await page.getByLabel('Owner execute',{exact:true}).check();
      assert.equal(await page.inputValue('#fm-perm-mode'),'0744');
      await page.getByLabel('Owner execute',{exact:true}).uncheck();
      await page.click('#fm-modal-confirm');
      await page.locator('.notice-message').filter({hasText:'Could not verify'}).waitFor({timeout:3000});
      assert(await page.locator('#fm-perm-mode').isVisible());
      await page.click('#fm-modal-cancel');
      await dismissNotices();
      await parent.click();
      await row('fast').waitFor();
      assert(await parent.isDisabled());
      assert.equal(new URL(page.url()).searchParams.get('tab'),'file-manager');

      // Test local filtering, nested folders, clipboard, upload staging and recovery
      // against a synthetic directory. Never send file commands to a real server.
      await page.click('#fm-cancel-paste');
      const entries = [
        {name:'src',hash:'src',mime:'directory'},
        {name:'vendor',hash:'vendor',mime:'directory'},
        {name:'app2.js',hash:'2',size:0,ts:11},
        {name:'app10.js',hash:'10',size:230,ts:22},
        {name:'backup.tar.gz',hash:'tgz',size:410,ts:5}
      ].map(f=>({mime:'text/plain',perms:'0644',owner:'user',group:'team',...f}));
      const nested = [{name:'pages',hash:'pages',mime:'directory'}];
      let folderError=0, pasted, reads=0, holdSave;
      const pendingSave=new Promise(resolve=>{holdSave=resolve});
      const savedFiles=[];
      const filesRoute = async route=>{
        const body = new URLSearchParams(route.request().postData());
        const cmd = body.get('cmd'), target = body.get('target');
        const files = target==='src'?nested:entries;
        if(cmd==='get')return route.fulfill({json:{content:'// '+target,revision:'r'+target}});
        if(cmd==='put'){
          savedFiles.push([target,body.get('revision'),body.get('content')]);
          if(savedFiles.length===1){holdSave(route);return}
          if(savedFiles.length===4)return route.fulfill({json:{changed:[{hash:'unrelated'}],revision:'wrong'}});
          return route.fulfill({json:{changed:[{hash:target}],revision:'saved'}});
        }
        if(cmd==='tree') return route.fulfill({json:{tree:files.filter(f=>f.mime==='directory')}});
        if(cmd==='open') {
          reads++;
          if(folderError) return route.fulfill({status:folderError,json:{error:'Folder unavailable'}});
          return route.fulfill({json:{cwd:{hash:target,phash:target==='src'?'l1_Lw':''},options:{path:target==='src'?'/src':'/'},files}});
        }
        if(cmd==='paste'){
          pasted=[body.get('dst'),body.get('cut'),body.getAll('targets[]')];
          return route.fulfill({json:{added:entries.filter(e=>pasted[2].includes(e.hash)),removed:pasted[1]==='1'?pasted[2]:[]}});
        }
        return route.fallback();
      };
      await page.route('**/elfinder', filesRoute);
      await page.click('#fm-btn-refresh');
      await row('app2.js').waitFor();
      const idle = ()=>page.waitForFunction(()=>!document.querySelector('#fm[aria-busy=true]'),null,{timeout:4000});
      await idle();
      assert.match(await page.innerText('#fm-statusbar'),/5 items.*2 folders.*3 files/);
      assert.equal(await row('app2.js').locator('.fm-file-size').innerText(),'0 B');
      const names=()=>page.locator('.fm-file-name span').allTextContents();
      assert.deepEqual(await names(),['src','vendor','app2.js','app10.js','backup.tar.gz']);
      await page.click('[data-sort=size]');
      assert.deepEqual(await names(),['src','vendor','backup.tar.gz','app10.js','app2.js']);
      await page.click('[data-sort=name]');
      const first = row('src').locator('.fm-file-name button');
      await first.focus();
      await page.keyboard.press('Shift+ArrowDown');
      await page.keyboard.press('Shift+ArrowDown');
      assert.equal(await page.innerText('#fm-selection-count'),'3 selected');
      await page.keyboard.press('Escape');
      assert(await page.locator('#fm-bulk').isHidden());
      await row('app2.js').getByRole('checkbox').check();
      await row('app10.js').locator('.fm-actions-menu').click();
      await context.waitFor();
      await page.keyboard.press('Escape');
      assert(await row('app2.js').getByRole('checkbox').isChecked());
      assert(!await row('app10.js').getByRole('checkbox').isChecked());
      await page.fill('#fm-search','APP10');
      assert(await page.locator('#fm-bulk').isHidden());
      assert.deepEqual(await names(),['app10.js']);
      await page.fill('#fm-search','.js');
      await page.click('#fm-btn-select-all');
      assert.equal(await page.innerText('#fm-selection-count'),'2 selected');
      await page.click('[data-bulk=compress]');
      assert.equal(await page.inputValue('#fm-archive-name'),'archive.zip');
      await page.click('#fm-modal-cancel');
      await page.click('[data-bulk=delete]');
      assert.match(await page.getByRole('alertdialog').innerText(),/2 selected items/);
      await page.click('[data-confirm-cancel]');
      assert.equal(reads,1);
      await page.click('[data-bulk=copy]');
      await page.fill('#fm-search','');
      await row('src').locator('.fm-file-name button').click();
      await row('pages').waitFor();
      await idle();
      assert.match(await page.innerText('#fm-clipboard'),/Copied 2 items.*src/);
      if (width===390) await page.click('#fm-toggle-tree');
      assert.deepEqual(await page.locator('#fm-sidebar .fm-tree-item span').allTextContents(),['Root','src','pages','vendor']);
      await page.getByRole('button',{name:'Toggle src',exact:true}).click();
      assert(await page.locator('#fm-sidebar').getByText('pages',{exact:true}).isHidden());
      if (width===390) await page.click('#fm-toggle-tree');
      await page.click('#fm-paste');
      await idle();
      assert.deepEqual(pasted,['src','0',['2','10']]);
      await page.click('#fm-cancel-paste');
      await page.locator('#fm-location-path button').first().click();
      await row('app2.js').waitFor();
      await row('app2.js').locator('.fm-actions-menu').press('Enter');
      await page.getByRole('menuitem',{name:'Details',exact:true}).click();
      assert.match(await page.innerText('.fm-details'),/app2\.js[\s\S]*user[\s\S]*team[\s\S]*0644/);
      await page.click('#fm-modal-cancel');
      await page.locator('.fm-main').evaluate(el=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File(['staged'],'new.txt',{type:'text/plain'}));
        el.dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:transfer}));
      });
      await page.locator('.fm-upload-name').filter({hasText:'new.txt'}).waitFor({timeout:3000});
      await page.locator('#fm-upload-list').evaluate(el=>{
        const transfer=new DataTransfer();
        transfer.items.add(new File(['another'],'another.txt'));
        el.dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:transfer}));
      });
      assert.equal(await page.locator('.fm-upload-name').count(),2);
      assert.match(await page.innerText('#fm-upload-destination'),/studio\.test/);
      await page.click('#fm-upload-cancel');
      await page.click('#fm-keys');
      assert.match(await page.innerText('#fm-modal-body'),/Copy .* cut .* paste/i);
      await page.click('#fm-modal-confirm');
      await page.click('#fm-sort');
      await page.getByRole('menuitem',{name:'Folders only'}).click();
      assert.deepEqual(await names(),['src','vendor']);
      await page.click('#fm-sort');
      await page.getByRole('menuitem',{name:'All items'}).click();
      entries.push({name:'.hidden',mime:'text/plain',hash:'dot'});
      await page.click('#fm-btn-refresh');
      await row('.hidden').waitFor();
      await page.click('#fm-hidden');
      assert(!(await names()).includes('.hidden'));
      await page.click('#fm-hidden');
      assert((await names()).includes('.hidden'));
      entries.pop();
      await page.click('#fm-btn-refresh');
      await row('.hidden').waitFor({state:'hidden'});
      await idle();
      // Real keystrokes stay local to the focused file workspace.
      const item=name=>row(name).locator('.fm-file-name button');
      const app=item('app2.js');
      await page.fill('#fm-search','app');
      await page.keyboard.press('Control+a');
      await page.keyboard.press('Delete');
      assert(await page.locator('#fm-bulk').isHidden());
      assert.equal(await page.locator('[role=alertdialog]').count(),0);
      await page.fill('#fm-search','');
      await app.press('Control+a');
      assert.equal(await page.innerText('#fm-selection-count'),'5 selected');
      await page.keyboard.press('Escape');
      await app.press('Delete');
      await page.click('[data-confirm-cancel]');
      await app.press('Meta+Backspace');
      assert.match(await discard.innerText(),/app2\.js/);
      await page.click('[data-confirm-cancel]');
      await app.press('F7');
      assert.match(await page.innerText('#fm-modal-title'),/New Folder/);
      await page.click('#fm-modal-cancel');
      await app.press('Control+Shift+n');
      await page.click('#fm-modal-cancel');
      await app.press('Shift+F10');
      await page.locator('#fm-context').waitFor();
      await page.keyboard.press('Escape');
      await app.press('F2');
      await page.locator('.fm-rename-input').press('Escape');
      await app.press('Meta+c');
      assert.match(await page.innerText('#fm-clipboard'),/Copied app2.js/);
      await app.press('Control+x');
      assert.match(await page.innerText('#fm-clipboard'),/Cut app2.js/);
      await app.press('Meta+v');
      await page.locator('.notice-message').filter({hasText:'different destination'}).first().waitFor();
      assert.deepEqual(pasted,['src','0',['2','10']]);
      await dismissNotices();
      await first.press('Enter');
      await row('pages').waitFor();
      await idle();
      await page.keyboard.press('Control+v');
      await page.locator('#fm-clipboard').waitFor({state:'hidden'});
      await idle();
      assert.deepEqual(pasted,['src','1',['2']]);
      await page.click('#fm-history-back');
      await app.waitFor();
      await page.click('#fm-history-forward');
      await row('pages').waitFor();
      await page.click('#fm-history-back');
      await app.waitFor();
      await page.click('#fm-edit-path');
      await page.fill('#fm-enter-path','../invalid');
      await page.locator('#fm-enter-path').press('Enter');
      assert(await page.locator('#fm-enter-path').isVisible());
      await page.locator('#fm-enter-path').press('Escape');
      await app.focus();
      await app.evaluate(el=>{
        const clipboardData=new DataTransfer();
        clipboardData.items.add(new File(['queued'],'clipboard.txt'));
        el.dispatchEvent(new ClipboardEvent('paste',{bubbles:true,cancelable:true,clipboardData}));
      });
      await page.locator('.fm-upload-name').filter({hasText:'clipboard.txt'}).waitFor();
      await page.click('#fm-upload-cancel');

      // One Monaco instance, independent models, revisions and pending edits per tab.
      await app.click();
      await page.locator('#fm-tabs .fm-tab').waitFor();
      // Monaco must have first use of Escape for selections and widgets.
      await page.keyboard.press('ControlOrMeta+a');
      await page.keyboard.press('Escape');
      assert(await page.evaluate(()=>monaco.editor.getEditors()[0].getSelection().isEmpty()));
      await page.keyboard.press('Control+g');
      const jump=page.locator('.quick-input-widget:visible');
      await jump.waitFor();
      await page.keyboard.press('Escape');
      await jump.waitFor({state:'hidden'});
      await page.keyboard.press(process.platform==='darwin'?'Alt+Meta+f':'Control+h');
      await page.locator('.monaco-editor .find-widget.visible.replaceToggled').waitFor();
      await page.keyboard.press('Escape');
      await page.locator('.monaco-editor .find-widget.visible').waitFor({state:'hidden'});
      // Text clipboard events must never become file operations.
      const clipboard=await page.evaluate(async()=>{
        const editor=monaco.editor.getEditors()[0];
        editor.focus();
        editor.setSelection(editor.getModel().getFullModelRange());
        const data=new DataTransfer();
        const send=type=>document.activeElement.dispatchEvent(new ClipboardEvent(type,{bubbles:true,cancelable:true,clipboardData:data}));
        send('copy');
        const text=data.getData('text/plain');
        send('cut');
        // Monaco applies a cut on the next task, after supplying the text.
        await new Promise(resolve=>setTimeout(resolve,0));
        const empty=editor.getValue();
        data.clearData();
        data.setData('text/plain','text paste');
        send('paste');
        return {text,empty,files:document.querySelector('#fm-clipboard').hidden};
      });
      assert.deepEqual(clipboard,{text:'// 2',empty:'',files:true});
      await page.waitForFunction(()=>monaco.editor.getEditors()[0].getValue()==='text paste',null,{timeout:2000});
      await edit('irst draft');
      await page.keyboard.type('f');
      assert(await status.evaluate(el=>el.clientWidth>=80 && el.clientHeight<=40),'Editor status must remain readable');
      assert(await page.evaluate(()=>document.getElementById('fm-editor-save').offsetTop===document.getElementById('fm-editor-close').offsetTop),'Editor actions must stay together');
      await page.keyboard.press('Escape');
      await discard.waitFor();
      await page.keyboard.press('Escape');
      await discard.waitFor({state:'hidden'});
      await page.locator('#fm-editor-body .monaco-editor:focus-within').waitFor();
      await page.keyboard.press('ControlOrMeta+f');
      await page.locator('.monaco-editor .find-widget.visible').waitFor();
      await page.keyboard.press('Escape');
      await page.locator('.monaco-editor .find-widget.visible').waitFor({state:'hidden'});
      await page.click('#fm-browse');
      await page.click('#fm [data-pm-fullscreen]');
      await page.keyboard.press('Escape');
      assert.equal(await page.getAttribute('#fm [data-pm-fullscreen]','aria-pressed'),'false');
      await app.press('Delete');
      await page.locator('.notice-message').filter({hasText:'in Code Editor first'}).first().waitFor();
      await item('app10.js').click();
      await page.locator('#fm-tabs .fm-tab').nth(1).waitFor();
      await edit('second draft');
      const editorValue=()=>page.evaluate(()=>monaco.editor.getEditors()[0].getValue());
      await page.locator('#fm-tabs .fm-tab').first().locator('button').first().click();
      assert.equal(await editorValue(),'first draft');
      await page.keyboard.press('ControlOrMeta+z');
      assert.equal(await editorValue(),'irst draft');
      await page.keyboard.press('ControlOrMeta+Shift+z');
      assert.equal(await editorValue(),'first draft');
      await page.keyboard.press('ControlOrMeta+s');
      await status.filter({hasText:'Saving'}).waitFor();
      await edit('newer draft');
      await (await pendingSave).fulfill({json:{changed:[{hash:'2'}],revision:'updated'}});
      await status.filter({hasText:'Unsaved'}).waitFor();
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Saved'}).waitFor();
      await page.click('#fm-editor-close');
      assert.equal(await editorValue(),'second draft');
      await dismissNotices();
      await page.click('#fm-wrap');
      assert.equal(await page.getAttribute('#fm-wrap','aria-pressed'),'false');
      await page.click('#fm-find');
      await page.locator('.monaco-editor .find-widget.visible').waitFor();
      await page.keyboard.press('Escape');
      await page.locator('.monaco-editor .find-widget.visible').waitFor({state:'hidden'});
      assert.equal(await page.locator('[role=alertdialog]').count(),0);
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Saved'}).waitFor();
      assert.deepEqual(savedFiles,[['2','r2','first draft'],['2','updated','newer draft'],['10','r10','second draft']]);
      // A save separates undo groups even when the user types continuously.
      await page.evaluate(()=>monaco.editor.getEditors()[0].focus());
      await page.keyboard.type('a');
      await page.keyboard.press('ControlOrMeta+s');
      await status.filter({hasText:'Could not verify'}).waitFor();
      await page.keyboard.press('ControlOrMeta+s');
      await status.filter({hasText:'Saved'}).waitFor();
      assert.deepEqual(savedFiles.slice(-2),[['10','saved','asecond draft'],['10','saved','asecond draft']]);
      await page.keyboard.type('b');
      await page.keyboard.press('ControlOrMeta+z');
      assert.equal(await editorValue(),'asecond draft');
      assert(!(await page.locator('#fm-tabs .fm-dirty').count()));
      await page.keyboard.press('Escape');
      await app.waitFor();
      assert.equal(await page.evaluate(()=>monaco.editor.getModels().length),0);
      await idle();
      await row('app2.js').getByRole('checkbox').check();
      await page.click('[data-bulk=cut]');
      assert(await page.locator('#fm-clipboard').isVisible());
      await dismissNotices();
      entries[2]={...entries[2],name:'renamed.js',hash:'new'};
      await page.click('#fm-btn-refresh');
      await row('renamed.js').waitFor();
      assert(await page.locator('#fm-clipboard').isHidden());
      folderError=503;
      await row('src').locator('.fm-file-name button').click();
      await page.locator('#fm-warning').waitFor();
      assert.equal(await page.locator('.fm-file-row').count(),5);
      assert(await page.isDisabled('#fm-btn-upload'));
      assert(await page.isDisabled('#fm-new'));
      folderError=0;
      await page.click('#fm-warning button');
      await row('pages').waitFor();
      await idle();
      assert(await page.locator('#fm-warning').isHidden());
      folderError=403;
      await page.click('#fm-btn-refresh');
      await page.locator('#fm-warning').waitFor();
      assert.equal(await page.locator('.fm-file-row').count(),0);
      assert(await page.isDisabled('#fm-btn-upload'));
      await page.unroute('**/elfinder',filesRoute);
    }
    if(tab==='vhost'){
      const limit=page.locator('[name=client_max_body_size]');
      await pick(page.locator('.pm-nginx [data-preset] select'),'50M');
      assert.equal(await limit.inputValue(),'50M');
      assert(!await page.evaluate(()=>dispatchEvent(new Event('beforeunload',{cancelable:true}))),'Unsaved Nginx limit should warn on leave');
      await limit.fill('0M');
      assert(!await limit.evaluate(el=>el.checkValidity()));
      await limit.fill('25M');
      assert.equal(await page.locator('.pm-nginx [data-preset] select').inputValue(),'');
      assert.equal(await limit.evaluate(el=>new FormData(el.form).get(el.name)),'25M');
      const editor=page.locator('#site-directives');
      const example=page.getByRole('button',{name:'Supported site rules and examples'});
      await example.click();
      assert(await page.locator('.ng-examples').isVisible());
      assert(!await page.locator('.ng-examples button').filter({hasText:'websocket'}).count());
      await page.getByRole('button',{name:'spa_fallback on;'}).click();
      assert.equal(await editor.inputValue(),'spa_fallback on;');
      await example.click();
      await page.getByRole('button',{name:'Save upload limit'}).click();
      assert.match(await page.innerText('#confirm-modal-message'),/unsaved Nginx/);
      await page.keyboard.press('Escape');
      await page.getByRole('button',{name:'Validate and save'}).click();
      assert.match(await page.innerText('#confirm-modal-message'),/unsaved upload limit/);
      await page.keyboard.press('Escape');
      assert.equal(await editor.inputValue(),'spa_fallback on;');
      assert.equal(await limit.inputValue(),'25M');
      for(const rule of ['add_header Referrer-Policy invalid;', 'rewrite /foo?arg /other;',
        'redirect /a /b;\nrewrite /b /c;', 'redirect /blog/index.html /blog;', 'redirect /a /a;']){
        await editor.fill(rule);
        assert(!await editor.evaluate(el=>el.checkValidity()),rule);
      }
      await editor.fill('redirect /old /;\nrewrite /help /guide;\nadd_header X-Frame-Options DENY;');
      assert(await editor.evaluate(el=>el.checkValidity()));
      await editor.fill('websocket on;');
      assert.match(await page.innerText('#ng-error'),/proxy site/);
      await editor.fill('gzip on;\nsend_timeout 301s;');
      assert.match(await page.innerText('#ng-error'),/Line 2/);
      assert(!await editor.evaluate(el=>el.checkValidity()));
      await page.locator('[data-reset]').click();
      assert.equal(await editor.inputValue(),'');
      assert(await editor.evaluate(el=>el.checkValidity()));
      await page.locator('[data-nginx-editor] [data-expand]').click();
      assert(await page.locator('[data-nginx-editor].ng-expanded').count());
      await page.getByRole('button',{name:'Open code editor'}).click();
      await page.locator('.pm-editor .monaco-editor').waitFor({timeout:10000});
      await page.evaluate(()=>window.monaco.editor.getEditors().find(e=>e.getDomNode().closest('.pm-editor')).setValue('gzip on;'));
      assert.equal(await page.inputValue('#site-directives'),'gzip on;');
      await example.click();
      await page.getByRole('button',{name:'send_timeout 60s;'}).click();
      assert.equal(await editor.evaluate(el=>new FormData(el.form).get('directives')),'gzip on;\nsend_timeout 60s;');
      await page.getByRole('button',{name:'Use plain text'}).click();
      assert(await editor.isVisible());
      await page.getByRole('button',{name:'Generated configuration'}).click();
      assert(await page.locator('.ng-preview').isVisible());
      await page.locator('[data-reset]').click();
      await limit.fill(await limit.evaluate(el=>el.defaultValue));
      const rules='client_max_body_size 5M;';
      const config='server {\n  listen 80;\n  server_name studio.test;\n  client_max_body_size 5M;\n}';
      const history=[{Actor:1,At:'2026-01-02T12:30:00Z',Text:rules+'\ngzip on;'}];
      let calls=[];
      await page.route('**/manage/vhost',route=>{
        const input=new URLSearchParams(route.request().postData());
        const action=input.get('vhost_action');
        calls.push(action);
        if(calls.length===1)return route.fulfill({status:503,json:{error:'Host service unavailable.',notice:{kind:'error',title:'Host service unavailable.'}}});
        if(action==='view')return route.fulfill({json:{Version:'1'.repeat(64),Config:config,Text:rules,History:history}});
        assert.equal(input.get('revision'),'1'.repeat(64));
        if(action==='save'&&calls.filter(a=>a==='save').length===1)return route.fulfill({json:{}});
        if(action==='test')return route.fulfill({json:{Config:config.replace('5M;','5M;\n  gzip on;')}});
        return route.fulfill({status:422,json:{error:'Configuration changed. Refresh before retrying.'}});
      });
      const ng=page.locator('#dc-nginx');
      await ng.getByRole('tab',{name:'Advanced'}).click();
      await ng.getByText('Host service unavailable.').waitFor({timeout:3500});
      await ng.getByText('Retry',{exact:true}).click();
      await ng.locator('.ng-code .monaco-editor').waitFor({timeout:10000});
      const activeDraft=()=>page.evaluate(()=>window.monaco.editor.getEditors().find(e=>e.getDomNode().closest('.ng-code')).getValue());
      assert.equal(await activeDraft(),rules);
      const save=ng.getByRole('button',{name:'Save & reload'});
      assert(await save.isDisabled());
      await ng.getByRole('tab',{name:'History'}).click();
      await ng.locator('summary:visible').click();
      await ng.getByText('Restore to editor').click();
      await acceptAction();
      await ng.locator('.ng-code .monaco-editor').waitFor();
      assert.equal(await activeDraft(),history[0].Text);
      await ng.getByRole('tab',{name:'Basic'}).click();
      await ng.getByText('Validate and save').click();
      await ng.getByText(/Save or discard the Advanced draft/).waitFor({timeout:3500});
      assert.equal(await activeDraft(),history[0].Text);
      await ng.getByText('Test config').click();
      await ng.getByText(/Test passed/).waitFor();
      assert.match(await ng.locator('.ng-output').innerText(),/gzip on/);
      assert(await save.isEnabled());
      await save.click();
      await acceptAction();
      await ng.getByText(/Could not confirm the reload/).waitFor();
      assert.equal(await activeDraft(),history[0].Text);
      assert(await save.isDisabled());
      await ng.getByText('Test config').click();
      await ng.getByText(/Test passed/).waitFor();
      await save.click();
      await acceptAction();
      await ng.getByText(/Configuration changed/).waitFor();
      assert.equal(await activeDraft(),history[0].Text);
      await ng.getByText('Discard draft').click();
      assert.equal(await activeDraft(),rules);
      assert(await save.isDisabled());
      await ng.getByText('Advanced examples').click();
      await ng.getByRole('button',{name:/gzip_comp_level/}).click();
      await ng.getByText('Test config').click();
      await ng.getByText(/Test passed/).waitFor();
      await ng.getByText('Compare changes').click();
      await ng.getByText('Proposed rules').waitFor();
      await ng.getByText('Reset to default').click();
      await acceptAction();
      assert.equal(await activeDraft(),rules);
      assert(await save.isDisabled());
      assert.deepEqual(calls,['view','view','test','save','test','save','test']);
      assert(await page.evaluate(()=>document.body.scrollWidth<=innerWidth));
      await page.unroute('**/manage/vhost');
    }
    if (tab === "ssl") {
      const add=page.locator('[data-pa-open=pa-alias]');
      if(view==='site'){
        assert(await add.isDisabled());
        assert.match(await page.innerText('[data-coverage-note]'),/0 of 2/);
        assert.equal(await page.locator('.pa-cert form[action$="/renew"]').count(),0);
      }else{
        await add.click();
        const dialog=page.getByRole('dialog',{name:'Add domain'});
        const domain=dialog.locator('[name=domain]');
        for(const value of ['https://example.com','NODE.TEST','example.com:80','localhost','bad-.test','bad..test','a'.repeat(64)+'.test','a'.repeat(60)+'.'+'b'.repeat(60)+'.test']){
          await domain.fill(value);
          assert(!await domain.evaluate(el=>el.checkValidity()));
        }
        await domain.fill('www.node.test');
        assert(await domain.evaluate(el=>el.form.checkValidity()&&!!new FormData(el.form).get('_csrf')));
        await page.keyboard.press('Escape');
      }
      await page.goto('http://deploycp.invalid/'+view+'#domains');
      await page.locator('#panel-ssl.manage-panel-active').waitFor({timeout:3000});
      const manage=page.getByRole('button',{name:'Manage certificates'});
      await manage.click();
      await page.getByRole('menuitem',{name:'Import certificate'}).click();
      const pem=page.getByRole('dialog',{name:'Import certificate'}).locator('[name=private_key]');
      assert(!await pem.evaluate(el=>el.form.checkValidity()));
      await pem.fill('synthetic private field');
      await page.keyboard.press('Escape');
      await manage.click();
      await page.getByRole('menuitem',{name:'Import certificate'}).click();
      assert.equal(await pem.inputValue(),'');
      await page.keyboard.press('Escape');
      await manage.press('Enter');
      await page.getByRole('menuitem',{name:'Self-signed certificate'}).click();
      await page.locator('form[action$="/self-signed"] button').click();
      await page.locator('#confirm-modal-message').waitFor({state:'visible', timeout:3000});
      assert.match(await page.innerText('#confirm-modal-message'),/replace any active certificate/);
      await page.locator('button[data-confirm-cancel]:visible').first().click();
      assert.equal(certificatePosts,0);
      await page.keyboard.press('Escape');
    }
    if (view === "enroll") {
      assert.equal(await page.locator("script, a").count(), 0);
      assert.equal(await page.getByText("Sign out", {exact:true}).evaluate(el => el.form.getAttribute("action")), "/logout");
      assert.equal(await page.getByText("Set up authenticator", {exact:true}).evaluate(el => el.form.getAttribute("action")), "/profile/factor/start");
    } else {
      assert(await page.evaluate(() => !!window.panel && !!document.querySelector("#dc-shell svg")));
    }
    assert.equal(await page.evaluate(() => document.body.scrollWidth), width);
    if (view === "create") {
      assert.equal(await page.locator(".pw-stack-icon .runtime-logo, .pw-stack-icon svg").count(), 7);
      await page.locator('.sa-tile[data-kind="docker"]').click();
      const setup=page.locator('#sa-docker'), install=setup.getByRole('button',{name:'Install Docker'});
      await install.waitFor({timeout:4000});
      await setup.screenshot({path:path.join(fixtures,'setup'+width+'.png'),animations:'disabled'});
      page.once('dialog',d=>d.dismiss());
      await install.click();
      assert.equal(installs,0);
      for(const expected of [/Check package sources/,/Ready · Engine/]){
        page.once('dialog',d=>d.accept('INSTALL'));
        await install.click();
        assert(await page.locator('.pw-submit-btn').isDisabled());
        assert(await page.locator('[name=create_kind]').first().isDisabled());
        await setup.locator('output').getByText(expected).waitFor({timeout:7000});
        assert(await page.locator('.pw-submit-btn').isEnabled());
      }
      assert.equal(installs,2);
      assert(await install.isHidden());
      await page.getByRole("button", {name:"Clear form"}).click();
      await page.locator('.sa-tile[data-kind="static"]').click();
      await page.fill("#sa-domain", "old.test");
      assert(await page.locator("#sa-root-path").evaluate(el=>el.readOnly));
      await page.click(".pw-pass-generate");
      assert.match(await page.inputValue("#sa-pass"), /^[A-Za-z0-9_-]{24}$/);
      await page.getByRole("button", {name: "Clear form"}).click();
      assert.equal(await page.inputValue("#sa-pass"), "");
      assert.equal(await page.inputValue("#sa-domain"), "");
      await page.locator('.sa-tile[data-kind="static"]').click();
      await page.fill("#sa-domain", "demo.test");
      assert.match(await page.inputValue("#sa-root-path"), /demo[.]test\/htdocs$/);
      await page.fill("#sa-site-username", "demo");
      await page.fill("#sa-pass", "Fixture-only&+126");
      await page.click(".pw-submit-btn");
      const alert = page.locator("#sa-submit-error");
      await alert.getByText(/Another operation is running/).waitFor({timeout: 5000});
      assert.equal(await page.inputValue("#sa-domain"), "demo.test");
      assert.equal(await page.inputValue("#sa-pass"), "Fixture-only&+126");
      assert(await page.locator(".pw-submit-btn").isEnabled());
      assert.equal(await page.evaluate(() => document.body.scrollWidth), width);
    }
    await page.screenshot({path: path.join(fixtures, view + (["node", "site"].includes(view) ? tab : "") + width + ".png"), animations: "disabled"});
    if (view === "node" && tab === "runtime") {
      assert.equal(await page.locator('#runtime-settings-form [name=runtime_version]').count(),0);
      assert(await page.locator('[name=runtime_apply]').first().isDisabled());
      await page.locator('.pm-tuning summary').click();
      await pick(page.locator('#rt-pm'),'pm2');
      assert(await page.locator('[name=workers]').isDisabled());
      await pick(page.locator('[name=exec_mode]'), 'cluster');
      assert(await page.locator('[name=workers]').isEnabled());
      assert.equal(await page.locator('[name=workers]').getAttribute('max'), '256');
    }
    if (view === 'pending') {
      assert.deepEqual(await page.locator('#ca-pm option').allTextContents(), ['systemd','gunicorn','uwsgi']);
      await page.locator('#create-app-form summary').click();
      const variable = page.locator('input[name=port_env]');
      assert.equal(await variable.inputValue(), '');
      await variable.fill('APP-PORT');
      assert.equal(await variable.evaluate(el => el.checkValidity()), false);
      await variable.fill('APP_PORT');
      assert.equal(await variable.evaluate(el => el.checkValidity()), true);
      await variable.evaluate(el => el.scrollIntoView({block:'center'}));
      await page.screenshot({path:path.join(fixtures,'runtime-port'+width+'.png'),animations:'disabled'});
    }
    if ((view === "node" || view === "go") && tab === "operations") {
      assert.equal(await page.locator('[name=restart_after_deploy]').isChecked(),false);
      assert(await page.locator('[name=build_subdir]').isDisabled());
      assert(!await page.locator('#build-note').isVisible());
      assert(!await page.locator('#restart-note').isVisible());
      await page.locator('[name=restart_after_deploy]').check();
      assert(await page.locator('#restart-note').isVisible());
      await page.locator('[name=restart_after_deploy]').uncheck();
      await pick(page.locator('[name=build_preset]'), view === 'go' ? 'go-build' : 'npm-ci-build');
      assert.match(await page.innerText('#build-note'),view==='go'?/Go dependencies/:/npm ci/);
      assert(!await page.locator('form[action$="/runtime-restart"]').evaluate(el=>new FormData(el).has('repo_url')));
      assert(await page.locator('[name=build_subdir]').isEnabled());
      await pick(page.locator('[name=build_preset]'), view === 'go' ? 'go-test-build' : 'npm-ci-test-build');
      if (view === 'node') {
        const importButton = page.locator('[data-pa-open=git-import]');
        await importButton.click();
        const privateKey = page.getByRole('dialog').locator('[name=deploy_key_private]');
        await privateKey.fill('fixture-only');
        await page.getByRole('button',{name:'Import key',exact:true}).click();
        await page.getByRole('alertdialog').getByText(/Replace this site/).waitFor();
        await page.getByRole('alertdialog').getByText('Cancel').click();
        await page.getByRole('dialog').getByText('Cancel').click();
        await importButton.click();
        assert.equal(await privateKey.inputValue(),'');
        await page.keyboard.press('Escape');
        const generate = page.locator('[name=deploy_key_action][value=generate]');
        assert(!await generate.evaluate(b=>new FormData(b.form).has('deploy_key_private')));
        await generate.click();
        await page.locator('#confirm-modal-message').waitFor({state:'visible',timeout:3000});
        assert.match(await page.innerText('#confirm-modal-message'), /Replace this site/);
        await page.locator('button[data-confirm-cancel]:visible').first().click();
        assert.equal(await page.locator('.op-key-form [name=replace_public]').inputValue(),'fixture-public');
      }
      const remote = page.locator('[name=repo_url]');
      await remote.fill('https://example.test/org/site.git');
      await page.locator('[name=deploy_config_action]').click();
      await page.locator('#git-result').waitFor({state:'visible',timeout:3000});
      assert.match(await page.innerText('#git-progress'),view === 'go' ? /completed/ : /failed/);
      if (view === 'node') {
        await page.locator('#git-progress').evaluate(el => el.scrollIntoView({block:'center'}));
        await page.screenshot({path:path.join(fixtures,'job'+width+'.png'),animations:'disabled'});
      }
      const posted = page.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/deploy-config'), {timeout:4000});
      await remote.press('Enter');
      const values = new URLSearchParams((await posted).postData());
      assert.equal(values.get('repo_url'), 'https://example.test/org/site.git');
      for (const key of ['key_only','deploy_key_action','deploy_config_action','deploy_key_private']) assert(!values.has(key));
    }
    if(tab==='cron-jobs'&&view==='site-limited'){
      assert.equal(await page.locator('.cron-job-card small').filter({hasText:'Next run'}).count(),await page.locator('.cron-job-card').count())
      assert.equal(await page.locator('[data-section=git-deploy],[data-section=backups],[data-section=repair]').count(),0);
      const job=page.getByRole('dialog');
      for(const [id,mode,schedule] of [[1,'weekly','7 22 * * 0'],[2,'custom','*/15 * * * 1-5'],[3,'daily','@daily']]){
        const menu=page.getByRole('button',{name:'Actions for job #'+id});
        await menu.click();
        await page.getByRole('menuitem',{name:'Edit'}).click();
        await job.waitFor();
        assert.equal(await job.locator('#cron-builder-mode').inputValue(),mode);
        assert.equal(await job.locator('[name=schedule]').inputValue(),schedule);
        assert.equal(await job.locator('[name=job_id]').inputValue(),String(id));
        if(id===1)assert.equal(await job.locator('[name=command]').inputValue(),'cd htdocs\nphp artisan schedule:run');
        if(id===3){
          assert.equal(await job.locator('[name=command]').inputValue(),"echo '<test>'");
          await job.locator('#cron-hour').fill('9');
          assert.equal(await job.locator('[name=schedule]').inputValue(),'0 9 * * *');
        }
        await job.getByText('Cancel').click();
        await menu.click();
        await page.getByRole('menuitem',{name:'Delete'}).click();
        assert((await page.innerText('#confirm-modal-message')).includes(schedule));
        await page.getByRole('alertdialog').getByText('Cancel').click();
      }
      await page.locator('[data-cron-new]').click();
      assert.equal(await job.locator('[name=job_id]').inputValue(),'');
      assert.equal(await job.locator('[name=command]').inputValue(),'');
      await page.keyboard.press('Escape');
    }
    if (tab === 'cron-jobs' && view==='site') {
      assert(await page.getByText('No cron jobs configured').isVisible());
      await page.locator('[data-cron-new]').click();
      const form = page.locator('#cron-job-form');
      await form.locator('[name=command]').fill('php htdocs/cron.php');
      const checkSchedule = async expected => {
        assert.equal(await form.evaluate(el => el.checkValidity() && new FormData(el).get('schedule')), expected);
        assert.equal(await page.inputValue('#cron-schedule-preview'),expected);
      };
      await checkSchedule('0 */6 * * *');
      await page.fill('#cron-minute','7');
      await pick(page.locator('#cron-builder-mode'),'daily');
      await page.fill('#cron-hour','22');
      await checkSchedule('7 22 * * *');
      await pick(page.locator('#cron-builder-mode'),'weekly');
      await pick(page.locator('#cron-weekday'),'0');
      await checkSchedule('7 22 * * 0');
      await pick(page.locator('#cron-builder-mode'),'monthly');
      await page.fill('#cron-monthday','31');
      await checkSchedule('7 22 31 * *');
      assert.match(await page.innerText('#cron-human-preview'),/Skips months/);
      await pick(page.locator('#cron-builder-mode'),'custom');
      assert.equal(await form.evaluate(el=>el.checkValidity()),false);
      for(const invalid of ['65 28 * * 1','* * * * 8','10/2 * * * *','* * 31-2 * *','* */25 * * *','@sometimes']){
        await page.fill('#cron-custom',invalid);
        assert(!await form.evaluate(el=>el.checkValidity()),invalid);
      }
      await page.fill('#cron-custom','@daily');
      await checkSchedule('@daily');
      assert.match(await page.innerText('#cron-human-preview'),/midnight/);
      await form.locator('[name=command]').fill('é'.repeat(2049));
      assert(!await form.evaluate(el=>el.checkValidity()));
      await form.locator('[name=command]').fill('é'.repeat(2048));
      await checkSchedule('@daily');
      await page.fill('#cron-custom','  */15   * * * 1-5 ');
      await checkSchedule('*/15 * * * 1-5');
      await pick(page.locator('#cron-builder-mode'),'hourly');
      await checkSchedule('7 */6 * * *');
    }
    if (tab === 'logs') {
      await page.locator('#log-viewer').getByText(/Use Refresh to retry/).waitFor({timeout:3000});
      await page.click('#log-update');
      await page.locator('.log-line-text').waitFor({timeout:3000});
      assert.equal(await page.locator('.log-line-text').textContent(),'fixture <em>literal</em> log');
      assert.equal(await page.locator('#log-viewer em').count(),0);
      await page.fill('#log-search','literal');
      await page.locator('#log-viewer mark').waitFor({timeout:3000});
      await page.fill('#log-search','');
      await pick(page.locator('#log-lines'),'100');
      await page.locator('#log-viewer .log-method').waitFor({timeout:3000});
      assert.equal(await page.locator('.log-line-text').textContent(), accessLine);
      assert.equal(await page.locator('#log-viewer .log-path').first().textContent(), '/path?a=1&b=2');
      assert.equal(await page.locator('#log-viewer em').count(),0);
      assert.equal(logLists,2);
      await page.click('#log-update');
      await page.locator('#log-file option[value="logs/worker.log"]').waitFor({state:'attached',timeout:3000});
      assert.equal(await page.inputValue('#log-file'),'runtime-info.json');
      assert(await page.locator('#log-controls [data-log-export]').isHidden());
      assert.equal(await page.inputValue('#log-lines'),'100');
      const logs=page.getByRole('combobox',{name:'Search log files'});
      await logs.click();
      await logs.fill('worker');
      await page.getByRole('option',{name:/worker.log/}).click({timeout:4000});
      const archive=page.locator('#log-controls [data-log-export]');
      await archive.waitFor({timeout:4000});
      const period=archive.locator('select[name=period]');
      assert.equal(await period.inputValue(),'today');
      await pick(period,'custom');
      await archive.locator('[name=from]').fill('2026-12-30');
      await archive.locator('[name=to]').fill('2026-12-30');
      await archive.screenshot({path:path.join(fixtures,'log-export'+width+'.png')});
      const [req, gz]=await Promise.all([page.waitForRequest(r=>r.url().includes('download=1'),{timeout:4000}),
        page.waitForEvent('download',{timeout:4000}),archive.locator('button[type=submit]').click()]);
      assert.equal(gz.suggestedFilename(),'worker.log.gz');
      assert.deepEqual(Object.fromEntries(new URL(req.url()).searchParams),{download:'1',file:'logs/worker.log',period:'custom',from:'2026-12-30',to:'2026-12-30'});
      await pick(period,'all');
      await page.route('**/log-content?*download=1*',r=>r.fulfill({contentType:'application/gzip',body:''}),{times:1});
      await archive.locator('button[type=submit]').click();
      await archive.getByText(/download was empty/).waitFor({timeout:4000});
      assert(await archive.locator('[name=from]').isDisabled());
      await page.route('**/log-content?*download=1*',r=>r.fulfill({status:422,json:{error:'No log entries found for this period.'}}),{times:1});
      await archive.locator('button[type=submit]').click();
      await archive.getByText(/No log entries found/).waitFor({timeout:4000});
      await pick(period,'today');
      assert.equal(await archive.getByText(/No log entries found/).count(),0);
      await page.click('#log-expand');
      assert.equal(await page.getAttribute('#log-expand','aria-pressed'),'true');
      await logs.click();
      await page.getByRole('listbox').waitFor();
      await page.keyboard.press('Escape');
      await page.getByRole('listbox').waitFor({state:'hidden'});
      assert.equal(await page.getAttribute('#log-expand','aria-pressed'),'true');
      await page.click('#log-expand');
      await page.locator('#log-summary-label').filter({hasText:'Updated '}).waitFor({timeout:3000});
      assert.equal(await page.innerText('#log-meta'),'logs/worker.log');
      assert.equal(await page.innerText('#log-summary-count'),'1 line');
      await page.screenshot({path:path.join(fixtures,'discover'+width+'.png'),animations:'disabled'});
      const refresh = () => page.click('#log-update');
      const waitCount = text => page.waitForFunction(value => document.querySelector('#log-summary-count').textContent===value,text,{timeout:3500});
      const query = text => page.fill('#log-search',text);
      const toggle = name => page.getByRole('switch',{name,exact:true});
      sample = 'INFO one\r\nWARN a.b and A.B\r\nERROR axb\r\nDEBUG a.b <b>\r\n';
      await refresh();
      await waitCount('4 lines');
      for (const level of ['info-level','warn','err','debug']) assert.equal(await page.locator('#log-viewer .log-'+level).count(),1);
      await page.keyboard.press('Control+f');
      assert(await page.locator('#log-search').evaluate(el=>el===document.activeElement));
      await query('a.b');
      await page.keyboard.press('Shift+Enter');
      await waitCount('2 of 4 lines');
      assert.equal(await page.innerText('#log-position'),'3 / 3');
      await page.keyboard.press('Enter');
      assert.deepEqual(await page.locator('.log-line-no').allTextContents(),['2','4']);
      assert.equal(await page.innerText('#log-position'),'1 / 3');
      await page.keyboard.press('Enter');
      assert.equal(await page.innerText('#log-viewer mark.active'),'A.B');
      await page.click('#log-next');
      assert.equal(await page.innerText('.log-line.current .log-line-no'),'4');
      await page.click('#log-prev');
      assert.equal(await page.innerText('#log-position'),'2 / 3');
      await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:t=>window.copied=t}}));
      await page.click('#log-copy');
      const filtered = 'WARN a.b and A.B\nDEBUG a.b <b>';
      assert.equal(await page.evaluate(()=>window.copied),filtered);
      await page.evaluate(()=>{
        const range = document.createRange(), marks=document.querySelectorAll('#log-viewer mark');
        range.setStart(marks[1].firstChild,0);
        range.setEnd(marks[2].firstChild,3);
        window.getSelection().removeAllRanges();
        window.getSelection().addRange(range);
      });
      await page.click('#log-copy');
      assert.equal(await page.evaluate(()=>window.copied),'A.B\nDEBUG a.b');
      await page.evaluate(()=>{
        const range = document.createRange();
        range.setStart(document.querySelectorAll('#log-viewer mark')[1].firstChild,1);
        range.setEndAfter(document.querySelector('#log-viewer'));
        window.getSelection().removeAllRanges();
        window.getSelection().addRange(range);
      });
      await page.click('#log-copy');
      assert.equal(await page.evaluate(()=>window.copied),'.B\nDEBUG a.b <b>');
      // A selection with no log text must never fall back to copying every row.
      await page.evaluate(()=>{
        window.copied = null;
        const range = document.createRange();
        range.selectNodeContents(document.querySelector('.log-line-no'));
        window.getSelection().removeAllRanges();
        window.getSelection().addRange(range);
      });
      await page.click('#log-copy');
      assert.equal(await page.evaluate(()=>window.copied),null);
      const [download] = await Promise.all([page.waitForEvent('download',{timeout:4000}),page.click('#log-download')]);
      assert.equal(download.suggestedFilename(),'worker.log.txt');
      assert.equal(await readFile(await download.path(),'utf8'),filtered);
      await page.click('#log-regex');
      await waitCount('3 of 4 lines');
      await query('a[.]b');
      await page.keyboard.press('Enter');
      await waitCount('2 of 4 lines');
      assert.equal(await page.innerText('#log-position'),'2 / 3');
      await query('[');
      await page.getByText(/Invalid regular expression/).waitFor({timeout:3000});
      assert(await page.isDisabled('#log-copy'));
      await page.click('#log-regex');
      await waitCount('0 of 4 lines');
      await query('');
      await waitCount('4 lines');
      logFailure = 503;
      await refresh();
      await page.locator('#log-warning').waitFor();
      assert.equal(await page.locator('.log-line').count(),4);
      logFailure = 0;
      const waitIdle = () => page.waitForFunction(()=>!document.querySelector('#log-update').disabled,null,{timeout:3500});
      for (const [path,json] of [['log-files',{}],['log-content?*',{}],['log-content?*',{content:'wrong',file:'different.log'}]]) {
        await page.route('**/'+path,route=>route.fulfill({json}),{times:1});
        await refresh();
        await waitIdle();
        assert(await page.isVisible('#log-warning'));
        assert.equal(await page.locator('.log-line').count(),4);
      }
      let release;
      const delayed = new Promise(resolve=>release=resolve);
      await page.route('**/log-content?*',async route=>{
        await delayed;
        await route.fulfill({json:{content:'outdated'}}).catch(()=>{});
      },{times:1});
      const started = page.waitForRequest('**/log-content?*',{timeout:3000});
      await toggle('Live tail').click();
      await started;
      await toggle('Live tail').click();
      release();
      await waitIdle();
      assert.equal(await page.locator('.log-line').count(),4);
      sample = Array.from({length:100},(_,i)=>'line '+i).join('\n');
      await pick(page.locator('#log-lines'),'2000');
      await waitCount('100 lines');
      await page.locator('#log-viewer').evaluate(el=>el.scrollTop=0);
      await page.locator('#log-jump').waitFor({timeout:3000});
      sample += '\nnewest';
      await toggle('Live tail').click();
      await page.locator('#log-jump').filter({hasText:'New lines'}).waitFor({timeout:4000});
      assert.equal(await page.locator('.log-line').count(),100);
      await page.click('#log-jump');
      await waitCount('101 lines');
      assert(await page.locator('#log-viewer').evaluate(el=>el.scrollHeight-el.scrollTop-el.clientHeight<=1));
      await toggle('Live tail').click();
      await toggle('Auto-scroll').click();
      const scrollTop = () => page.locator('#log-viewer').evaluate(el=>el.scrollTop);
      const position = await scrollTop();
      sample += '\nmore';
      await toggle('Live tail').click();
      await waitCount('102 lines');
      assert.equal(await scrollTop(),position);
      await toggle('Live tail').click();
      await page.click('#log-wrap');
      await page.reload();
      await waitCount('102 lines');
      assert.equal(await toggle('Live tail').getAttribute('aria-checked'),'false');
      assert.equal(await toggle('Auto-scroll').getAttribute('aria-checked'),'false');
      assert.equal(await page.getAttribute('#log-wrap','aria-pressed'),'false');
      sample = Array(2000).fill('x'.repeat(127)).join('\n');
      await refresh();
      await waitCount('2000 lines');
      await query('x');
      await page.locator('#log-viewer mark.active').waitFor({timeout:4000});
      assert.equal(await page.locator('#log-viewer mark').count(),1);
      await page.click('#log-prev');
      assert.equal(await page.innerText('.log-line.current .log-line-no'),'2000');
      await query('');
      await page.locator('#log-matches').waitFor({state:'hidden'});
      sample = '\n';
      await refresh();
      await waitCount('1 line');
      assert.equal(await page.locator('.log-line-text').textContent(),'');
      sample = '';
      await refresh();
      await waitCount('0 lines');
      assert(await page.isDisabled('#log-copy'));
      sample = 'restricted';
      await refresh();
      await waitCount('1 line');
      logFailure = 403;
      await refresh();
      await page.getByText(/Check your sign-in and permissions/).waitFor({timeout:3000});
      assert.equal(await page.locator('.log-line').count(),0);
      assert(await page.isDisabled('#log-download'));
      assert(await archive.isHidden());
      assert.equal(await archive.locator('[name=file]').inputValue(),'');
      logFailure = 0;
      sample = undefined;
    }
    if (tab === 'databases') {
      const rows=page.locator('.db-row');
      assert.deepEqual(await page.locator('.db-count').allTextContents(),['1','1','2']);
      await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:t=>window.copied=t}}));
      for(const [action,value] of [['host','db.example.test'],['port','5432'],['database name','sample'],['username','reader'],['address','db.example.test:5432']]){
        await rows.nth(1).locator('.pm-more').click();
        await page.getByRole('menuitem',{name:'Copy '+action,exact:true}).click();
        assert.equal(await page.evaluate(()=>window.copied),value);
      }
      for(const index of [0,1,2,3]){
        const local=index===0||index===3;
        const title=local?'Change password':'Update saved credentials';
        await rows.nth(index).locator('.pm-more').click();
        await page.getByRole('menuitem',{name:title}).click();
        const dialog=page.getByRole('dialog',{name:title});
        const pw=dialog.locator('[name=password]');
        assert.equal(await pw.inputValue(),'');
        assert.equal(await pw.getAttribute('type'),'password');
        if(!local)assert.match(await dialog.innerText(),/Only the saved connection/);
        await dialog.locator('[data-generate]').click();
        assert.equal((await pw.inputValue()).length,24);
        await dialog.locator('[data-reveal]').click();
        assert.equal(await pw.getAttribute('type'),'text');
        await page.keyboard.press('Escape');
        await dialog.waitFor({state:'hidden'});
        assert(await rows.nth(index).locator('[name=password]').evaluate(el=>!el.value&&el.type==='password'));
      }
      const sql = page.locator('form:has(input[name=confirm_database])');
      const removeConnection=async form=>{
        await form.locator('xpath=ancestor::*[contains(@class,"db-card-actions")]').locator('.pm-more').click({timeout:4000});
        await page.getByRole('menuitem',{name:/Delete|Remove/}).click({timeout:4000});
      };
      await removeConnection(sql);
      assert.match(await page.innerText('#confirm-modal-message'), /studio_main.*studio_owner/);
      await page.keyboard.press('Escape');
      const trigger=sql.locator('xpath=ancestor::*[contains(@class,"db-card-actions")]').locator('.pm-more');
      await page.waitForFunction(button=>button===document.activeElement,await trigger.elementHandle(),{timeout:3000});
      await removeConnection(sql);
      const confirm = page.locator('#confirm-modal-submit');
      await page.fill('#confirm-modal-input','wrong');
      assert(await confirm.isDisabled());
      await page.fill('#confirm-modal-input','studio_main');
      await page.screenshot({path:path.join(fixtures,'sql'+width+'.png'),animations:'disabled'});
      await Promise.all([page.waitForResponse(r=>r.url().endsWith('/delete'),{timeout:4000}),confirm.click()]);
      assert.deepEqual(sqlPosts,['studio_main']);
      for (const [selector,expected] of [['[data-confirm-title="Remove Redis instance"]',/Stop and remove.*6381/],
          ['[data-confirm-message*="cache.example.test"]',/external server/],['[data-confirm-message*="db.example.test"]',/external database/]]) {
        await removeConnection(page.locator('form'+selector));
        assert.match(await page.innerText('#confirm-modal-message'),expected);
        assert(await page.locator('#confirm-modal-input').isHidden());
        await page.locator('button[data-confirm-cancel]:visible').first().click();
      }
      const redis = page.locator('form[action$="/manage/redis"]');
      assert.equal(await redis.locator('[name=port]').inputValue(), '');
      assert.equal(await redis.locator('[name=db]').getAttribute('max'), '255');
      await page.getByRole('button',{name:'Add connection'}).click();
      const add=page.getByRole('dialog',{name:'Add connection'});
      for(const engine of ['mariadb','postgres']){
        if(engine==='postgres')await pick(add.locator('#db-engine'),engine);
        const create=add.locator('form:visible');
        assert.equal(await create.locator('[name=engine]').inputValue(),engine);
        await create.locator('[type=submit]').click();
        assert.equal(await create.locator('[aria-invalid=true]').count(),3);
        await create.locator('[name=database]').fill('invalid db');
        assert.equal(await create.locator('[name=database]').getAttribute('aria-invalid'),'true');
        await create.locator('[name=database]').fill('app_db');
        await create.locator('[name=username]').fill('owner');
        await create.locator('[name=password]').fill('é'.repeat(129));
        assert.match(await create.innerText(),/256 bytes/);
        await create.locator('[data-generate]').click();
        assert.equal(await create.locator('[aria-invalid=true]').count(),0);
      }
      const enginePicker=add.getByRole('combobox',{name:'Database engine'});
      await enginePicker.press('Enter');
      await page.locator('[role=option]:focus').waitFor({timeout:3000});
      await page.keyboard.press('Escape');
      await add.locator('[role=combobox]:focus').waitFor({timeout:3000});
      await enginePicker.press('Enter');
      await page.locator('[role=option]:focus').waitFor({timeout:3000});
      await page.keyboard.press('End');
      await page.locator('[role=option]:focus').filter({hasText:'Redis'}).waitFor({timeout:3000});
      await page.keyboard.press('Enter');
      const redisPassword=redis.locator('[name=password]');
      assert.equal(await redisPassword.getAttribute('placeholder'),'Required');
      assert(await redisPassword.evaluate(field=>field.required));
      await redis.locator('[name=host]').fill('remote.test');
      assert.equal(await redisPassword.getAttribute('placeholder'),'Optional');
      assert(!await redisPassword.evaluate(field=>field.required));
      assert.equal(await redis.locator('[name=db]').getAttribute('max'), null);
      assert.equal(await redis.locator('[name=port]').getAttribute('placeholder'), '6379');
      for(const [name,bad,valid] of [['db','2147483648','256'],['port','1e3','6379']]){
        const field=redis.locator('[name='+name+']');
        await field.fill(bad);
        assert.equal(await field.getAttribute('aria-invalid'),'true');
        await field.fill(valid);
        assert.equal(await field.getAttribute('aria-invalid'),null);
      }
      await redis.locator('[name=host]').fill('127.0.0.1');
      assert.equal(await redis.locator('[name=db]').getAttribute('aria-invalid'),'true');
      await redis.locator('[name=db]').fill('255');
      await redisPassword.fill('fixture-only');
      assert(await redis.evaluate(f=>f.checkValidity()));
      await enginePicker.click();
      await page.getByRole('listbox').waitFor();
      await page.evaluate(()=>location.hash='#vhost');
      await page.locator('.manage-panel-active[data-panel=vhost]').waitFor();
      await page.getByRole('listbox').waitFor({state:'hidden'});
      await add.waitFor({state:'hidden'});
      assert.equal(await redisPassword.inputValue(),'');
      await page.goBack();
      await page.locator('.manage-panel-active[data-panel=databases]').waitFor();
    }
    if (tab === 'ssh') {
      assert.equal(await page.locator('.pa-user .pm-more').count(),1);
      await page.getByRole('button',{name:'SSH actions for studio_dev'}).click();
      await page.getByRole('menuitem',{name:'Reset Password'}).click();
      await page.getByRole('dialog',{name:'Reset Password'}).waitFor({timeout:3000});
      const reset=page.getByRole('dialog',{name:'Reset Password'});
      assert.equal(await reset.locator('[name=password]').getAttribute('type'),'password');
      await reset.locator('[data-generate]').click();
      await reset.locator('[type=submit]').click();
      await page.getByRole('alertdialog').getByText(/revokes/).waitFor({timeout:3000});
      await page.keyboard.press('Escape');
      await page.keyboard.press('Escape');
      await pane('FTP users');
      await page.getByRole('heading',{name:'FTP Users',exact:true}).waitFor();
      await page.locator('[data-pa-open=pa-add-ftp]').click();
      await page.getByRole('dialog').locator('[name=password]').fill('temporary-password');
      await page.goBack();
      await page.waitForFunction(()=>document.activeElement?.getAttribute('role')==='tab'&&document.activeElement.textContent.includes('SSH users'),null,{timeout:3000});
      assert.equal(await page.locator('#ftp-password').inputValue(),'');
      await pane('SSH users');
      const forwarding=page.locator('[data-forwarding]');
      assert.equal(await forwarding.count(),1);
      await forwarding.locator('form').evaluate(f=>f.dataset.ssh='ssh -p 7722 studio_dev@192.0.2.1');
      await forwarding.locator('summary').click();
      await forwarding.getByText('Copy tunnel').waitFor({timeout:4000});
      assert.match(await forwarding.locator('output').innerText(), /127.0.0.1:13307/);
      assert.match(await forwarding.locator('code').innerText(),/-L 127.0.0.1:3306:127.0.0.1:3306 -p 7722 studio_dev@192.0.2.1/);
      assert(await forwarding.locator('code').evaluate(code=>code.scrollWidth<=code.clientWidth+1));
      await forwarding.screenshot({path:path.join(fixtures,'forward'+width+'.png'),animations:'disabled'});
      const filter=forwarding.getByRole('searchbox');
      assert.match(await forwarding.locator('[data-selected]').innerText(),/1 selected/);
      await filter.fill('Redis');
      await forwarding.locator('form').evaluate(f=>f.addEventListener('submit',event=>{
        f.dataset.enterSubmitted='yes';
        event.preventDefault();
      },{once:true}));
      await filter.press('Enter');
      assert.equal(await forwarding.locator('form').getAttribute('data-enter-submitted'),null);
      assert(await forwarding.getByText('Copy tunnel').isHidden());
      assert(await forwarding.getByLabel(/MariaDB/).isHidden());
      assert(await forwarding.getByLabel(/MariaDB/).isChecked());
      await filter.clear();
      await forwarding.getByLabel(/MariaDB/).uncheck();
      assert(await forwarding.getByText('Copy tunnel').isHidden());
      assert(await forwarding.getByText('Save forwarding').isDisabled());
      await forwarding.getByLabel(/Redis/).check();
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      await forwarding.getByRole('switch',{name:/Allow local/}).click();
      assert(await forwarding.locator('fieldset').isHidden());
      assert.deepEqual(await forwarding.locator('form').evaluate(f=>[...new FormData(f).keys()]),['_csrf','revision']);
      assert.equal(await forwarding.locator('[name=revision]').inputValue(),'reviewed');
      const options=Array.from({length:17},(_,i)=>({Key:'db'+i,Label:'Service '+i,Port:3000+i,Selected:i<16}));
      await page.route('**/forwarding',route=>route.fulfill({json:{enabled:true,revision:'many',choices:options}}),{times:1});
      await forwarding.locator('summary').click();
      await forwarding.locator('summary').click();
      const extra=forwarding.locator('[name=destination][value=db16]');
      await extra.waitFor({timeout:3000});
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      await extra.check();
      assert(await forwarding.getByText('Save forwarding').isDisabled());
      await extra.uncheck();
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      await page.route('**/forwarding',route=>route.fulfill({json:{enabled:true,revision:'reviewed',choices:[]}}),{times:1});
      await forwarding.locator('summary').click();
      await forwarding.locator('summary').click();
      await forwarding.getByText(/Destinations unavailable/).waitFor({timeout:4000});
      assert.equal(await forwarding.locator('[name=destination]').count(),0);
      assert(await forwarding.getByText('Save forwarding').isDisabled());
      await forwarding.getByRole('switch',{name:/Allow local/}).click();
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      await pane('FTP users');
      await page.locator('[data-pa-open=pa-add-ftp]').click();
      const ftp = page.getByRole('dialog').locator('[name=home_dir]');
      assert.equal(await page.getByRole('dialog').locator('[name=password]').getAttribute('type'),'password');
      assert.equal(await ftp.inputValue(), '/home/deploycp-sites/studio.test/htdocs');
      assert(await ftp.evaluate(el => el.readOnly));
      const folder=page.getByRole('dialog').locator('[name=ftp_subdir]');
      await folder.fill('../outside');
      assert(!await folder.evaluate(el=>el.checkValidity()));
      await folder.fill('uploads/images');
      assert(await folder.evaluate(el=>el.checkValidity()));
      assert.match(await page.innerText('[data-ftp-preview]'),/htdocs\/uploads\/images$/);
      const password=page.getByRole('dialog').locator('[name=password]');
      await password.fill('x'.repeat(129));
      assert(!await password.evaluate(el=>el.checkValidity()));
      await password.fill('');
      assert(await password.evaluate(el=>el.checkValidity()));
      await page.keyboard.press('Escape');
    }
    if (view === "create") {
      await page.click(".pw-submit-btn");
      await page.locator('#sa-submit-error').getByText(/security token expired.*Reload.*abc-123/).waitFor({timeout:3000});
      await page.click(".pw-submit-btn");
      await page.locator('#sa-site-username-error').getByText(/Choose another/).waitFor({timeout:3000});
      assert.equal(await page.getAttribute('#sa-site-username','aria-invalid'),'true');
      assert.equal(await page.inputValue("#sa-pass"), "Fixture-only&+126");
      await page.click(".pw-submit-btn");
      await page.waitForURL("**/platforms/fixture", {timeout: 5000});
      assert.equal(attempts, 4);
    }
    if (view === "profile") {
      await page.getByRole('tab',{name:'Sessions'}).click();
      await page.getByText('Active sessions',{exact:true}).waitFor();
      const notice = page.locator(".notice-message");
      await notice.waitFor({timeout: 5000});
      assert.equal(await notice.textContent(), "Example <b>label</b> & text");
      assert.equal(await notice.locator("b").count(), 0);
    }
    if (view === "legacy-site") {
      await page.fill('#pg-subfolder','build/../public/');
      assert.match(await page.innerText('#pg-preview'),/htdocs\/public$/);
      await page.click('[data-pg-open]');
      const create=page.getByRole('dialog',{name:'Create SSH user'});
      const login=create.locator('[name=username]');
      await login.fill('invalid name');
      assert(!await login.evaluate(el=>el.checkValidity()));
      await login.fill('test_owner');
      await create.locator('[data-generate]').click();
      assert.equal(await create.locator('[name=password]').getAttribute('type'),'password');
      assert(await login.evaluate(el=>el.form.checkValidity() && !!new FormData(el.form).get('_csrf')));
      await create.locator('[data-close-dialog]').click();
      await page.click('[data-pg-open]');
      assert.equal(await login.inputValue(),'');
      assert.equal(await create.locator('[name=password]').inputValue(),'');
      await page.keyboard.press('Escape');
    }
    if (view === "access") {
      assert(await page.locator('#pg-subfolder').evaluate(i=>i.readOnly));
      assert(await page.isDisabled('#pg-directory [type=submit]'));
      assert(await page.isDisabled('.pg-delete button[type=submit]'));
      assert.match(await page.innerText('.pg-blockers'),/Disable Varnish[\s\S]*Remove databases[\s\S]*Remove Redis connections[\s\S]*extra SSH/);
      await page.locator('.pg-blockers [href="#varnish"]').click();
      await page.locator('#panel-varnish.manage-panel-active').waitFor();
      await page.goBack();
      await page.locator('#panel-settings.manage-panel-active').waitFor();
      assert.equal(await page.locator("#siteuser-pw").count(), 0);
      assert.equal(await page.locator('[data-copy-success="SSH command copied"]').count(), 0);
      await section('ssh','SSH & FTP');
      await page.locator('[data-pa-open=pa-add-ssh]').click();
      const account=page.getByRole('dialog',{name:'Add SSH user'});
      await account.locator('[data-generate]').click();
      assert.equal(await page.locator('#ssh-password').getAttribute('type'),'password');
      await account.locator('[data-reveal]').click();
      assert.equal(await page.locator('#ssh-password').getAttribute('type'),'text');
      assert.match(await page.inputValue("#ssh-password"), /^[A-Za-z0-9_-]{24}$/);
    }
    if (view === "services") {
      await pane('Docker');
      const install=page.getByRole('button',{name:'Install Docker'});
      await install.waitFor({timeout:4000});

      await install.click();
      await page.locator('#confirm-modal-input').fill('INSTALL');
      await acceptAction();
      await page.locator('.docker-ui output').getByText(/Ready · Engine/).waitFor({timeout:7000});
      assert.equal(installs,3);
      assert(await install.isHidden());
      await page.locator('[data-engine]').click();
      await page.locator('.docker-ui output').getByText(/Ready · Engine/).waitFor({timeout:4000});
      await page.locator('[data-apps] input').check();
      page.once("dialog",dialog=>dialog.accept());
      await page.locator('[data-bulk] [data-action=start]').click();
      await acceptAction();
      await page.locator('.docker-ui output').getByText('Completed · start').waitFor({timeout:4000});
      await page.locator('[data-docker=settings]').screenshot({path:path.join(fixtures,'engine'+width+'.png'),animations:'disabled'});
      await pane('Installation');
      assert(await page.locator('#installation').isVisible());
      await pane('Runtimes');
      assert.equal(new URL(page.url()).hash,'#runtime-management');
      const goPicker = page.locator('[data-runtime-card="go"] input[role=combobox]');
      await goPicker.click();
      await page.getByRole('listbox').waitFor();
      await page.goBack();
      await page.locator('#installation').waitFor();
      await page.getByRole('listbox').waitFor({state:'hidden'});
      await pane('Runtimes');
      const cards = page.locator("[data-runtime-card]");
      assert.equal(await cards.count(), 4);
      assert.equal(await cards.locator('select.runtime-version-select').count(), 4);
      assert.equal(await cards.locator('input[name="version"]:not([type="hidden"])').count(), 0);
      assert.equal(await page.locator('[data-runtime-card="python"] [data-runtime-action="set-default"]').count(), 0);
      for (const form of await cards.locator(".runtime-controls").all()) {
        const select = form.locator("select[name]");
        const options = select.locator('option:not([value=""])');
        const count = await options.count();
        assert.equal(await select.isDisabled(), count === 0);
        assert(await form.locator("button[type=submit]").isDisabled());
        if (count) {
          const value = await options.first().getAttribute("value");
          await pick(select,value);
          assert(await form.locator("button[type=submit]").isEnabled());
          assert.equal(await form.evaluate(el => new FormData(el).get("version")), value);
          if (width >= 1024) {
            assert.equal((await select.locator('xpath=preceding-sibling::*[1]').boundingBox()).y, (await form.locator("button[type=submit]").boundingBox()).y);
          }
        }
      }
      const older = page.getByLabel("Show older maintained versions");
      const go = page.locator('[data-runtime-card="go"] .runtime-version-select');
      const old = go.locator("option[data-older-version]").first();
      await pick(go,await old.getAttribute("value"));
      await older.uncheck();
      assert.equal(await go.inputValue(), "");
      assert(await old.isDisabled());
      assert(await go.evaluate(el => el.form.querySelector("button[type=submit]").disabled));
      await goPicker.fill((await old.textContent()).trim());
      await page.getByText('No matching options',{exact:true}).waitFor({timeout:3000});
      await goPicker.press('Escape');
      await older.check();
      assert.equal(await old.isDisabled(), false);
      await pick(go,await old.getAttribute("value"));
      assert.equal(await go.evaluate(el => el.form.querySelector("button[type=submit]").disabled), false);
      await page.evaluate(()=>history.replaceState({},'', '?tab=services&profile=full#runtime-management'));
      await pane('System services');
      assert.equal(new URL(page.url()).hash,'#system');
      const list = page.locator("#service-control-list");
      const search = page.getByLabel("Search services");
      await search.fill("no-such-unit");
      assert(await page.locator("#service-no-results").isVisible());
      await search.fill("nginx");
      assert(await page.locator("#service-no-results").isHidden());
      assert.equal(await list.locator(".service-item:visible").count(), 1);
      assert.equal(await list.getByRole("link", {name:"Logs"}).getAttribute("href"), "/services/nginx/logs");
      await list.locator(".service-item:visible").screenshot({path:path.join(fixtures, "service"+width+".png")});
      await page.locator("#service-search").fill("");
      const protectedMenu=list.getByRole('button',{name:'Actions for fail2ban'});
      await protectedMenu.click();
      assert.equal(await page.getByRole('menuitem',{name:/Stop|Disable/}).count(),0);
      await page.keyboard.press('Escape');
      await pane('Runtimes');
      const section = page.locator("#runtime-management").locator("..");
      const target = width < 640 ? page.locator('[data-runtime-card="php"]') : section;
      await target.evaluate(el => el.scrollIntoView({block:"center"}));
      await target.screenshot({
        path: path.join(fixtures, "runtimes" + width + ".png"), animations: "disabled"
      });
      // Exercise form serialization, async interception and retry after an error.
      for (const form of await cards.locator('[data-runtime-action="install"]:has(select:enabled)').all()) {
        const button = form.locator("button[type=submit]");
        const action = await form.getAttribute("action");
        const [req] = await Promise.all([
          page.waitForRequest(r => new URL(r.url()).pathname === action, {timeout: 5000}),
          button.click()
        ]);
        assert.equal(req.method(), "POST");
        assert.equal(req.headers().prefer, "respond-async");
        assert.equal(req.headers()["x-deploycp-async"], "runtime");
        assert(req.postData().includes('name="_csrf"'));
        assert(req.postData().includes('name="version"\r\n\r\n' + await form.locator("select[name]").inputValue()));
        await page.locator("#runtime-terminal-output").filter({hasText:"Fixture request refused"}).waitFor({timeout:5000});
        assert(await page.locator('#runtime-terminal-close').evaluate(el=>el===document.activeElement));
        await page.keyboard.press('Escape');
        await page.locator('#runtime-terminal-modal').waitFor({state:'hidden',timeout:3000});
        assert(await button.evaluate(el=>el===document.activeElement));
        assert(await button.isEnabled());
      }
    }
    if (view === "general") {
      const active=page.locator('.settings-tab-active')
      await active.focus()
      await page.keyboard.press('ArrowRight')
      assert.equal(await page.evaluate(()=>document.activeElement.dataset.tab),'security')
      await page.keyboard.press('Enter')
      await page.locator('#panel-security').waitFor()
      await page.goBack()
      await page.locator('#panel-general').waitFor()
      const zone=page.locator('#panel-timezone')
      const picker=triggerFor(zone)
      assert.equal(await picker.getAttribute('aria-required'),'true')
      await zone.evaluate(el=>{
        el.form.addEventListener('submit',event=>{event.preventDefault();el.dataset.submitted='yes'})
      })
      const previous=await zone.inputValue()
      await picker.click()
      await picker.fill('not-a-time-zone')
      await page.getByText('No matching options',{exact:true}).waitFor({timeout:3000})
      await picker.press('Enter')
      assert.equal(await zone.getAttribute('data-submitted'),null)
      assert.equal(await zone.inputValue(),previous)
      await picker.press('Escape')
      await pick(zone,await zone.locator('option').last().getAttribute('value'))
      const identity = page.locator('form[action="/settings/general"]');
      assert.equal(await identity.count(),3);
      assert.deepEqual(await identity.evaluateAll(forms => forms.map(f => [...new FormData(f).keys()])),
        [['_csrf','panel_custom_domain'],['_csrf','proftpd_masquerade_address'],['_csrf','panel_timezone']]);
    }
    if (view === "users") {
      assert(await page.locator('#create-user-password').evaluate(el => el.required));
      const edit=page.locator('form[id^="user-update"] [name=password]').first();
      assert.equal(await edit.evaluate(el => el.required),false);
      const email=page.locator('form[id^="user-update"] [name=email]').first();
      for (const [value, expected] of [['invalid','true'],['admin@localhost',null]]) {
        await email.evaluate((el, v) => { el.value=v; el.dispatchEvent(new Event('change',{bubbles:true})); },value);
        assert.equal(await email.getAttribute('aria-invalid'),expected);
      }
      await edit.locator('..').locator('[data-generate]').evaluate(el=>el.click());
      assert.equal((await edit.inputValue()).length,24);
      for (const form of [page.locator('#st-create [data-user-form]'), page.locator('form[id^="user-update"]').first()]) {
        const id=await form.getAttribute('id')
        await page.locator(id?'.settings-user-card [data-edit]':'[data-edit=st-create]').first().click();
        await form.waitFor({timeout:3000});
        await form.evaluate(el => el.addEventListener('submit', event => {
          event.preventDefault();
          el.dataset.submitted = 'yes';
        }));
        if(!id){
          for(const [name,bad,good] of [['username','x','demo_user'],['password','short','example-password']]){
            const field=form.locator('[name='+name+']');
            await field.fill(bad);
            assert.equal(await field.getAttribute('aria-invalid'),'true');
            await field.fill(good);
            assert.equal(await field.getAttribute('aria-invalid'),null);
          }
        }
        await pick(form.locator('[data-role-select]'),'user');
        const search=form.getByRole('combobox',{name:'Allowed platforms'});
        await search.click();
        const options=page.getByRole('option');
        await options.first().waitFor({timeout:3000})
        const count=await options.count()
        assert(count>=4)
        const last=form.locator('[data-msd-check]').last();
        await options.last().click()
        assert(await last.isChecked())
        await search.fill(' PHP.TEST ');
        assert.equal(await options.count(),1);
        assert.match(await options.innerText(),/php\.test/);
        await search.fill('no-matching-platform');
        await search.press('Enter');
        assert.equal(await form.getAttribute('data-submitted'),null);
        assert.equal(await options.count(),0);
        await search.press('Escape');
        assert.equal(await search.getAttribute('aria-expanded'),'false');
        assert(await search.evaluate(el=>el===document.activeElement));
        await search.click();
        assert.equal(await search.inputValue(),'');
        assert.equal(await options.count(),count);
        assert(await last.isChecked());
        await page.screenshot({path:path.join(fixtures,'picker-'+(id||'create')+'-'+width+'.png'),animations:'disabled'});
        await search.press('Escape');
        assert.deepEqual(await form.evaluate(el => new FormData(el).getAll('platform_ids')), [await last.inputValue()]);
        await pick(form.locator('[data-role-select]'),'site_manager');
        assert.deepEqual(await form.evaluate(el => new FormData(el).getAll('platform_ids')), []);
        await page.getByRole('dialog').getByRole('button',{name:'Cancel'}).click();
        await form.waitFor({state:'hidden',timeout:3000});
      }
    }
    if (view === "events") {
      assert.equal(await page.locator('a[href^="/settings/panel-logs/"]').count(),2);
      assert.equal(await page.locator('a[href^="/settings/panel-logs/nginx"]').count(),0);
    }
    if (view === "ports") {
      assert.equal(await page.locator('.port-info-check input[name=port]').getAttribute('min'),'1024');
      assert.equal(await page.locator('.port-info-summary-card').count(),5);
      await page.locator('#port-info-search').fill('go.test')
      assert.equal(await page.locator('.port-info-row:visible').count(),1)
      await page.locator('#port-info-search').fill('')
      assert.equal(await page.locator('.port-info-row:visible').count(),3)
      const disks = page.locator('.port-info-runtime-metrics div:last-child strong');
      assert.deepEqual(await disks.allTextContents(),Array(3).fill('Unavailable'));
      assert(await disks.evaluateAll(items => items.every(el => el.offsetHeight <= Math.ceil(parseFloat(getComputedStyle(el).lineHeight)))));
    }
    if (view === "firewall") {
      assert.equal(await page.locator('#panel-firewall').getByText(/Docker TCP relay reservations could not be loaded/).count(),1);
      await page.locator('#fw-search').fill('runtime staging')
      assert.equal(await page.locator('.fw-row:visible').count(),1)
      await page.locator('#fw-search').fill('')
      const draft = page.locator('form[id^="firewall-update-form"]');
      assert.equal(await draft.count(),1);
      assert.deepEqual(await draft.locator('[name=protocol] option').evaluateAll(opts=>opts.map(o=>o.value)),['tcp','udp']);
      assert.equal(await draft.locator('[name=status]').inputValue(),'notactive');
      const port = draft.locator('[name=port]');
      const fw = page.locator('#panel-firewall');
      assert(!await draft.isVisible());
      const row = fw.locator('.fw-row').filter({hasText:'Runtime staging'});
      assert(await row.getByText('192.0.2.1').isVisible());
      for (const action of ['Delete','Enable']) {
        await row.getByRole('button',{name:/Actions for/}).click();
        await page.getByRole('menuitem',{name:action,exact:true}).click();
        await page.locator('#confirm-modal-message').waitFor({state:'visible',timeout:3000});
        assert.match(await page.locator('#confirm-modal-message').textContent(), /18443/);
        if(action==='Delete') assert(await page.locator('#confirm-modal-submit').isDisabled());
        await page.locator('button[data-confirm-cancel]').click();
      }
      await row.getByRole('button',{name:'Edit'}).click();
      assert(await draft.isVisible());
      await port.fill('2024');
      assert.equal(await port.getAttribute('aria-invalid'),'true');
      await draft.getByRole('button',{name:'Save changes'}).click();
      assert.equal(await page.getByRole('alertdialog').count(),0);
      assert(await port.evaluate(el=>el===document.activeElement));
      await port.fill('18443');
      assert.equal(await port.getAttribute('aria-invalid'), null);
      assert.equal(await page.locator('#panel-firewall').getByText('Unverified · read-only',{exact:true}).count(),1);
      assert.equal(await page.locator('#panel-firewall').getByText('22/tcp',{exact:true}).count(),0);
      await draft.getByRole('button',{name:'Save changes'}).click();
      await page.locator('#confirm-modal-message').waitFor({timeout:3000});
      await page.locator('button[data-confirm-cancel]').click();
      await draft.getByRole('button',{name:'Cancel'}).click();
      assert(!await draft.isVisible());
      assert.equal(await fw.locator('.fw-row').filter({hasText:'Unverified'}).locator('button').count(),0);
    }
    if (view === "security") {
      const auth=page.getByRole('switch',{name:'Basic authentication'})
      const status=auth.locator('xpath=ancestor::label').locator('[data-switch-state]');
      assert.equal(await status.innerText(),'Disabled');
      await auth.click()
      assert.equal(await status.innerText(),'Enabled');
      assert(await page.locator('#panel-basic-auth-username').evaluate(el=>el.required))
      assert.equal(await page.locator('form[action="/settings/security"]').evaluate(el=>new FormData(el).get('panel_basic_auth_enabled')),'on')
      const basic = page.locator('#panel-basic-auth-username');
      await basic.fill('temporary');
      await basic.fill('');
      assert.equal(await basic.getAttribute('aria-invalid'),'true');
      await auth.click();
      assert.equal(await status.innerText(),'Disabled');
      assert(!await basic.evaluate(el=>el.required));
      assert.equal(await basic.getAttribute('aria-invalid'),null);
      const rate = page.locator('[name=panel_rate_limit_per_min]');
      for (const [value,expected] of [['','true'],['10001','true'],['300',null]]){
        await rate.fill(value);
        assert.equal(await rate.getAttribute('aria-invalid'),expected);
      }
      await basic.fill('bad:name');
      assert.equal(await basic.getAttribute('aria-invalid'),'true');
      await basic.fill('admin');
      assert.equal(await basic.getAttribute('aria-invalid'), null);
      await page.locator("#create-user-password + button").evaluate(button => button.click());
      assert.match(await page.inputValue("#create-user-password"), /^[A-Za-z0-9_-]{24}$/);
      assert.equal(await page.locator("[data-runtime-card]").count(), 0);
      current = "services";
      await Promise.all([
        page.waitForEvent("domcontentloaded", {timeout: 5000}),
        page.locator('.settings-tab[data-tab="services"]').click()
      ]);
      assert.equal(new URL(page.url()).searchParams.get("tab"), "services");
      await pane('Runtimes');
      await page.locator('[data-runtime-card="node"]').waitFor({state:"visible", timeout:5000});
      current = "firewall";
      await Promise.all([
        page.waitForEvent("domcontentloaded", {timeout: 5000}),
        page.locator('.settings-tab[data-tab="firewall"]').click()
      ]);
      assert.equal(new URL(page.url()).searchParams.get("tab"), "firewall");
      await page.locator('#panel-firewall').getByText(/Docker TCP relay reservations/).waitFor({state:'visible',timeout:5000});
    }
    if (view === "node" && tab === "security") {
      const auth=page.locator('form[action$="/security/basic-auth"]');
      const toggle=auth.getByRole('switch');
      await toggle.click();
      assert(!await auth.evaluate(f=>f.checkValidity()));
      await auth.locator('[name=username]').fill('viewer');
      await auth.locator('[name=password]').fill('é'.repeat(37));
      assert(!await auth.evaluate(f=>f.checkValidity()));
      await auth.locator('[name=password]').fill('é'.repeat(36));
      assert(await auth.evaluate(f=>f.checkValidity()));
      await auth.locator('[name=username]').fill('invalid name');
      assert(!await auth.evaluate(f=>f.checkValidity()));
      await auth.locator('[name=username]').fill('viewer');
      await auth.locator('[name=whitelisted_ips]').fill('192.0.2.3/24');
      assert(!await auth.evaluate(f=>f.checkValidity()));
      await auth.locator('[name=whitelisted_ips]').fill('192.0.2.0/24, 2001:db8::1');
      await auth.locator('[name=password]').fill('temporary-password');
      assert(await auth.evaluate(f=>f.checkValidity()));
      await toggle.click();
      assert(await auth.locator('[type=submit]').isHidden());
      assert(!await auth.evaluate(f=>new FormData(f).has('password')));
      assert.equal(await auth.locator('[name=username]').inputValue(),'');
      const form = page.locator("#site-ip-access");
      const mode = form.locator("select"), entries = form.locator("textarea");
      const add = form.locator("#site-ip-add");
      assert.equal(await mode.inputValue(), "block");
      assert.equal(await entries.inputValue(), "192.0.2.6");
      assert(await add.isHidden());
      await pick(mode,"allow");
      assert.equal(await entries.inputValue(), "");
      assert.equal(await form.evaluate(f => f.checkValidity()), false);
      assert(await add.evaluate(el => el.scrollHeight <= el.offsetHeight));
      for(const value of ['invalid','0.0.0.0/0','192.0.2.1\n192.0.2.1','::1/129','192.0.2.1/24','192.0.2.1\n192.0.2.1/32','::ffff:192.0.2.1','2001:db8::1/64','2001:db8::1\n2001:db8:0::1/128']){
        await entries.fill(value);
        assert(!await entries.evaluate(el=>el.checkValidity()));
      }
      await entries.fill("2001:db8:9::/48");
      await add.click();
      await add.click();
      const addresses = "2001:db8:9::/48\n" + await add.getAttribute("data-ip");
      assert.equal(await entries.inputValue(), addresses);
      assert.equal(await form.evaluate(f => f.checkValidity()), true);
      await form.screenshot({path:path.join(fixtures,"ip-access"+width+".png"),animations:"disabled"});
      await pick(mode,"block");
      assert.equal(await entries.inputValue(), "192.0.2.6");
      await pick(mode,"public");
      await form.locator('[type=submit]').click();
      await page.getByRole('alertdialog').getByText(/Remove all IP restrictions/).waitFor({timeout:3000});
      await page.keyboard.press('Escape');
      assert(await entries.isHidden());
      assert.equal(await form.evaluate(f => new FormData(f).has("addresses")), false);
      await pick(mode,"allow");
      assert.equal(await entries.inputValue(), addresses);
      assert.equal(await page.evaluate(() => document.body.scrollWidth), width);
    }
    if (view === "site" && tab === "security") {
      assert(await page.locator('#site-ip-access button[type=submit]').isDisabled());
      for(const name of ['Basic Authentication','Cloudflare real IP']){
        assert(await page.getByRole('switch',{name}).isDisabled());
      }
      await page.locator('summary').filter({hasText:'Maintenance Access'}).click();
      const message = page.getByLabel("Public maintenance message");
      assert.equal(await message.evaluate(el => new FormData(el.form).has("enabled")), false);
      await message.fill("Back at 9 <UTC> & $host");
      assert.equal(await message.getAttribute("maxlength"), "200");
      assert.equal(await message.getAttribute("name"), "maintenance_message");
      assert.equal(await message.inputValue(), "Back at 9 <UTC> & $host");
    }
    if (tab === 'varnish') {
      const form = page.locator('#varnish-policy');
      const toggle = form.locator('[name=enabled]');
      const enabled = view === 'site';
      const save = form.locator('button[type=submit]');
      assert.equal(await toggle.isChecked(),enabled);
      assert.equal(await form.locator('[name=cache_lifetime]').isEnabled(),enabled);
      assert.equal(await save.isEnabled(),enabled);
      if (enabled) {
        const lifetime=form.locator('[name=cache_lifetime]');
        await lifetime.fill('1e3');
        assert(!await form.evaluate(el=>el.checkValidity()));
        await pick(form.locator('select'),'21600');
        assert.equal(await lifetime.inputValue(),'21600');
        assert(await lifetime.evaluate(el=>el.checkValidity()));
        await lifetime.fill('120');
        assert.equal(await form.locator('select').inputValue(),'');
        assert.match(await form.innerText(),/Unsaved changes/);
        await form.locator('[name=excludes]').fill('/admin/.*');
        assert(!await form.evaluate(el=>el.checkValidity()));
        await form.locator('[name=excludes]').fill('/admin/');
        assert(await form.evaluate(el=>el.checkValidity()));
        await page.fill('[name=purge_path]','/news?invalid');
        assert(!await page.locator('[name=purge_path]').evaluate(el=>el.checkValidity()));
        await page.fill('[name=purge_path]','/news');
        await page.getByRole('button',{name:'Purge path'}).click();
        assert.match(await page.innerText('#confirm-modal-message'),/news.*query variants/);
        assert.match(await page.innerText('#confirm-modal-message'),/Unsaved policy changes/);
        await page.keyboard.press('Escape');
        await page.getByRole('button',{name:'Purge entire site'}).click();
        assert.match(await page.innerText('#confirm-modal-message'),/studio.test.*aliases/);
        assert.match(await page.innerText('#confirm-modal-message'),/Unsaved policy changes/);
        await page.keyboard.press('Escape');
        await lifetime.fill('');
        assert.equal(await form.evaluate(el => el.checkValidity()), false);
      }
      await form.getByRole('switch').click({timeout:4000});
      assert(await form.evaluate(el => el.checkValidity()));
      assert.equal(await form.locator('[name=excludes]').isEnabled(),!enabled);
      assert.equal(await form.locator('[data-cache-draft]').innerText(),enabled?'Will disable on save':'Will enable on save');
      assert.equal(await form.locator('[role=combobox]').isEnabled(),!enabled);
      assert.equal(await form.locator('.cache-status dd').first().innerText(),enabled?'Enabled':'Off');
      assert.equal(await form.evaluate(el => new FormData(el).has('cache_lifetime')), !enabled);
      assert(await save.isEnabled());
      assert.equal(await save.innerText(),enabled ? 'Disable policy' : 'Save');
      await form.getByRole('switch').click({timeout:4000});
      assert.equal(await save.isEnabled(),enabled);
      if (enabled) await form.locator('[name=cache_lifetime]').fill('604800');
    }
    if (view === 'phpcustom' && tab === 'runtime') {
      const settings = page.locator('form[action$="/php-settings"]');
      const version = settings.locator('[name=php_version]');
      assert.equal(await version.inputValue(),'');
      assert.match(await version.locator('option:checked').innerText(),/7.3 unavailable/);
      assert.equal(await settings.evaluate(form => form.checkValidity()),false);
      await triggerFor(version).evaluate(el => el.scrollIntoView({block:'center'}));
      await page.screenshot({path:path.join(fixtures,'savedphp'+width+'.png'),animations:'disabled'});
      await pick(version,'8.5');
      assert(await settings.evaluate(form => form.checkValidity()));
      const values = await settings.evaluate(form => Object.fromEntries(new FormData(form)));
      for (const [key,val] of Object.entries({php_version:'8.5',memory_limit:'384M',max_execution_time:'90',
        max_input_time:'75',max_input_vars:'2500',post_max_size:'96M',upload_max_filesize:'80M'})) {
        assert.equal(values[key],val);
      }
    }
    if (view === "php") {
      const settings = page.locator('form[action$="/php-settings"]');
      for (const [field,value] of Object.entries({memory_limit:"256M",post_max_size:"64M",upload_max_filesize:"64M"})) {
        assert.equal(await settings.locator('[name="'+field+'"]').inputValue(),value);
      }
      await section('settings','General');
      const folder=page.locator('#pg-subfolder'),save=page.locator('#pg-directory [type=submit]');
      assert(await save.isDisabled());
      for(const invalid of ['/public','public/','foo//bar','hidden/.env','../foo','a b','<span>']){
        await folder.fill(invalid);
        assert(await save.isDisabled());
        assert.equal(await folder.evaluate(el=>el.checkValidity()),false);
      }
      await folder.fill('build/public');
      assert(await save.isEnabled());
      assert.match(await page.innerText('#pg-preview'),/php.test\/htdocs\/build\/public$/);
      const pathData=await folder.evaluate(el=>Object.fromEntries(new FormData(el.form)));
      assert(pathData._csrf && pathData.root_path.endsWith('/htdocs') && pathData.type==='php' && pathData.root_subpath==='build/public');
      await page.click('#pg-directory [type=reset]');
      assert(await save.isDisabled());
      assert.equal(await folder.inputValue(),'');
      await page.locator('.pm-general a[href="#file-manager"]').click();
      await page.locator('#panel-file-manager.manage-panel-active').waitFor();
      await page.goBack();
      await page.click('[data-pg-open]');
      const password=page.locator('#siteuser-pw'),account=page.getByRole('dialog',{name:'Reset SSH password'});
      assert(await account.isVisible());
      assert.equal(await password.getAttribute('type'),'password');
      for(const invalid of ['too short','invalid:password','é'.repeat(129),' '.repeat(14)]){
        await password.fill(invalid);
        assert(!await password.evaluate(el=>el.checkValidity()));
      }
      await account.locator('[data-generate]').click();
      assert.match(await password.inputValue(),/^[A-Za-z0-9_-]{24}$/);
      await account.locator('[data-reveal]').click();
      assert.equal(await password.getAttribute('type'),'text');
      await account.locator('[type=submit]').click();
      const confirm=page.getByRole('alertdialog');
      assert.match(await confirm.innerText({timeout:3000}),/phpowner.*TCP forwarding/);
      await confirm.locator('[data-confirm-cancel]').click();
      assert(await account.isVisible());
      assert.equal(await password.getAttribute('type'),'password');
      assert.equal((await password.inputValue()).length,24);
      await page.keyboard.press('Escape');
      await account.waitFor({state:'hidden',timeout:3000});
      await page.click('[data-pg-open]');
      assert.equal(await password.inputValue(),'');
      assert.equal(await password.getAttribute('type'),'password');
      assert(await password.evaluate(el=>el.checkValidity() && !!new FormData(el.form).get('_csrf')));
      await password.fill('test-password-123');
      await password.press('Enter');
      await confirm.waitFor({timeout:3000});
      await page.goBack();
      await page.locator('#section-runtime:focus').waitFor({timeout:3000});
      assert(await account.isHidden() && await confirm.isHidden());
      await page.goForward();
      await page.click('[data-pg-open]');
      assert.equal(await password.inputValue(),'');
      await account.locator('[data-close-dialog]').click();
      const remove = page.getByRole('button',{name:"Delete Platform",exact:true});
      assert(await remove.isEnabled());
      assert.equal(await page.locator('.pg-blockers').count(),0);
      await remove.click();
      await page.locator('#confirm-modal-message').waitFor({state:'visible', timeout:3000});
      assert.match(await page.innerText('#confirm-modal-message'), /permanently removes site files.*primary account.*No automatic archive/);
      assert(await page.isDisabled('#confirm-modal-submit'));
      await page.fill('#confirm-modal-input','delete');
      assert(await page.isDisabled('#confirm-modal-submit'));
      const domain=await page.getAttribute('.pg-delete','data-confirm-input-match');
      assert(domain && domain.includes('.'));
      assert.equal(await page.inputValue('.pg-delete [name=backups]'),'keep');
      await page.fill('#confirm-modal-input',domain);
      assert(await page.isEnabled('#confirm-modal-submit'));
      await page.screenshot({path:path.join(fixtures,'retire'+width+'.png'),animations:'disabled'});
      await page.locator('button[data-confirm-cancel]:visible').first().click();
    }
    if (view === "operations") {
      await page.locator('.ops-health-panel').scrollIntoViewIfNeeded();
      await page.screenshot({path:path.join(fixtures,'health'+width+'.png'),animations:'disabled'});
      await page.getByRole('button',{name:/Recent history · 1 check/}).click();
      await page.locator('.op-history').getByText('HTTP check unavailable').waitFor();
      for (const name of ['Service','HTTP','SSL','Disk']) {
        assert.equal(await page.locator('.ops-health-metric').filter({hasText:name}).locator('strong').innerText(),'Unknown');
      }
      await pane('Backups');
      const progress = page.locator('#backup-progress');
      const backup = page.locator('form[action$="/backup"]');
      await pick(backup.locator('select'),'files');
      await backup.getByRole('button',{name:'Create backup'}).click();
      await progress.filter({hasText:'Backup completed'}).waitFor({timeout:3500});
      const restore = page.getByRole('button',{name:'Restore backup #1'});
      const dialog=page.getByRole('dialog');
      const go=dialog.locator('button[type=submit]');
      const ack=dialog.locator('[name=confirm_data]');
      const choice=name=>dialog.getByRole('radio',{name,exact:true});
      assert.equal(await page.locator('[data-restore]').count(),2);
      assert.match(await page.locator('.platform-backups').innerText(),/3.0 MiB/);
      assert.match(await page.locator('.platform-backups').innerText(),/Safety backup/);
      await page.locator('[data-restore="2"]').click();
      assert.equal(await dialog.getByRole('radio').count(),0);
      assert(await ack.isDisabled());
      assert.deepEqual(await go.evaluate(b=>new FormData(b.form).getAll('scope')),['files']);
      await dialog.getByText('Cancel').click();
      await restore.click();
      assert(await choice('Files only').isChecked());
      assert(await ack.isDisabled());
      await go.click();
      await page.locator('button[data-confirm-cancel]:visible').first().click();
      assert.deepEqual(backupPosts,[['files',null,null]]);
      await go.click();
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Restore failed during safety backup'}).waitFor({timeout:3500});
      await page.screenshot({path:path.join(fixtures,'restore'+width+'.png'),animations:'disabled'});
      await restore.click();
      await choice('Data only').click();
      await ack.check();
      await choice('Files and data').click();
      assert(!await ack.isChecked());
      assert(!await go.evaluate(button=>button.form.checkValidity()));
      await ack.check();
      await go.click();
      assert.match(await page.innerText('#confirm-modal-message'),/files and data.*#1.*htdocs.*Redis/);
      await page.screenshot({path:path.join(fixtures,'full'+width+'.png'),animations:'disabled'});
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Restore completed'}).waitFor({timeout:3500});
      await restore.click();
      assert(await choice('Files only').isChecked());
      await choice('Data only').click();
      assert(!await ack.isChecked());
      await ack.check();
      await go.click();
      assert.match(await page.innerText('#confirm-modal-message'),/Files stay unchanged/);
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Keep writes paused'}).waitFor({timeout:3500});
      assert.match(await progress.innerText(), /incomplete.*#73/);
      await page.screenshot({path:path.join(fixtures,'rollback'+width+'.png'),animations:'disabled'});
      assert.deepEqual(backupPosts,[['files',null,null],['files',null,'1'],['full','replace','1'],['data','replace','1']]);
      await pane('Repair');
      const repair=page.locator('[data-section=repair]');
      assert.doesNotMatch(await repair.innerText(),/PHP-FPM|systemd/);
      await repair.getByRole('button',{name:'Repair platform'}).click();
      assert.match(await page.innerText('#confirm-modal-message'),/studio.test/);
      await page.getByRole('alertdialog').getByText('Cancel').click();
      await repair.getByText('View health').click();
      await page.locator('.ops-health-panel').waitFor();
      const edited = await page.evaluate(async () => {
        await new Promise((resolve, reject) =>
          window.require(["vs/editor/editor.main"], resolve, reject));
        const root = document.createElement("div");
        root.style.cssText = "width: 300px; height: 180px";
        document.body.appendChild(root);
        const editor = monaco.editor.create(root, {language: "php", value: "<?php "});
        try {
          // Exercise a lazily loaded language module and the text model offline.
          await new Promise((resolve, reject) =>
            window.require(["vs/basic-languages/php/php"], resolve, reject));
          editor.setPosition({lineNumber: 1, column: 7});
          editor.trigger("keyboard", "type", {text: "echo 42;"});
          return editor.getValue();
        } finally {
          editor.dispose();
          root.remove();
        }
      });
      assert.equal(edited, "<?php echo 42;");
    }
    assert.deepEqual(failures, []);
    console.log("PASS offline", view, width);
  }
  await page.close();
}

(async () => {
  const browser = await chromium.launch({channel: "chrome", headless: true});
  try {
    for (const width of [390, 1280]) await check(browser, width);
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
