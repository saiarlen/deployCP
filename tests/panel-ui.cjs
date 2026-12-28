// Run after rendering TestOfflineHostingViews. This browser cannot access a server.
const {chromium}=require('playwright-core')
const path=require('node:path')
const fs=require('node:fs')
const assert=require('node:assert/strict')
const fixtures=process.env.DEPLOYCP_RENDER_FIXTURES
const assets=path.resolve(process.env.DEPLOYCP_TEST_ASSETS || path.join(__dirname,'../frontend/assets'))
const failures=[]
;(async()=>{
 const browser=await chromium.launch({channel:'chrome',headless:true})
 try{
  for(const width of [390,1280]){
   const p=await browser.newPage({offline:true,viewport:{width,height:900}})
   p.setDefaultTimeout(3000)
   p.on('pageerror',e=>failures.push(e.message))
   const now=Math.floor(Date.now()/1000)
   const samples=Array.from({length:100},(_,i)=>({timestamp:now-(100-i)*36,cpu_core_usage:[25,38],cpu_usage:25+8*Math.sin(i),memory_used:47+i*.05,disk_used:38+i*.06,load_1:1,load_5:1,load_15:1,network_rx_bps:3e5+7e4*Math.sin(i/4)+7e4*Math.sin(i),network_tx_bps:1e5+4e4*Math.cos(i/3)}))
   await p.route('**/*',r=>{
    const url=new URL(r.request().url())
    if(url.origin!=='http://deploycp.invalid'){failures.push('external request');return r.abort()}
    const name=url.pathname
    if(name.startsWith('/assets/'))return r.fulfill({path:path.join(assets,name.slice(8))})
    if(name==='/dashboard/live')return r.fulfill({json:samples.at(-1)})
    if(name==='/dashboard/history')return r.fulfill({json:{points:samples}})
    if(name==='/dashboard/stream')return r.fulfill({status:503,body:''})
    if(name==='/updates/status')return r.fulfill({json:{state:'failed',display_version:'v1.4.0',message:'Fixture update paused',log:'Diagnostic output'}})
    if(name==='/settings/jobs')return r.fulfill({json:['site.backup','runtime.install','site.restore','git.deploy'].map((kind,i)=>({kind,id:i,state:'complete',updated_at:new Date(Date.now()-i*13e5).toISOString()}))})
    if(name==='/platforms/directory')return r.fulfill({json:[{name:'studio.test',kind:'php',link:'/site',enabled:true}]})
    if(name==='/profile/theme'){
     assert.equal(r.request().method(),'POST')
     assert(r.request().headers()['x-csrf-token'])
     return r.fulfill({json:{ok:true}})
    }
    if(name==='/settings/docker')return r.fulfill({json:[]})
    const html=fs.readFileSync(path.join(fixtures,name.slice(1)+'.html'),'utf8')
     .replace(/data-host="[^"]+"/g,'data-host="orbit.example.test"')
     .replace(/data-ip="[^"]+"/g,'data-ip="192.0.2.27"')
     .replace(/data-version="dev"/g,'data-version="v1.4.0"')
     .replace(/data-os="[^"]+"/g,'data-os="Ubuntu 26.04"')
     .replace(/\b202\.53\.93\.\d+\b/g,'192.0.2.27')
    return r.fulfill({contentType:'text/html',body:html})
   })
   for(const view of ['dashboard','general','site','platforms','create','profile','updates','login','setup']){
    await p.goto('http://deploycp.invalid/'+view)
    await p.waitForFunction(()=>!!window.panel)
    if(view==='dashboard'){
      await p.locator('.graph canvas').waitFor()
      await p.locator('.home .status').first().waitFor()
      await p.getByRole('button',{name:'7d',exact:true}).click()
      await p.getByRole('combobox',{name:'Metric'}).selectOption({index:1})
      await p.locator('.core-values').waitFor()
      await p.getByRole('combobox',{name:'Metric'}).selectOption({index:0})
      await p.keyboard.press('Control+k')
      await p.locator('dialog[open] input').fill('studio')
      await p.locator('dialog[open] a').filter({hasText:'studio.test'}).waitFor()
      await p.keyboard.press('Escape')
      await p.getByRole('button',{name:'Recent jobs'}).click()
      await p.locator('dialog[open] .job').first().waitFor()
      await p.keyboard.press('Escape')
      await p.getByRole('button',{name:'Toggle sidebar'}).click()
      await p.locator('aside').waitFor()
      if(width===390)await p.keyboard.press('Escape')
      else await p.getByRole('button',{name:'Toggle sidebar'}).click()
    }
    if(view==='updates'){
      await p.getByText('Fixture update paused').waitFor()
      await p.getByText('Diagnostic output').waitFor()
    }
    if(view==='platforms'){
      await p.locator('[data-filter=docker]').click()
      assert.equal(await p.locator('.sa-card:visible').count(),1)
      await p.locator('#dc-find').fill('missing-platform')
      await p.locator('#sa-empty').waitFor()
      assert.equal(await p.locator('.sa-card:visible').count(),0)
      await p.locator('#dc-find').fill('')
      await p.locator('[data-filter=all]').click()
      assert.equal(await p.locator('.sa-card:visible').count(),8)
    }
    if(view==='general'){
      await p.getByRole('button',{name:'violet',exact:true}).click()
      await p.waitForFunction(()=>document.body.dataset.accent==='violet')
    }
    for(let i=0;i<2;i++){
      if(i&&['login','setup'].includes(view))continue
      if(i)await p.getByRole('button',{name:'Toggle theme'}).click()
      if(view==='dashboard')await p.getByRole('button',{name:'1h',exact:true}).click()
      await p.mouse.move(2,2)
      await p.waitForTimeout(160)
      const result=await p.evaluate(()=>({width:document.documentElement.scrollWidth,theme:document.body.classList.contains('light-theme')?'light':'dark'}))
      if(result.width>width)failures.push([view,width,result.width])
      await p.screenshot({path:path.join(fixtures,view+'-'+result.theme+'-'+width+'.png')})
    }
    console.log('Rendered',view,width)
   }
   await p.close()
  }
  assert.deepEqual(failures,[])
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1})
