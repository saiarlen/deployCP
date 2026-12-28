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
  ["docker","docker","Containers"],
  ["postgresdb","","Connection"],
  ["redisdb","","Connection"],
  ["create", "", "Deploy New Platform"],
  ["services", "services", "Managed System Services"],
  ["general", "general", "Panel Identity"],
  ["users", "users", "Manage Users"],
  ["events", "events", "Panel Access Logs"],
  ["ports", "ports", "Runtime Usage"],
  ["security", "security", "Database tools"],
  ["firewall", "firewall", "Sync SSH ports"],
  ["enroll", "", "Two-factor authentication required"],
  ["profile", "", "Active sessions"],
  ["access", "settings", "Primary Access"],
  ["site", "ssl", "Domain aliases"],
  ["site", "security", "Maintenance Access"],
  ["site", "varnish", "Purge Cache"],
  ["site", "vhost", "Nginx Vhost Configuration"],
  ["site", "databases", "Redis"],
  ["site", "ssh", "FTP Users"],
  ["site", "file-manager", "#fm-btn-upload"],
  ["site", "cron-jobs", "Scheduled Jobs"],
  ["site", "logs", "#log-viewer"],
  ["node", "settings", "Tuning"],
  ["node", "security", "IP Access Control"],
  ["node", "operations", "Git Deploy"],
  ["go", "operations", "Git Deploy"],
  ["php", "settings", "PHP Runtime"],
  ["phpcustom", "settings", "PHP Runtime"],
  ["phpcustom", "varnish", "Purge Cache"],
  ["python", "settings", "Python environment"],
  ["pending", "settings", "Runtime Setup"],
  ["operations", "operations", "Backups"],
];

