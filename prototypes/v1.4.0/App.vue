<script setup>
import { computed, nextTick, ref, shallowRef, watchEffect, onMounted, onUnmounted } from 'vue'
import { PanelLeft, ChevronsUpDown, ChevronRight, Search, Sun, Moon, Bell, X, Plus, ArrowRight, GitBranch, Server, Menu, Check, Monitor, Ellipsis, ShieldCheck, Play, Square, RotateCw, Globe, LockKeyhole, Clock3, Folder, FileCode2, GitCommitHorizontal, CircleCheck, Braces, Database, Archive, Palette, Activity, Layers } from 'lucide-vue-next'
import { navigation, marks, examples, metrics, events, settingsTabs, siteTabs, tones, serviceData } from './sample'
import Traffic from './Traffic.vue'

const sites=ref(examples.map(s=>({...s})))
const activity=shallowRef(events)
const selected=ref(0)
const site=computed(()=>sites.value[selected.value])
const page=ref('Dashboard'), tab=ref(''), folded=ref(false), menu=ref(false)
const dialog=ref(), modal=ref(''), query=ref(''), filter=ref(''), state=ref('All')
let afterNavigation=false
const toast=ref(''), read=ref(false), error=ref(''), newName=ref(''), newType=ref('Node.js')
const hostError=ref('')
const host=ref('orbit-prod'), hostDraft=ref(host.value), zone=ref('Asia/Kolkata'), zoneDraft=ref(zone.value)
const services=ref(serviceData.map(([name,desc,version])=>({name,desc,version,running:true})))
const theme=ref('Dark'), accent=ref(0), system=matchMedia('(prefers-color-scheme: dark)'), prefersDark=ref(system.matches)
const dark=computed(()=>theme.value==='Dark'||theme.value==='System'&&prefersDark.value)
const sections=computed(()=>page.value==='Settings'?settingsTabs:siteTabs)
const deployments=computed(()=>[
  [site.value.time==='Just now'?'ac04ab7':'7a2e4bf','Update production configuration',site.value.time],
  ['e91b04a','Improve response caching','2d ago'],
  ['c734a89','Update dependencies','6d ago']
])
const title=computed(()=>page.value==='Website'?site.value.domain:page.value)
const active=computed(()=>page.value==='Website'?'Websites':page.value==='Settings'&&['Activity','Services','Firewall'].includes(tab.value)?tab.value:page.value)
const toggle=()=>theme.value=dark.value?'Light':'Dark'
const menuItems=navigation.flatMap(group=>group[1])
const results=computed(()=>[
  ...menuItems.map(([label,icon])=>({label,icon,link:label})),
  ...sites.value.map((s,i)=>({label:s.domain,icon:Globe,link:'Website/'+i})),
  ...['Appearance','Security','Port info','Users'].map(label=>({label,icon:Layers,link:'Settings/'+label}))
].filter(item=>item.label.toLowerCase().includes(query.value.trim().toLowerCase())))
const filtered=computed(()=>sites.value.map((s,i)=>({...s,i})).filter(s=>
  (page.value!=='Docker'||s.type==='Docker') &&
  (state.value==='All'||s.running===(state.value==='Running')) &&
  (s.domain+' '+s.type).toLowerCase().includes(filter.value.trim().toLowerCase())))
