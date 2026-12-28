import {chromium} from 'playwright-core'
import {strict as assert} from 'node:assert'
import {mkdir} from 'node:fs/promises'
const folder=process.env.PREVIEW_DIR || 'dist/review'
await mkdir(folder,{recursive:true})
const browser=await chromium.launch({executablePath:process.env.CHROME || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true})
const failures=[]
try {
  for (const width of [1440,390,1024,768,320]){
    const page=await browser.newPage({viewport:{width,height:width>800?1000:844},offline:true})
    page.setDefaultTimeout(2500)
    page.on('pageerror',e=>failures.push(e.message))
    page.on('request',r=>{if(/^https?:/.test(r.url()))failures.push(r.url())})
    await page.goto(new URL('./dist/index.html',import.meta.url).href)
    await page.waitForSelector('h1')
    await page.evaluate(()=>document.fonts.ready)
    const btn=(name)=>page.getByRole('button',{name,exact:true}).first()
    const nav=async name=>{
      if(width<=900)await btn('Open navigation').click()
      await page.locator('nav [title="'+name+'"]').click()
    }
    const shoot=async name=>{
      await page.mouse.move(1,1)
      await page.waitForTimeout(180)
      const extra=await page.evaluate(()=>document.documentElement.scrollWidth-innerWidth)
      if(extra)failures.push([width,name,extra])
      if([1440,390].includes(width)) await page.screenshot({path:folder+'/'+name+'-'+width+'.png',fullPage:true})
    }
    for(const theme of ['dark','light']){
      await shoot('dashboard-'+theme)
      await page.locator('.domain').first().click()
      await page.getByText('Production deployment').waitFor()
      await shoot('website-'+theme)
      await nav('Settings')
      await page.getByText('Server identity').waitFor()
      await shoot('settings-'+theme)
      await nav('Dashboard')
      await btn('Switch to '+(theme==='dark'?'light':'dark')+' mode').click()
    }
    console.log('Rendered 6 views at',width)
    if([1440,390].includes(width)){
      const modal=page.locator('dialog')
      const inDialog=async name=>modal.getByRole('button',{name,exact:true}).click()
      const section=async label=>{
        if(width<1041){
          await btn('All sections').click()
          await inDialog(label)
        }else await page.locator('.tabs').getByText(label,{exact:true}).click()
        await page.locator('.tabs [aria-current]').getByText(label,{exact:true}).or(page.locator('.tabs [aria-current]').filter({hasText:label})).first().waitFor()
      }
      await btn('1h').click()
      await page.getByText('1.2 GB',{exact:true}).waitFor()
      await btn('New website').click()
      await modal.locator('input').fill('https://demo.test')
      await inDialog('Create website')
      assert.match(await modal.getByRole('alert').innerText(),/Enter a domain/)
      await modal.locator('input').fill('moneybloom.co.in')
      await inDialog('Create website')
      assert.match(await modal.getByRole('alert').innerText(),/already assigned/)
      await modal.locator('input').fill('sample.test')
      await inDialog('Create website')
      await page.getByRole('heading',{name:'sample.test'}).waitFor()
      await btn('Actions').click()
      await inDialog('Stop website')
      await inDialog('Stop')
      await page.locator('.heading .status').getByText('Stopped').or(page.locator('.heading .status').filter({hasText:'Stopped'})).first().waitFor()
      await btn('Deploy').click()
      await inDialog('Deploy')
      await page.locator('.heading .status').filter({hasText:'Running'}).waitFor()
      for(const t of ['Deployments','Runtime','Domains & SSL','Databases','Files','Backups','Security','Logs','Overview'])await section(t)
      await btn('Search').click()
      await modal.locator('input').fill('api.money')
      await page.keyboard.press('Enter')
      await page.getByRole('heading',{name:'api.moneybloom.co.in'}).waitFor()
      await nav('Settings')
      await page.locator('[aria-label="Violet"]').click()
      await page.getByRole('button',{name:'Light',exact:true}).click()
      assert.equal(await page.locator('html').getAttribute('data-theme'),'light')
      await page.getByLabel('Server name').fill('invalid ?')
      await btn('Save changes').click()
      await page.getByRole('alert').waitFor()
      await page.getByLabel('Server name').fill('orbit-demo')
      await btn('Save changes').click()
      await btn('orbit-demo').waitFor()
      for(const t of ['Appearance','Services','Security','Firewall','Port info','Users','Activity','General'])await section(t)
      await nav('Websites')
      await page.getByLabel('Filter websites').fill('staging')
      assert.equal(await page.locator('.domain').count(),1)
      await page.getByLabel('Filter by status').selectOption('Running')
      await page.getByText('No websites match these filters.').waitFor()
      for(const dest of ['Docker','Databases','Backups','Services','Firewall','Activity','Dashboard']){
        await nav(dest)
        await page.locator('nav button[aria-current][title="'+dest+'"]').waitFor({state:'attached'})
      }
      console.log('Tested interactions at',width)
    }
    await page.close()
  }
  assert.deepEqual(failures,[])
}finally{await browser.close()}