async function check(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 860}, offline: true});
  const failures = [];
  page.on("pageerror", error => failures.push(error.message));
  let fileRequests = [], certificatePosts = 0;
  let relays=[], relayRevision=0, checkingPort=false;
  let freshProject=false, sources=['apps/shop/compose.yaml','apps/shop/Dockerfile','tools/Dockerfile'];
  let rejectComposeName=true;
  const backupPosts = [], sqlPosts = [], edits = [];
  const quoted = 'draft "A" <b>v1.txt';
  let testFolders = false, slowFolder;
  const replacements = [];
  let current, attempts = 0, logLists = 0, interrupted=false, validated=false, bulkActions=0, installs=0, engineReady=false, settingsReady=false;
  const accessLine = '  127.0.0.1 "GET /path?a=1&b=2 HTTP/1.1" 200 54 <em>literal</em>  ';
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== "http://deploycp.invalid") {
      failures.push("Unexpected remote origin " + url.origin);
      return route.abort();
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
              await new Promise(resolve=>setTimeout(resolve,350));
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
        assert.equal(form.get('action'),'validate');
        if(freshProject){
          assert.deepEqual(form.getAll('Directory'),['deep/project']);
          assert.equal(form.get('File'),'Dockerfile');
          return route.fulfill({json:{ok:true}});
        }
        assert.equal(form.get('Vars'),'DB_PASSWORD=ui-test');
        assert.equal(form.get('Env'),'worker.LOG=warn');
        assert.equal(form.get('Directory'),'apps/shop');
        assert.equal(form.get('File'),'');
        assert.equal(form.get('Port'),'0');
        assert.equal(form.get('Primary'),'');
        if(rejectComposeName){
          rejectComposeName=false;
          return route.fulfill({status:422,json:{error:'Remove the top-level name: field from the Compose file and validate again. DeployCP assigns the project name.'}});
        }
        validated=true;
        return route.fulfill({json:{ok:true}});
      }
      if(url.searchParams.get('view')==='relays')return route.fulfill({json:relays});
      if(url.searchParams.get('view')==='sources')return route.fulfill({json:{Sources:sources}});
      if(freshProject)return route.fulfill({json:{Status:'Awaiting deployment'}});
      if(url.searchParams.get('view')==='history')return route.fulfill({json:[{At:new Date(),CPU:4,Memory:120,Available:true}]});
      if(url.searchParams.get('view')==='logs')return route.fulfill({json:{Logs:'<em>literal</em>'}});
      if(interrupted)return route.fulfill({json:{Status:'Interrupted',Restoring:'1827791095100',RestoreSafety:'1827791095200',Backups:['1827791095200','1827791095100','1827791094900'],History:['1827791095001']}});
      return route.fulfill({json:{Pending:validated?'1827791095100':'',PendingKeys:['worker.LOG','DB_PASSWORD'],Services:['web','worker'],Source:'apps/shop/compose.yaml · web',Active:'1827791095001',Status:'Healthy',Primary:'web',Port:32100,Target:8080,Options:{Port:8080,File:'compose.yaml',Primary:'web'},History:['1827791095001','1827791094001'],Rows:['web','worker'].map(Name=>({Name,TCPPorts:Name==='worker'?[5432]:[8080],Engine:Name==='worker'?'postgres':'',State:'running',Health:'healthy',Restarts:0,Required:true,Image:'studio:stable',CPU:'4%',Memory:'120 MiB / 512 MiB',Network:'1 MB / 2 MB',IO:'8 MB / 4 MB',Pids:8}))}});
    }
    if (url.pathname==='/settings/jobs' && current==='services' && installs===3) {
      settingsReady=true;
      return route.fulfill({json:[{id:81,state:'complete'}]});
    }
    if (url.pathname==='/settings/jobs' && current==='create') {
      engineReady=installs===2;
      return route.fulfill({json:[{id:81,state:engineReady?'complete':'failed',detail:'Check package sources.'}]});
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
      fileRequests.push(cmd);
      if (cmd === 'rename' || cmd === 'mkfile') return route.fulfill({json:{error:'That name is already in use. Choose another name.'}});
      if (cmd === 'rm') return route.fulfill({json:{removed:[],error:'Deletion stopped. Check the remaining items and folder permissions.'}});
      if (cmd === 'chmod') return route.fulfill({json:{changed:[]}});
      if (cmd === 'open' && testFolders) {
        const folder = body.get('target');
        if (folder === 'slow') { slowFolder = route; return; }
        if (folder === 'fast') return route.fulfill({json:{cwd:{hash:'fast'},options:{path:'/fast'},
          files:[{name:quoted,hash:'quoted',mime:'text/plain'}]}});
        return route.fulfill({json:{cwd:{hash:'l1_Lw'},options:{path:'/'},
          files:['fast','slow'].map(name=>({name,hash:name,mime:'directory'}))}});
      }
      if (cmd === 'get') return route.fulfill({json:{content:'\ufefforiginal', revision:'r1'}});
      if (cmd === 'put') {
        assert.equal(body.get('revision'),edits.length < 2 ? 'r1' : 'r2');
        edits.push(body.get('content'));
        return route.fulfill({json:edits.length === 1 ? {error:'File changed on disk. Copy your edits and reopen the file to compare.'} :
          {revision:'r2',changed:[{name:'draft.txt'}]}});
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
      return route.fulfill({json:{content:url.searchParams.get('lines') === '100' ? accessLine : 'fixture <em>literal</em> log'}});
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
  for (const [view, tab, label] of cases) {
    current = view;
    fileRequests = [];
    await page.goto("http://deploycp.invalid/" + view + "?tab=" + tab);
    if (tab) {
      const active = page.locator(".manage-tab-active, .settings-tab-active").first();
      assert.equal(await active.getAttribute("data-tab"), tab);
    }
    console.log("Checking",view,tab,width);
    const heading = label.startsWith("#") ? page.locator(label) : page.getByText(label, {exact: true}).first();
    await heading.waitFor({state: "visible", timeout: 5000});
    await heading.evaluate(el => el.scrollIntoView({block:"center"}));
    if(view==='postgresdb'||view==='redisdb'){
      const f=page.locator('#dc-database');
      await f.locator('[name=user]').fill('app');
      await f.locator('[name=password]').fill('ui-test');
      if(view==='postgresdb'){
        await f.locator('[name=database]').fill('shop');
        await f.locator('[value=tables]').click();
        await f.getByText('orders',{exact:true}).click();
        await f.locator('pre').getByText('preview <em>literal</em>').waitFor({timeout:4000});
        await f.locator('summary').first().click();
        await f.locator('textarea').fill('SELECT 1;');
        page.once('dialog',d=>d.accept());
        await f.locator('[value=query]').click();
        await f.locator('pre').getByText('query <em>literal</em>').waitFor({timeout:4000});
        await f.locator('summary').first().click();
        await f.locator('summary').last().click();
        await f.locator('[type=file]').setInputFiles({name:'input.sql',mimeType:'text/plain',buffer:Buffer.from('SELECT 1;')});
        page.once('dialog',d=>d.accept('IMPORT'));
        await f.locator('[value=import]').click();
        await f.locator('pre').getByText('import <em>literal</em>').waitFor({timeout:4000});
        await f.locator('summary').last().click();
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
      const box=page.locator('[data-relays]');
      await box.locator('summary').click({timeout:4000});
      await box.locator('tr').filter({hasText:'worker'}).getByText('Add relay').click();
      assert.equal(await box.getByLabel('Container port').inputValue(),'5432');
      const external=box.getByLabel('Server port');
      const mode=box.locator('select[name=local]');
      assert.equal(await mode.inputValue(),'on');
      assert(await box.locator('textarea').isDisabled());
      await box.screenshot({path:path.join(fixtures,'local-relay'+width+'.png'),animations:'disabled'});
      await external.fill('13306');
      await box.getByText('Enable relay',{exact:true}).click();
      await box.getByText('127.0.0.1:13306 → worker:5432').waitFor({timeout:4000});
      await box.getByText('Edit',{exact:true}).click();
      assert(await mode.isDisabled());
      await box.getByText('Save changes',{exact:true}).click();
      await box.getByText(/Destination unchanged/).waitFor({timeout:4000});
      assert.equal(relayRevision,1);
      page.once('dialog',d=>d.accept());
      await box.getByText('Remove',{exact:true}).click();
      await box.getByText('Port 13306 · Relay removed',{exact:true}).waitFor({timeout:4000});
      await box.locator('tr').filter({hasText:'worker'}).getByText('Add relay').click();
      await mode.selectOption('off');
      await external.fill('32100');
      await box.getByText(/Port 32100 belongs/).waitFor({timeout:4000});
      await external.fill('13306');
      await box.getByText(/Port 13306 is available/).waitFor({timeout:4000});
      await box.locator('textarea').fill('203.0.113.10, 192.168.1.0/24');
      await box.screenshot({path:path.join(fixtures,'relay-form'+width+'.png'),animations:'disabled'});
      await external.fill('13306');
      await box.getByText('Checking port…').waitFor({timeout:4000});
      await box.getByText('Enable relay',{exact:true}).click();
      await box.getByText(/13306 → worker:5432/).waitFor({timeout:4000});
      await box.screenshot({path:path.join(fixtures,'relay'+width+'.png'),animations:'disabled'});
      await box.getByText('Edit',{exact:true}).click();
      assert(await external.evaluate(x=>x.readOnly));
      await box.locator('textarea').fill('203.0.113.22');
      page.once('dialog',d=>d.accept());
      await box.getByText('Save changes',{exact:true}).click();
      await box.getByText('Allowed from 203.0.113.22').waitFor({timeout:4000});
      for(const action of ['Disable','Enable','Remove']){
        if(action!=='Enable')page.once('dialog',d=>d.accept());
        await box.getByRole('button',{name:action,exact:true}).click({timeout:4000});
        await box.getByText(action==='Disable'?'Disabled':action==='Enable'?'Active':'Port 13306 · Relay removed',{exact:true}).waitFor({timeout:4000});
      }
      await box.locator('summary').click();
      await page.locator('[data-logbox] summary').click();
      await page.locator('[data-output]').getByText('<em>literal</em>').waitFor({timeout:4000});
      assert.equal(await page.locator('[data-output] em').count(),0);
      await page.locator('[data-logbox] summary').click();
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
      await folder.selectOption('apps/shop');
      assert.equal(await port.inputValue(),'0');
      assert.equal(await primary.inputValue(),'');
      await folder.selectOption('');
      assert.equal(await port.inputValue(),'8080');
      assert.equal(await primary.inputValue(),'web');
      await folder.selectOption('apps/shop');
      assert.equal(await source.inputValue(),'compose.yaml');
      await folder.selectOption('tools');
      assert.equal(await source.inputValue(),'');
      assert.match(await page.locator('#dc-detected').innerText(),/Found Dockerfile/);
      await source.selectOption('image');
      assert(await folder.isHidden());
      assert(await composeHelp.isHidden());
      assert(await page.getByLabel('Public image').isVisible());
      await source.selectOption('');
      await folder.selectOption('*');
      const manual=page.getByLabel('Path inside htdocs');
      await manual.fill('deep/project');
      await folder.selectOption('apps/shop');
      assert(await manual.isDisabled());
      await page.locator('#dc-detected').getByText(/Using compose.yaml/).waitFor({timeout:4000});
      await page.locator('[data-config]').screenshot({path:path.join(fixtures,'folders'+width+'.png'),animations:'disabled'});
      assert.match(await page.getByText('Manage database').getAttribute('href'),/\/docker\/postgres\/worker\/1827791095001$/);
      await page.locator('[data-plan] summary').first().click();
      await page.locator('[data-plan] [name=Vars]').fill('DB_PASSWORD=ui-test');
      await page.locator('[data-plan] [name=Env]').fill('worker.LOG=warn');
      await page.getByText('Validate snapshot',{exact:true}).click();
      const validation=page.locator('[data-validation][data-error]');
      await validation.getByText(/Remove the top-level name:/).waitFor({timeout:4000});
      assert.equal(await page.locator('[data-plan] [name=Vars]').inputValue(),'DB_PASSWORD=ui-test');
      await page.locator('[data-config]').screenshot({path:path.join(fixtures,'validation'+width+'.png'),animations:'disabled'});
      await page.getByText('Validate snapshot',{exact:true}).click();
      await page.getByText('Completed · validate',{exact:true}).waitFor({timeout:4000});
      assert.equal(await page.locator('[data-validation]').textContent(),'');
      assert.equal(await page.locator('[data-plan] [name=Vars]').inputValue(),'');
      assert.equal(await page.locator('[data-plan] [name=Env]').inputValue(),'');
      const deploy=page.locator('[data-action=deploy]');
      await deploy.waitFor({state:'visible',timeout:4000});
      assert.match(await page.locator('[data-review]').innerText(),/worker.LOG, DB_PASSWORD/);
      assert((await page.locator('[data-review]').innerText()).includes('apps/shop/compose.yaml'));
      assert(!((await page.locator('[data-review]').innerText()).includes('ui-test')));
      assert.equal(await deploy.getAttribute('data-revision'),'1827791095100');
      await page.locator('[data-config] > summary').click();
      await folder.selectOption('tools');
      assert(await deploy.isHidden());
      await port.fill('8081');
      await folder.selectOption('');
      assert.equal(await port.inputValue(),'8081');
      assert(await deploy.isHidden());
      await page.locator('[data-config] > summary').click();
      interrupted=true;
      await page.locator('[data-refresh]').click();
      await page.locator('[data-release]').getByText(/safety backup 1827791095200/).waitFor({timeout:4000});
      const recovery=page.getByText('Backups and recovery',{exact:true});
      await recovery.click();
      assert.equal(await page.locator('[data-action=restore]').count(),2);
      assert.equal(await page.locator('[data-action=rollback]').count(),0);
      assert.equal(await page.locator('[data-action=forget]:visible').count(),0);
      assert(await page.locator('[data-action=resume]').isHidden());
      await recovery.click();
      interrupted=false;
      await page.locator('[data-refresh]').click();
      await page.locator('[data-rows] strong').first().waitFor({timeout:4000});
      freshProject=true;
      sources=['project/inner/Dockerfile'];
      await page.reload();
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
      await folder.selectOption('');
      assert.equal(await folder.evaluate(el=>el.checkValidity()),true);
      assert.match(await page.locator('#dc-detected').innerText(),/Found Dockerfile/);
      await folder.selectOption('other');
      assert.equal(await folder.evaluate(el=>el.checkValidity()),true);
      sources.push('new/Dockerfile','other/docker-compose.yml');
      await page.getByText('Rescan folders',{exact:true}).click();
      await folder.locator('option[value="new"]').waitFor({state:'attached',timeout:4000});
      assert.equal(await folder.inputValue(),'other');
      assert.match(await page.locator('#dc-detected').innerText(),/Choose a file under Source/);
      await folder.selectOption('*');
      await manual.fill('deep/project');
      await source.selectOption('Dockerfile');
      assert(await composeHelp.isHidden());
      await page.getByText('Validate snapshot',{exact:true}).click();
      await page.getByText('Completed · validate',{exact:true}).waitFor({timeout:4000});
      freshProject=false;
      await heading.evaluate(el => el.scrollIntoView({block:'start'}));
    }
    if (view === "site" && tab !== "file-manager") assert.deepEqual(fileRequests,[]);
    if (tab === "file-manager") {
      await page.waitForFunction(() => document.querySelector("#fm-btn-upload") !== null);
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
        const prompt = page.waitForEvent('dialog',{timeout:4000});
        const start = page.click('#fm-upload-start');
        const dialog = await prompt;
        assert.match(dialog.message(),/Replace .*draft.txt/);
        if (accept) await dialog.accept(); else await dialog.dismiss();
        await start;
        await page.locator('#fm-upload-start').waitFor({state:'hidden',timeout:4000});
      }
      assert.deepEqual(replacements,[[0,false],[0,false],[0,true],[786432,true]]);
      await page.click('.fm-action-edit',{timeout:4500});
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
      let prompted = false;
      page.once('dialog', async dialog => { prompted = true; await dialog.dismiss(); });
      await page.keyboard.press('Escape');
      assert(prompted && await status.isVisible());
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Editor limit'}).waitFor({timeout:3000});
      await page.evaluate(() => monaco.editor.getEditors()[0].trigger('keyboard','type',{text:'!'}));
      await page.click('#fm-editor-save');
      await status.filter({hasText:'Editor limit'}).waitFor({timeout:3000});
      assert.deepEqual(edits,['\ufeffchanged','\ufeffchanged','\ufeff!changed']);
      await page.click('#fm-editor-close');
      assert(await status.isHidden());
      await page.locator('.notice.success').last().waitFor({state:'hidden',timeout:5000});
      const input = page.locator('.fm-rename-input');
      const startRename = async () => {
        await page.click('.fm-action-rename');
        await input.fill('taken.txt');
      };
      await startRename();
      await input.press('Escape');
      assert(!fileRequests.includes('rename'));
      await startRename();
      await input.press('Enter');
      await page.locator('.fm-file-name').click();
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
      await page.click('#fm-btn-newfile');
      await page.fill('#fm-create-name','draft.txt');
      await page.click('#fm-modal-confirm');
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert(fileRequests.includes('mkfile'));
      assert.equal(await page.inputValue('#fm-create-name'),'draft.txt');
      assert(await page.locator('#fm-create-name').isVisible());
      await page.click('#fm-modal-cancel');
      const opens = fileRequests.filter(cmd => cmd === 'open').length;
      await page.click('.fm-action-delete');
      await page.click('#fm-modal-confirm');
      await page.locator('.notice-message').filter({hasText:'Deletion stopped'}).waitFor({timeout:3000});
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(fileRequests.filter(cmd => cmd === 'open').length,opens+1);
      assert.equal(await page.innerText('.fm-file-name span'),'draft.txt');
      assert.equal(await page.locator('.notice-message').filter({hasText:'Item deleted'}).count(),0);

      // Deliberately return the earlier folder after the new one.
      testFolders = true;
      await page.click('#fm-btn-refresh');
      const row = name => page.locator('.fm-file-row').filter({hasText:name});
      const request = page.waitForRequest(req => req.postData()?.includes('target=slow'));
      await row('slow').dblclick();
      await request;
      assert(await page.locator('#fm-btn-upload').isDisabled());
      await row('fast').dblclick();
      await row(quoted).waitFor({timeout:3000});
      await slowFolder.fulfill({json:{cwd:{hash:'slow'},options:{path:'/slow'},files:[]}});
      await page.waitForFunction(() => !document.querySelector('#fm[aria-busy=true]'), null, {timeout:3000});
      assert.equal(await page.innerText('.fm-file-name span'),quoted);
      // A failed replacement must stop the busy state and ask again on retry.
      await queue(800000);
      for (const retry of [false,true]) {
        const prompt = page.waitForEvent('dialog',{timeout:4000});
        const start = page.click('#fm-upload-start');
        const dialog = await prompt;
        assert.match(dialog.message(),/\/fast\/draft\.txt/);
        if (retry) await dialog.dismiss(); else await dialog.accept();
        await start;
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
      await page.click('#fm-modal-confirm');
      await page.locator('.notice-message').filter({hasText:'Could not verify'}).waitFor({timeout:3000});
      assert(await page.locator('#fm-perm-mode').isVisible());
      await page.click('#fm-modal-cancel');
    }
    if (tab === "ssl") {
      await page.locator('form[action$="/self-signed"] button').click();
      await page.locator('#confirm-modal-message').waitFor({state:'visible', timeout:3000});
      assert.match(await page.innerText('#confirm-modal-message'),/replace any active certificate/);
      await page.locator('button[data-confirm-cancel]:visible').first().click();
      assert.equal(certificatePosts,0);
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
      assert.equal(await page.locator(".pw-stack-icon svg").count(), 7);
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
        await setup.locator('output').getByText(expected).waitFor({timeout:7000});
        assert(await page.locator('.pw-submit-btn').isEnabled());
      }
      assert.equal(installs,2);
      assert(await install.isHidden());
      await page.getByRole("button", {name:"Reset Flow"}).click();
      await page.locator('.sa-tile[data-kind="static"]').click();
      await page.fill("#sa-domain", "old.test");
      await page.fill("#sa-root-path", "/old/htdocs");
      await page.click(".pw-pass-generate");
      assert.match(await page.inputValue("#sa-pass"), /^[A-Za-z0-9_-]{24}$/);
      await page.getByRole("button", {name: "Reset Flow"}).click();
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
    if (view === "node" && tab === "settings") {
      assert.equal(await page.locator('#runtime-settings-form [name=runtime_version]').count(),0);
      assert(await page.locator('[name=runtime_apply]').first().isDisabled());
      await page.selectOption('#rt-pm','pm2');
      assert(await page.locator('[name=workers]').isDisabled());
      await page.selectOption('[name=exec_mode]', 'cluster');
      assert(await page.locator('[name=workers]').isEnabled());
      assert.equal(await page.locator('[name=workers]').getAttribute('max'), '256');
    }
    if (view === 'pending') {
      assert.deepEqual(await page.locator('#ca-pm option').allTextContents(), ['systemd','gunicorn','uwsgi']);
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
      await page.selectOption('[name=build_preset]', view === 'go' ? 'go-build' : 'npm-ci-build');
      assert(await page.locator('[name=build_subdir]').isEnabled());
      await page.selectOption('[name=build_preset]', view === 'go' ? 'go-test-build' : 'npm-ci-test-build');
      if (view === 'node') {
        await page.locator('[name=deploy_key_action][value=generate]').click();
        await page.locator('#confirm-modal-message').waitFor({state:'visible',timeout:3000});
        assert.match(await page.innerText('#confirm-modal-message'), /Replace this site/);
        await page.locator('button[data-confirm-cancel]:visible').first().click();
        assert.equal(await page.inputValue('[name=replace_public]'),'fixture-public');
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
    if (tab === 'cron-jobs') {
      assert(await page.getByText('No cron jobs configured').isVisible());
      const form = page.locator('#cron-job-form');
      await form.locator('[name=command]').fill('php htdocs/cron.php');
      const checkSchedule = async expected => {
        assert.equal(await form.evaluate(el => el.checkValidity() && new FormData(el).get('schedule')), expected);
        assert.equal(await page.inputValue('#cron-schedule-preview'),expected);
      };
      await checkSchedule('0 */6 * * *');
      await page.fill('#cron-minute','7');
      await page.selectOption('#cron-builder-mode','daily');
      await page.fill('#cron-hour','22');
      await checkSchedule('7 22 * * *');
      await page.selectOption('#cron-builder-mode','weekly');
      await page.selectOption('#cron-weekday','0');
      await checkSchedule('7 22 * * 0');
      await page.selectOption('#cron-builder-mode','monthly');
      await page.fill('#cron-monthday','31');
      await checkSchedule('7 22 31 * *');
      await page.selectOption('#cron-builder-mode','custom');
      assert.equal(await form.evaluate(el=>el.checkValidity()),false);
      await page.fill('#cron-custom','  */15   * * * 1-5 ');
      await checkSchedule('*/15 * * * 1-5');
      await page.selectOption('#cron-builder-mode','hourly');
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
      await page.selectOption('#log-lines','100');
      await page.locator('#log-viewer .log-method').waitFor({timeout:3000});
      assert.equal(await page.locator('.log-line-text').textContent(), accessLine);
      assert.equal(await page.locator('#log-viewer .log-path').first().textContent(), '/path?a=1&b=2');
      assert.equal(await page.locator('#log-viewer em').count(),0);
      assert.equal(logLists,2);
      await page.click('#log-update');
      await page.locator('#log-file option[value="logs/worker.log"]').waitFor({state:'attached',timeout:3000});
      assert.equal(await page.inputValue('#log-file'),'runtime-info.json');
      assert.equal(await page.inputValue('#log-lines'),'100');
      await page.selectOption('#log-file','logs/worker.log');
      await page.locator('#log-summary-label').filter({hasText:'Updated '}).waitFor({timeout:3000});
      assert.equal(await page.innerText('#log-meta'),'logs/worker.log');
      assert.equal(await page.innerText('#log-summary-count'),'1 line');
      await page.screenshot({path:path.join(fixtures,'discover'+width+'.png'),animations:'disabled'});
    }
    if (tab === 'databases') {
      const sql = page.locator('form:has(input[name=confirm_database])');
      await sql.locator('button').click();
      assert.match(await page.innerText('#confirm-modal-message'), /studio_main.*studio_owner/);
      const confirm = page.locator('#confirm-modal-submit');
      await page.fill('#confirm-modal-input','wrong');
      assert(await confirm.isDisabled());
      await page.fill('#confirm-modal-input','studio_main');
      await page.screenshot({path:path.join(fixtures,'sql'+width+'.png'),animations:'disabled'});
      await Promise.all([page.waitForResponse(r=>r.url().endsWith('/delete'),{timeout:4000}),confirm.click()]);
      assert.deepEqual(sqlPosts,['studio_main']);
      for (const [selector,expected] of [['[data-confirm-title="Remove Redis instance"]',/Stop and remove.*6381/],
          ['[data-confirm-message*="cache.example.test"]',/external server/],['[data-confirm-message*="db.example.test"]',/external database/]]) {
        await page.locator('form'+selector+' button').click();
        assert.match(await page.innerText('#confirm-modal-message'),expected);
        assert(await page.locator('#confirm-modal-input').isHidden());
        await page.locator('button[data-confirm-cancel]:visible').first().click();
      }
      const redis = page.locator('form[action$="/manage/redis"]');
      assert.equal(await redis.locator('[name=port]').inputValue(), '');
      assert.equal(await redis.locator('[name=db]').getAttribute('max'), '255');
      if (!await redis.isVisible()) await page.getByText('Add Redis Connection', {exact:true}).click();
      await redis.locator('[name=host]').fill('remote.test');
      assert.equal(await redis.locator('[name=db]').getAttribute('max'), null);
      assert.equal(await redis.locator('[name=port]').getAttribute('placeholder'), '6379');
    }
    if (tab === 'ssh') {
      const forwarding=page.locator('[data-forwarding]');
      assert.equal(await forwarding.count(),1);
      await forwarding.locator('form').evaluate(f=>f.dataset.ssh='ssh -p 7722 studio_dev@192.0.2.1');
      await forwarding.locator('summary').click();
      await forwarding.getByText('Copy tunnel').waitFor({timeout:4000});
      assert.match(await forwarding.locator('output').innerText(), /127.0.0.1:13307/);
      assert.match(await forwarding.locator('code').innerText(),/-L 127.0.0.1:3306:127.0.0.1:3306 -p 7722 studio_dev@192.0.2.1/);
      assert(await forwarding.locator('code').evaluate(code=>code.scrollWidth<=code.clientWidth+1));
      await forwarding.screenshot({path:path.join(fixtures,'forward'+width+'.png'),animations:'disabled'});
      await forwarding.getByLabel(/MariaDB/).uncheck();
      assert(await forwarding.getByText('Copy tunnel').isHidden());
      assert(await forwarding.getByText('Save forwarding').isDisabled());
      await forwarding.getByLabel(/Redis/).check();
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      await forwarding.getByLabel(/Allow local/).uncheck();
      assert(await forwarding.locator('fieldset').isHidden());
      assert.deepEqual(await forwarding.locator('form').evaluate(f=>[...new FormData(f).keys()]),['_csrf','revision']);
      assert.equal(await forwarding.locator('[name=revision]').inputValue(),'reviewed');
      await page.route('**/forwarding',route=>route.fulfill({json:{enabled:true,revision:'reviewed',choices:[]}}),{times:1});
      await forwarding.locator('summary').click();
      await forwarding.locator('summary').click();
      await forwarding.getByText(/Destinations unavailable/).waitFor({timeout:4000});
      assert.equal(await forwarding.locator('[name=destination]').count(),0);
      assert(await forwarding.getByText('Save forwarding').isDisabled());
      await forwarding.getByLabel(/Allow local/).uncheck();
      assert(await forwarding.getByText('Save forwarding').isEnabled());
      const ftp = page.locator('[name=home_dir]');
      assert.equal(await ftp.inputValue(), '/home/deploycp-sites/studio.test/htdocs');
      assert(await ftp.evaluate(el => el.readOnly));
    }
    if (view === "create") {
      await page.click(".pw-submit-btn");
      await page.waitForURL("**/platforms/fixture", {timeout: 5000});
      assert.equal(attempts, 2);
    }
    if (view === "profile") {
      const notice = page.locator(".notice-message");
      await notice.waitFor({timeout: 5000});
      assert.equal(await notice.textContent(), "Example <b>label</b> & text");
      assert.equal(await notice.locator("b").count(), 0);
    }
    if (view === "access") {
      assert.equal(await page.locator("#siteuser-pw").count(), 0);
      assert.equal(await page.locator('[data-copy-success="SSH command copied"]').count(), 0);
      await page.locator('.manage-tab[data-tab="ssh"]').click();
      await page.locator('#ssh-password').evaluate(input => input.closest("details").open = true);
      await page.locator('#ssh-password + button').click();
      assert.match(await page.inputValue("#ssh-password"), /^[A-Za-z0-9_-]{24}$/);
    }
    if (view === "services") {
      const install=page.getByRole('button',{name:'Install Docker'});
      await install.waitFor({timeout:4000});
      page.once('dialog',dialog=>dialog.accept('INSTALL'));
      await install.click();
      await page.locator('.docker-ui output').getByText(/Ready · Engine/).waitFor({timeout:7000});
      assert.equal(installs,3);
      assert(await install.isHidden());
      await page.locator('[data-engine]').click();
      await page.locator('.docker-ui output').getByText(/Ready · Engine/).waitFor({timeout:4000});
      await page.locator('[data-apps] input').check();
      page.once("dialog",dialog=>dialog.accept());
      await page.locator('[data-bulk] [data-action=start]').click();
      await page.locator('.docker-ui output').getByText('Completed · start').waitFor({timeout:4000});
      await page.locator('[data-docker=settings]').screenshot({path:path.join(fixtures,'engine'+width+'.png'),animations:'disabled'});
      const cards = page.locator("[data-runtime-card]");
      assert.equal(await cards.count(), 4);
      assert.equal(await cards.locator('select.runtime-version-select').count(), 4);
      assert.equal(await cards.locator('input[name="version"]:not([type="hidden"])').count(), 0);
      assert.equal(await page.locator('[data-runtime-card="python"] [data-runtime-action="set-default"]').count(), 0);
      for (const form of await cards.locator(".runtime-controls").all()) {
        const select = form.locator("select");
        const options = select.locator('option:not([value=""])');
        const count = await options.count();
        assert.equal(await select.isDisabled(), count === 0);
        assert(await form.locator("button").isDisabled());
        if (count) {
          const value = await options.first().getAttribute("value");
          await select.selectOption(value);
          assert(await form.locator("button").isEnabled());
          assert.equal(await form.evaluate(el => new FormData(el).get("version")), value);
          if (width >= 1024) {
            assert.equal((await select.boundingBox()).y, (await form.locator("button").boundingBox()).y);
          }
        }
      }
      const older = page.getByLabel("Show older maintained versions");
      const go = page.locator('[data-runtime-card="go"] .runtime-version-select');
      const old = go.locator("option[data-older-version]").first();
      await go.selectOption(await old.getAttribute("value"));
      await older.uncheck();
      assert.equal(await go.inputValue(), "");
      assert(await old.isDisabled());
      assert(await go.evaluate(el => el.form.querySelector("button").disabled));
      await older.check();
      assert.equal(await old.isDisabled(), false);
      await go.selectOption(await old.getAttribute("value"));
      assert.equal(await go.evaluate(el => el.form.querySelector("button").disabled), false);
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
      const section = page.locator("#runtime-management").locator("..");
      const target = width < 640 ? page.locator('[data-runtime-card="php"]') : section;
      await target.evaluate(el => el.scrollIntoView({block:"center"}));
      await target.screenshot({
        path: path.join(fixtures, "runtimes" + width + ".png"), animations: "disabled"
      });
      // Exercise form serialization, async interception and retry after an error.
      for (const form of await cards.locator('[data-runtime-action="install"]:has(select:enabled)').all()) {
        const button = form.locator("button");
        const action = await form.getAttribute("action");
        const [req] = await Promise.all([
          page.waitForRequest(r => new URL(r.url()).pathname === action, {timeout: 5000}),
          button.click()
        ]);
        assert.equal(req.method(), "POST");
        assert.equal(req.headers().prefer, "respond-async");
        assert.equal(req.headers()["x-deploycp-async"], "runtime");
        assert(req.postData().includes('name="_csrf"'));
        assert(req.postData().includes('name="version"\r\n\r\n' + await form.locator("select").inputValue()));
        await page.locator("#runtime-terminal-output").filter({hasText:"Fixture request refused"}).waitFor({timeout:5000});
        await page.locator("#runtime-terminal-close").click();
        assert(await button.isEnabled());
      }
    }
    if (view === "general") {
      const identity = page.locator('form[action="/settings/general"]');
      assert.equal(await identity.count(),2);
      assert.deepEqual(await identity.evaluateAll(forms => forms.map(f => [...new FormData(f).keys()])),
        [['_csrf','panel_custom_domain'],['_csrf','proftpd_masquerade_address','panel_timezone']]);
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
      await edit.locator('..').locator('button').evaluate(el=>el.click());
      assert.equal((await edit.inputValue()).length,24);
      for (const form of [page.locator('[data-user-form]').first(), page.locator('form[id^="user-update"]').first()]) {
        if (!await form.isVisible()) await page.locator('.settings-user-card summary').first().click();
        await form.evaluate(el => el.addEventListener('submit', event => {
          event.preventDefault();
          el.dataset.submitted = 'yes';
        }));
        await form.locator('[data-role-select]').selectOption('user');
        const toggle = form.locator('[data-msd-toggle]');
        await toggle.click();
        assert.equal(await toggle.getAttribute('aria-expanded'),'true');
        const options = form.locator('[data-msd-label]:visible');
        const count = await options.count();
        assert(count >= 4);
        const last = form.locator('[data-msd-check]').last();
        await last.check({timeout:3000});
        const search = form.locator('[data-msd-search]');
        await search.fill(' PHP.TEST ');
        await search.press('Enter');
        assert.equal(await form.getAttribute('data-submitted'),null);
        assert.equal(await options.count(),1);
        assert.match(await options.innerText(),/php\.test/);
        await search.fill('no-matching-platform');
        assert.equal(await options.count(),0);
        await search.press('Escape');
        assert.equal(await toggle.getAttribute('aria-expanded'),'false');
        assert(await toggle.evaluate(el => el === document.activeElement));
        await toggle.click();
        assert.equal(await search.inputValue(),'');
        assert.equal(await options.count(),count);
        assert(await last.isChecked());
        await toggle.scrollIntoViewIfNeeded();
        await page.screenshot({path:path.join(fixtures,'picker-'+(await form.getAttribute('id') || 'create')+'-'+width+'.png'),animations:'disabled'});
        await toggle.click();
        assert.deepEqual(await form.evaluate(el => new FormData(el).getAll('platform_ids')), [await last.inputValue()]);
        await form.locator('[data-role-select]').selectOption('site_manager');
        assert.deepEqual(await form.evaluate(el => new FormData(el).getAll('platform_ids')), []);
      }
    }
    if (view === "events") {
      assert.equal(await page.locator('a[href^="/settings/panel-logs/"]').count(),2);
      assert.equal(await page.locator('a[href^="/settings/panel-logs/nginx"]').count(),0);
    }
    if (view === "ports") {
      assert.equal(await page.locator('.port-info-check input[name=port]').getAttribute('min'),'1024');
      assert.equal(await page.locator('.port-info-summary-card').count(),5);
      const disks = page.locator('.port-info-runtime-metrics div:last-child strong');
      assert.deepEqual(await disks.allTextContents(),Array(3).fill('Unavailable'));
      assert(await disks.evaluateAll(items => items.every(el => el.offsetHeight <= Math.ceil(parseFloat(getComputedStyle(el).lineHeight)))));
    }
    if (view === "firewall") {
      assert.equal(await page.locator('#panel-firewall').getByText(/Docker TCP relay reservations could not be loaded/).count(),1);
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
        await row.getByRole('button',{name:action,exact:true}).click();
        await page.locator('#confirm-modal-message').waitFor({state:'visible',timeout:3000});
        assert.match(await page.locator('#confirm-modal-message').textContent(), /18443/);
        if(action==='Delete') assert(await page.locator('#confirm-modal-submit').isDisabled());
        await page.locator('button[data-confirm-cancel]').click();
      }
      await row.getByRole('button',{name:'Edit'}).click();
      assert(await draft.isVisible());
      await port.fill('2024');
      assert.equal(await port.getAttribute('aria-invalid'),'true');
      await port.fill('18443');
      assert.equal(await port.getAttribute('aria-invalid'), null);
      assert.equal(await page.locator('#panel-firewall').getByText('Unverified · read-only',{exact:true}).count(),1);
      assert.equal(await page.locator('#panel-firewall').getByText('22/tcp',{exact:true}).count(),0);
      await draft.getByRole('button',{name:'Cancel'}).click();
      assert(!await draft.isVisible());
      assert.equal(await fw.locator('.fw-row').filter({hasText:'Unverified'}).locator('button').count(),0);
    }
    if (view === "security") {
      const basic = page.locator('#panel-basic-auth-username');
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
      const form = page.locator("#site-ip-access");
      const mode = form.locator("select"), entries = form.locator("textarea");
      const add = form.locator("#site-ip-add");
      assert.equal(await mode.inputValue(), "block");
      assert.equal(await entries.inputValue(), "192.0.2.6");
      assert(await add.isHidden());
      await mode.selectOption("allow");
      assert.equal(await entries.inputValue(), "");
      assert.equal(await form.evaluate(f => f.checkValidity()), false);
      assert(await add.evaluate(el => el.scrollHeight <= el.offsetHeight));
      await entries.fill("2001:db8:9::/48");
      await add.click();
      await add.click();
      const addresses = "2001:db8:9::/48\n" + await add.getAttribute("data-ip");
      assert.equal(await entries.inputValue(), addresses);
      assert.equal(await form.evaluate(f => f.checkValidity()), true);
      await form.screenshot({path:path.join(fixtures,"ip-access"+width+".png"),animations:"disabled"});
      await mode.selectOption("block");
      assert.equal(await entries.inputValue(), "192.0.2.6");
      await mode.selectOption("public");
      assert(await entries.isHidden());
      assert.equal(await form.evaluate(f => new FormData(f).has("addresses")), false);
      await mode.selectOption("allow");
      assert.equal(await entries.inputValue(), addresses);
      assert.equal(await page.evaluate(() => document.body.scrollWidth), width);
    }
    if (view === "site" && tab === "security") {
      assert(await page.locator('#site-ip-access button[type=submit]').isDisabled());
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
        await form.locator('[name=cache_lifetime]').fill('');
        assert.equal(await form.evaluate(el => el.checkValidity()), false);
      }
      await toggle.evaluate(el => el.click());
      assert(await form.evaluate(el => el.checkValidity()));
      assert.equal(await form.locator('[name=excludes]').isEnabled(),!enabled);
      assert.equal(await form.evaluate(el => new FormData(el).has('cache_lifetime')), !enabled);
      assert(await save.isEnabled());
      assert.equal(await save.innerText(),enabled ? 'Disable policy' : 'Save');
      await toggle.evaluate(el => el.click());
      assert.equal(await save.isEnabled(),enabled);
      if (enabled) await form.locator('[name=cache_lifetime]').fill('604800');
    }
    if (view === 'phpcustom' && tab === 'settings') {
      const settings = page.locator('form[action$="/php-settings"]');
      const version = settings.locator('[name=php_version]');
      assert.equal(await version.inputValue(),'');
      assert.match(await version.locator('option:checked').innerText(),/7.3 unavailable/);
      assert.equal(await settings.evaluate(form => form.checkValidity()),false);
      await version.evaluate(el => el.scrollIntoView({block:'center'}));
      await page.screenshot({path:path.join(fixtures,'savedphp'+width+'.png'),animations:'disabled'});
      await version.selectOption('8.5');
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
      const remove = page.getByRole('button',{name:"Delete Platform",exact:true});
      assert.match(await remove.locator('../..').innerText(), /disable Varnish.*Redis.*cron jobs/);
      await remove.click();
      await page.locator('#confirm-modal-message').waitFor({state:'visible', timeout:3000});
      assert.match(await page.innerText('#confirm-modal-message'), /backup history.*locks the primary account.*root-only archive/);
      assert(await page.isDisabled('#confirm-modal-submit'));
      await page.fill('#confirm-modal-input','DELETE');
      assert(await page.isEnabled('#confirm-modal-submit'));
      await page.screenshot({path:path.join(fixtures,'retire'+width+'.png'),animations:'disabled'});
      await page.locator('button[data-confirm-cancel]:visible').first().click();
    }
    if (view === "operations") {
      await page.locator('.ops-health-panel').scrollIntoViewIfNeeded();
      await page.screenshot({path:path.join(fixtures,'health'+width+'.png'),animations:'disabled'});
      assert.equal(await page.locator('.ops-health-history summary small').innerText(), '1 check');
      for (const name of ['Service','HTTP','SSL','Disk']) {
        assert.equal(await page.locator('.ops-health-metric').filter({hasText:name}).locator('strong').innerText(),'Unknown');
      }
      const progress = page.locator('#backup-progress');
      const backup = page.locator('form[action$="/backup"]');
      await backup.locator('select').selectOption('files');
      await backup.locator('button').click();
      await progress.filter({hasText:'Backup completed'}).waitFor({timeout:3500});
      const files = page.getByRole('button',{name:'Restore files',exact:true});
      await files.click();
      await page.locator('button[data-confirm-cancel]:visible').first().click();
      assert.deepEqual(backupPosts,[['files',null,null]]);
      await files.click();
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Restore failed during safety backup'}).waitFor({timeout:3500});
      await page.screenshot({path:path.join(fixtures,'restore'+width+'.png'),animations:'disabled'});
      await page.click('.backup-data summary');
      await page.check('.backup-data [value=full]');
      await page.check('.backup-data [name=confirm_data]');
      await page.click('.backup-data button');
      assert.match(await page.innerText('#confirm-modal-message'),/files and data.*#1.*htdocs.*Redis/);
      await page.screenshot({path:path.join(fixtures,'full'+width+'.png'),animations:'disabled'});
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Restore completed'}).waitFor({timeout:3500});
      await page.check('.backup-data [value=data]');
      await page.click('.backup-data button');
      assert.match(await page.innerText('#confirm-modal-message'),/Files stay unchanged/);
      await page.click('#confirm-modal-submit');
      await progress.filter({hasText:'Keep writes paused'}).waitFor({timeout:3500});
      assert.match(await progress.innerText(), /incomplete.*#73/);
      await page.screenshot({path:path.join(fixtures,'rollback'+width+'.png'),animations:'disabled'});
      assert.deepEqual(backupPosts,[['files',null,null],['files',null,'1'],['full','replace','1'],['data','replace','1']]);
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