const archive=computed(()=>page.value==='Backups'||tab.value==='Backups')
const resources=computed(()=>sites.value.map((s,i)=>({s,i})).filter(({i})=>page.value!=='Website'||i===selected.value))
const history=computed(()=>activity.value.filter(e=>typeof e[1]==='number'&&e[1]===selected.value))
let timeout
function notify(message){
  clearTimeout(timeout)
  toast.value=message
  timeout=setTimeout(()=>toast.value='',3600)
}
function record(message){
  activity.value=[[message,selected.value,'Just now',CircleCheck,'var(--mint)'],...activity.value]
  notify(message+' · '+site.value.domain)
}
function open(name,i){
  menu.value=false
  if(i!=null)selected.value=i
  error.value=''; query.value=''
  newName.value=''; newType.value=page.value==='Docker'?'Docker':'Node.js'
  if(name==='Notifications') read.value=true
  modal.value=name
  nextTick(()=>{
    dialog.value.showModal()
    dialog.value.querySelector('input')?.focus()
  })
}
function close(){dialog.value?.close();modal.value=''}
function route(){
  if (!afterNavigation) toast.value=''
  afterNavigation=false
  const [dest,sub,section]=location.hash.slice(1).replaceAll('%20',' ').split('/')
  page.value=menuItems.some(m=>m[0]===dest)||dest==='Website'?dest:'Dashboard'
  tab.value=''
  if(page.value==='Website'){
    selected.value=sites.value[Number(sub)]?Number(sub):0
    tab.value=siteTabs.includes(section)?section:'Overview'
  }else if(page.value==='Settings'){
    tab.value=settingsTabs.includes(sub)?sub:'General'
  }
  filter.value='';state.value='All'; menu.value=false
  hostError.value='';hostDraft.value=host.value;zoneDraft.value=zone.value
  close();window.scrollTo(0,0)
  nextTick(()=>document.querySelector('.tabs [aria-current]')?.scrollIntoView({block:'nearest',inline:'nearest'}))
}
function go(path){
  if(['Services','Firewall','Activity'].includes(path))path='Settings/'+path
  close();menu.value=false
  location.hash=path
}
function selectTab(t){go((page.value==='Settings'?'Settings/':'Website/'+selected.value+'/')+t)}
function create(){
  const domain=newName.value.toLowerCase().trim()
  if(domain.length>200||!/^([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(domain))return error.value='Enter a domain like app.example.com, without https:// or a path.'
  if(sites.value.some(s=>s.domain===domain))return error.value='This domain is already assigned. Choose another name.'
  const src=sites.value.find(s=>s.type===newType.value)
  selected.value=sites.value.push({...src,domain,time:'Just now',port:4000+sites.value.length,running:true})-1
  afterNavigation=true;record('Website created');go('Website/'+selected.value)
}
function save(){
  if(!/^[a-z0-9][a-z0-9-]{0,40}$/i.test(hostDraft.value)) return hostError.value='Start with a letter or digit and use only letters, digits and hyphens.'
  host.value=hostDraft.value;zone.value=zoneDraft.value
  notify('Server preferences saved for this preview.')
}
function action(name){
  if(name==='Deploy'){site.value.time='Just now';site.value.running=true; record('Deployment successful')}
  else {site.value.running=name!=='Stop';record('Website '+(name==='Stop'?'stopped':name==='Start'?'started':'restarted'))}
  close()
}
function shortcut(e){
  if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();open('Search')}
  if(e.key==='Escape')menu.value=false
}
function onSystem(){prefersDark.value=system.matches}
watchEffect(()=>{
  document.documentElement.dataset.theme=dark.value?'dark':'light'
  document.documentElement.style.setProperty('--accent',tones[accent.value][dark.value?1:2])
  document.title=title.value+' · DeployCP preview'
})
onMounted(()=>{
  route()
  addEventListener('hashchange',route); addEventListener('keydown',shortcut); system.addEventListener('change',onSystem)
})
onUnmounted(()=>{
  removeEventListener('hashchange',route);removeEventListener('keydown',shortcut);system.removeEventListener('change',onSystem)
})
</script>
<template>
  <div class="shell" :class="{folded,expanded:menu}">
    <button v-if="menu" class="scrim" aria-label="Close navigation" @click="menu=false"></button>
    <aside>
      <button class="brand" @click="go('Dashboard')" aria-label="DeployCP dashboard">
        <svg width="28" height="30" viewBox="0 0 30 32" fill="currentColor"><path d="M14 1h13L15 15H2z"/><path d="M13 12h15L8 32l5-14H1l2-3h8z"/></svg>
        <span>DeployCP</span>
      </button>
      <nav v-for="[label,items] in navigation" :key="label" :aria-label="label">
        <p>{{label}}</p>
        <button v-for="[name,icon] in items" :title="name" :key="name" :aria-current="active===name?'page':null" @click="go(name)">
          <component :is="icon"/><span>{{name}}</span><small v-if="name==='Websites'">{{sites.length}}</small>
        </button>
      </nav>
      <div class="foot">
        <div class="version"><span>DeployCP v1.4.0</span><small>Preview</small></div>
        <button class="user" @click="go('Settings/Appearance')" title="Profile and appearance">
          <b class="avatar">SP</b><span>Sai Prasad<small>Administrator</small></span><ChevronsUpDown/>
        </button>
      </div>
    </aside>
    <div class="workspace">
      <header class="between">
        <div class="row path">
          <button class="plain desktop" aria-label="Toggle sidebar" @click="folded=!folded"><PanelLeft/></button>
          <button class="plain mobile" aria-label="Open navigation" @click="menu=true"><Menu/></button>
          <span class="divider"></span>
          <button class="plain hostname" @click="open('Server details')"><Server/>{{host}}</button>
          <ChevronRight class="crumb"/>
          <button class="plain current" @click="go(page==='Website'?'Websites':page)">{{page==='Website'?'Websites':page}}</button>
        </div>
        <div class="row tools">
          <button class="finder" aria-label="Search" @click="open('Search')"><Search/><span>Search...</span><kbd>⌘ K</kbd></button>
          <button class="plain" @click="toggle" :aria-label="'Switch to '+(dark?'light':'dark')+' mode'" :title="'Switch to '+(dark?'light':'dark')+' mode'"><Sun v-if="dark"/><Moon v-else/></button>
          <button class="plain bell" aria-label="Notifications" @click="open('Notifications')"><Bell/><i v-if="!read"></i></button>
        </div>
      </header>
      <main>
        <div class="pagehead between">
          <div class="heading">
            <div class="row"><h1>{{title}}</h1>
              <span v-if="page==='Dashboard'" class="status"><i class="dot"></i>Online</span>
              <span v-if="page==='Website'" class="status" :class="{off:!site.running}"><i class="dot"></i>{{site.running?'Running':'Stopped'}}</span>
            </div>
            <div v-if="page==='Dashboard'" class="meta"><span>Ubuntu 26.04 LTS</span><span>8 vCPU</span><span>32 GB RAM</span><span>Uptime 26d 4h</span></div>
            <div v-else-if="page==='Website'" class="meta"><span>{{site.type}} {{site.version}}</span><span>{{host}}</span><span>Production</span></div>
            <p v-else>{{({Websites:'Manage your sites and applications on '+host+'.',Settings:'Manage your server, access and panel preferences.',Docker:'Manage containerized applications on '+host+'.',Databases:'Database connections across your websites.',Backups:'Recent recovery points for your websites.'})[page]}}</p>
          </div>
          <button v-if="['Dashboard','Websites','Docker'].includes(page)" class="primary" @click="open('New website')"><Plus/>New website</button>
          <div v-if="page==='Website'" class="row">
            <button @click="open('Website actions')"><Ellipsis/>Actions</button>
            <button class="primary" @click="open('Deploy')"><GitBranch/>Deploy</button>
          </div>
        </div>
        <div v-if="tab" class="section-switch">
          <div class="tabs">
          <button v-for="(t,i) in sections" :key="t" :class="{secondary:i>1&&t!==tab,alternate:i===1&&sections.indexOf(tab)>1}" :aria-current="t===tab?'page':null" @click="selectTab(t)">{{t}}</button>
          </div>
          <button class="all-tabs" aria-label="All sections" @click="open('All sections')"><ChevronsUpDown/></button>
        </div>
        <template v-if="page==='Dashboard'">
          <section class="metrics">
            <article class="card metric" v-for="([name,icon,value,unit,detail,ink],i) in metrics" :key="name">
              <div><h3 class="row"><component :is="icon"/>{{name}}</h3>
                <strong>{{value}}<span>{{unit}}</span></strong>
                <p>{{detail}}</p></div>
              <Traffic :mini="i" :color="ink"/>
            </article>
          </section>
          <section class="split">
            <Traffic/>
            <section class="card activity">
              <div class="between"><h2>Recent activity</h2><button class="link" @click="go('Activity')">View all<ArrowRight/></button></div>
              <button v-for="([name,target,time,icon,ink],i) in activity.slice(0,4)" class="event" :key="i" @click="go(typeof target==='number'?'Website/'+target+'/Logs':'Services')">
                <i class="tile" :style="{color:ink}"><component :is="icon"/></i>
                <span>{{name}}<small>{{sites[target]?.domain||target}}</small></span><time>{{time}}</time>
              </button>
            </section>
          </section>
        </template>
        <section class="card table" v-if="['Dashboard','Websites','Docker'].includes(page)">
          <div v-if="page==='Dashboard'" class="between blockhead"><h2>Websites <small>{{sites.length}}</small></h2><button class="link" @click="go('Websites')">View all<ArrowRight/></button></div>
          <div v-else class="between blockhead filters"><label class="row"><Search/><input v-model="filter" placeholder="Filter by domain or runtime" aria-label="Filter websites"/></label>
            <select v-model="state" aria-label="Filter by status"><option value="All">All statuses</option><option>Running</option><option>Stopped</option></select>
          </div>
          <div class="siterow labels"><span>Website</span><span>Runtime</span><span>Status</span><span>CPU</span><span>Memory</span><span>Last deploy</span></div>
          <div v-for="s in filtered.slice(0,page==='Dashboard'?4:undefined)" :key="s.domain" class="siterow">
            <button class="plain domain" @click="go('Website/'+s.i)"><i class="tile" :style="{color:s.color}"><component :is="marks[s.i%marks.length]"/></i><b>{{s.domain}}</b></button>
            <span>{{s.type}} {{s.version}}</span>
            <span class="status" :class="{off:!s.running}"><i class="dot"></i>{{s.running?'Running':'Stopped'}}</span>
            <span>{{s.running?s.cpu+'%':'—'}}</span><span>{{s.running?s.ram+' MB':'—'}}</span><span>{{s.time}}</span>
            <button class="plain" @click="open('Website actions',s.i)" :aria-label="'Manage '+s.domain"><Ellipsis/></button>
          </div>
          <p class="empty" v-if="!filtered.length">No websites match these filters.</p>
        </section>
        <template v-if="tab==='Overview'">
          <section class="split detail">
            <div class="card">
              <div class="between blockhead"><h2>Production deployment</h2><GitBranch/></div>
              <div class="pad">
                <div class="row identity"><i class="tile" :style="{color:site.color}"><component :is="marks[selected%marks.length]"/></i><div><b>{{site.domain}}</b><p>{{site.running?'Deployed':'Last deployed'}} {{site.time.toLowerCase()}}</p></div></div>
                <div class="facts">
                  <div><p>Source branch</p><b><GitBranch/>{{site.branch}}</b></div>
                  <div><p>Commit</p><b><GitCommitHorizontal/>{{deployments[0][0]}}</b></div>
                  <div><p>Runtime</p><b>{{site.type}} {{site.version}}</b></div>
                  <div><p>Internal port</p><b>{{site.port}}</b></div>
                </div>
                <div class="row"><button @click="selectTab('Runtime')">Manage runtime</button><button @click="selectTab('Logs')">View logs</button></div>
              </div>
            </div>
            <div class="card">
              <div class="blockhead between"><h2>Site health</h2><Activity/></div>
              <button class="simple" v-for="[name,value,target] in [['HTTPS',site.running?'200 OK':'Stopped','Logs'],['SSL certificate','Valid for 68 days','Domains & SSL'],['Last backup','18m ago','Backups'],['IP access','Public','Security']]" :key="name" @click="selectTab(target)"><span>{{name}}</span><b>{{value}}</b><ChevronRight/></button>
            </div>
          </section>
          <section class="metrics">
            <article class="card metric" v-for="([name,icon,value,unit,detail,ink],i) in metrics" :key="name">
              <div><h3 class="row"><component :is="icon"/>{{name}}</h3>
                <strong>{{i===2?'1.8':site.running?(i?site.ram:site.cpu):0}}<span>{{i===1?'MB':unit}}</span></strong>
                <p>{{i===2?'Site files':site.running?'Last hour':'Stopped'}}</p></div>
              <Traffic v-if="site.running||i===2" :mini="i" :color="ink"/>
            </article>
          </section>
        </template>
        <section class="card" v-if="tab==='Deployments'||tab==='Overview'">
          <div class="blockhead between"><h2>{{tab==='Overview'?'Recent deployments':'Deployment history'}}</h2><button v-if="tab==='Overview'" class="link" @click="selectTab('Deployments')">View all<ArrowRight/></button></div>
          <div v-for="([sha,summary,age],i) in deployments.slice(0,tab==='Overview'?2:3)" :key="sha" class="simple deployrow">
            <i class="tile"><GitCommitHorizontal/></i>
            <span>{{summary}}<small>{{site.branch}} · {{sha}}</small></span>
            <b v-if="!i" class="status"><i class="dot"></i>Current</b><time>{{age}}</time>
          </div>
        </section>
        <section class="card" v-if="['Logs','Activity'].includes(tab)">
          <div class="blockhead between"><h2>{{tab==='Activity'?'Server activity':'Website events'}}</h2><Clock3/></div>
          <div v-for="([name,target,time,icon,ink],i) in tab==='Activity'?activity:history" :key="i" class="simple">
            <i class="tile" :style="{color:ink}"><component :is="icon"/></i><span>{{name}}<small>{{sites[target]?.domain||target}}</small></span><time>{{time}}</time>
          </div>
          <div v-if="tab==='Logs'" class="simple"><CircleCheck/><span>Last health check<small>{{site.domain}}</small></span><b>{{site.running?'200 OK':'Stopped'}}</b></div>
        </section>
        <section class="card" v-if="tab==='Runtime'||tab==='Domains & SSL'||tab==='Files'">
          <div class="blockhead between"><h2>{{tab==='Files'?'Project files':tab}}</h2><button v-if="tab==='Runtime'" @click="open(site.running?'Restart':'Start')"><RotateCw/>{{site.running?'Restart':'Start'}}</button></div>
          <template v-if="tab==='Runtime'">
            <div v-for="[key,v] in [['Runtime',site.type+' '+site.version],['Process manager',site.type==='PHP'?'PHP-FPM':site.type==='Docker'?'Docker Compose':'systemd'],['Port',site.port],['Working directory','/home/deploycp-sites/'+site.domain],['State',site.running?'Running':'Stopped']]" :key="key" class="simple"><span>{{key}}</span><b>{{v}}</b></div>
          </template>
          <template v-if="tab==='Domains & SSL'">
            <div class="simple"><Globe/><span>{{site.domain}}<small>Primary domain</small></span><b>HTTPS</b></div>
            <div class="simple"><LockKeyhole/><span>Let's Encrypt<small>Automatic renewal enabled</small></span><b>68 days left</b></div>
          </template>
          <template v-if="tab==='Files'">
            <div class="simple" v-for="(file,i) in ['public','src','README.md','.gitignore']" :key="file"><Folder v-if="i<2"/><FileCode2 v-else/><span>{{file}}</span><small>{{i<2?'Folder':'File'}}</small></div>
          </template>
        </section>
        <section v-if="['Backups','Databases'].includes(page)||['Backups','Databases'].includes(tab)" class="card">
          <div class="blockhead between"><h2>{{archive?'Recovery points':'Connections'}}</h2><component :is="archive?Archive:Database"/></div>
          <button class="simple" v-for="{s,i} in resources" :key="s.domain" @click="go('Website/'+i)">
            <i class="tile" :style="{color:s.color}"><component :is="marks[i%marks.length]"/></i>
            <span>{{s.domain}}<small>{{archive?'Automatic backup':i%2?'PostgreSQL':'MariaDB'}}</small></span><b>{{archive?'18m ago':'Connected'}}</b><ChevronRight/>
          </button>
        </section>
        <template v-if="page==='Settings'&&['General','Appearance'].includes(tab)">
          <form v-if="tab==='General'" class="card formcard" @submit.prevent="save">
            <div><h2>Server identity</h2><p>How this server appears in your workspace.</p></div>
            <div class="fields">
              <label>Server name<input required v-model.trim="hostDraft" :aria-invalid="!!hostError" @input="hostError=''" maxlength="41"/></label>
              <span class="error" role="alert" v-if="hostError">{{hostError}}</span>
              <label>Time zone<select v-model="zoneDraft"><option v-for="t in ['Asia/Kolkata','UTC','Asia/Singapore','Europe/London','America/New_York']" :key="t">{{t}}</option></select></label>
              <div class="row end"><button class="primary" :disabled="hostDraft===host&&zoneDraft===zone">Save changes</button></div>
            </div>
          </form>
          <section class="card formcard">
            <div><h2>Appearance</h2><p>Choose how DeployCP looks for you.</p></div>
            <div class="fields">
              <div>Theme
                <div class="choices">
                  <button v-for="(t,i) in ['Light','Dark','System']" :aria-pressed="theme===t" :key="t" @click="theme=t">
                    <span :class="'mock mock'+i"><i></i><b></b></span>
                    <span class="row"><component :is="[Sun,Moon,Monitor][i]"/>{{t}}<Check class="theme-check" v-if="theme===t"/></span>
                  </button>
                </div>
              </div>
              <div>Accent color
                <div class="row swatches">
                  <button v-for="([name,lightInk,darkInk],i) in tones" :key="name" :title="name" :aria-label="name" :aria-pressed="accent===i" @click="accent=i" :style="{background:dark?lightInk:darkInk}"><Check v-if="accent===i"/></button>
                  <p>{{tones[accent][0]}}</p>
                </div>
              </div>
            </div>
          </section>
          <section class="card" v-if="tab==='Appearance'">
            <button class="simple" @click="go('Dashboard')"><Palette/><span>Preview on dashboard</span><ArrowRight/></button>
          </section>
        </template>
        <section class="card" v-if="tab==='Services'">
          <div class="blockhead between"><h2>System services</h2><small>{{services.filter(s=>s.running).length}} of {{services.length}} running</small></div>
          <div v-for="s in services" :key="s.name" class="simple"><Server/><span>{{s.name}} {{s.version}}<small>{{s.desc}}</small></span>
            <b class="status" :class="{off:!s.running}"><i class="dot"></i>{{s.running?'Running':'Stopped'}}</b>
            <button @click="s.running=!s.running;notify(s.name+(s.running?' started':' stopped')+' in preview')">{{s.running?'Stop':'Start'}}</button>
          </div>
        </section>
        <section class="card" v-if="tab==='Security'||tab==='Firewall'||tab==='Port info'||tab==='Users'">
          <div class="blockhead between"><h2>{{tab}}</h2><ShieldCheck/></div>
          <template v-if="tab==='Security'"><div v-for="[k,v] in page==='Website'?[['IP access','Public'],['Basic authentication','Off'],['SSH access','Restricted'],['Maintenance mode','Off']]:[['Two-factor authentication','Enabled'],['SSH port','7722'],['Fail2ban','Active'],['Panel session timeout','30 min']]" :key="k" class="simple"><span>{{k}}</span><b>{{v}}</b></div></template>
          <template v-if="tab==='Firewall'"><div class="simple" v-for="name in ['SSH · 7722','HTTP · 80','HTTPS · 443']" :key="name"><span>{{name}}<small>TCP · Inbound</small></span><b>Allow</b></div></template>
          <template v-if="tab==='Port info'"><div class="simple" v-for="s in sites" :key="s.domain"><span>{{s.domain}}</span><b>{{s.port}}</b></div></template>
          <div class="simple" v-if="tab==='Users'"><b class="avatar">SP</b><span>Sai Prasad</span><b>Administrator</b></div>
        </section>
      </main>
    </div>
    <dialog ref="dialog" @click.self="close" @cancel="modal=''">
      <div class="popup">
        <div class="between"><h2>{{['Deploy','Start','Stop','Restart'].includes(modal)?modal+' website':modal}}</h2><button class="plain" aria-label="Close" @click="close"><X/></button></div>
        <template v-if="modal==='All sections'">
          <div class="scroll"><button class="simple" v-for="t in sections" :key="t" @click="selectTab(t)"><span>{{t}}</span><Check v-if="t===tab"/></button></div>
        </template>
        <template v-if="modal==='Search'">
          <input placeholder="Search websites and pages" aria-label="Search websites and pages" v-model="query" @keydown.enter="results.length&&go(results[0].link)"/>
          <div class="scroll"><button class="simple" v-for="r in results" :key="r.link" @click="go(r.link)"><component :is="r.icon"/><span>{{r.label}}</span><ChevronRight/></button><p v-if="!results.length">No matches found.</p></div>
        </template>
        <template v-if="modal==='Server details'">
          <div v-for="[k,v] in [['Server',host],['System','Ubuntu 26.04 LTS'],['Memory','32 GB'],['Storage','1.8 TB'],['Time zone',zone]]" :key="k" class="simple"><span>{{k}}</span><b>{{v}}</b></div>
          <button @click="go('Settings')">Server settings <ArrowRight/></button>
        </template>
        <template v-if="modal==='Notifications'">
          <button v-for="([name,n,time,icon],i) in activity.slice(0,4)" :key="i" class="simple" @click="go('Website/'+n+'/Logs')"><component :is="icon"/><span>{{name}}<small>{{sites[n].domain}}</small></span><time>{{time}}</time></button>
        </template>
        <form v-if="modal==='New website'" @submit.prevent="create" class="fields">
          <label>Domain<input v-model="newName" placeholder="app.example.com" :aria-invalid="!!error" aria-describedby="validation" @input="error=''"/></label>
          <span v-if="error" class="error" id="validation" role="alert">{{error}}</span>
          <label>Runtime<select v-model="newType"><option v-for="s in examples" :key="s.type">{{s.type}}</option></select></label>
          <p>Preview only. This website will disappear on reload.</p>
          <div class="row end"><button type="button" @click="close">Cancel</button><button class="primary">Create website</button></div>
        </form>
        <template v-if="modal==='Website actions'">
          <p>{{site.domain}}</p>
          <button class="simple" @click="go('Website/'+selected)"><Globe/>Manage website</button>
          <button class="simple" @click="go('Website/'+selected+'/Logs')"><Braces/>View logs</button>
          <button v-if="site.running" class="simple" @click="modal='Restart'"><RotateCw/>Restart</button>
          <button class="simple" @click="modal=site.running?'Stop':'Start'"><Square v-if="site.running"/><Play v-else/>{{site.running?'Stop':'Start'}} website</button>
        </template>
        <template v-if="['Deploy','Start','Stop','Restart'].includes(modal)">
          <p>{{modal}} {{site.domain}}{{modal==='Deploy'?' from '+site.branch:''}}? This action only affects the preview.</p>
          <div class="row end"><button @click="close">Cancel</button><button class="primary" @click="action(modal)">{{modal}}</button></div>
        </template>
      </div>
    </dialog>
    <div v-if="toast" role="status" class="toast row"><CircleCheck/>{{toast}}<button class="plain" aria-label="Dismiss notification" @click="toast=''"><X/></button></div>
  </div>
</template>
