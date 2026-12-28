import { Cpu, MemoryStick, HardDrive, GitBranch, Archive, ShieldCheck, RotateCw, Box, LayoutDashboard, Globe, Container, Database, Settings, Server, Shield, Activity, Layers, Triangle, Hexagon, Waves, Component } from 'lucide-vue-next'

export const navigation = [
  ['Workspace', [['Dashboard',LayoutDashboard],['Websites',Globe],['Docker',Container],['Databases',Database],['Backups',Archive]]],
  ['System', [['Services',Server],['Firewall',Shield],['Activity',Activity],['Settings',Settings]]]
]
export const marks = [Triangle,Layers,Waves,Hexagon,Component]
export const examples=[
  {domain:'moneybloom.co.in',type:'Node.js',version:'24.24',port:3000,branch:'main',time:'2m ago',cpu:4.1,ram:286,color:'var(--mint)',running:true},
  {domain:'api.moneybloom.co.in',type:'Go',version:'1.27',port:3007,branch:'main',time:'32m ago',cpu:2.6,ram:124,color:'var(--blue)',running:true},
  {domain:'docs.moneybloom.co.in',type:'PHP',version:'8.5',port:9000,branch:'main',time:'2h ago',cpu:1.2,ram:82,color:'var(--purple)',running:true},
  {domain:'analytics.moneybloom.co.in',type:'Docker',version:'Compose',port:8010,branch:'stable',time:'5h ago',cpu:2.1,ram:195,color:'var(--orange)',running:true},
  {domain:'staging.moneybloom.co.in',type:'Python',version:'3.14',port:8000,branch:'develop',time:'1d ago',cpu:.9,ram:112,color:'var(--rose)',running:false}
]
export const metrics=[
  ['CPU usage',Cpu,'18.4','%','8 vCPUs','var(--mint)'],
  ['Memory',MemoryStick,'12.6','GB','of 32 GB','var(--purple)'],
  ['Disk usage',HardDrive,'284','GB','of 1.8 TB','var(--blue)']
]
export const events=[
  ['Deployment successful',0,'2m ago',GitBranch,'var(--mint)'],
  ['Backup completed',1,'18m ago',Archive,'var(--blue)'],
  ['SSL certificate renewed',2,'1h ago',ShieldCheck,'var(--purple)'],
  ['Container restarted',3,'3h ago',RotateCw,'var(--orange)'],
  ['Runtime installed','Node.js 24.24','6h ago',Box,'var(--mint)']
]
export const settingsTabs=['General','Appearance','Services','Security','Firewall','Port info','Users','Activity']
export const siteTabs=['Overview','Deployments','Runtime','Domains & SSL','Databases','Files','Backups','Security','Logs']
export const tones = [
  ['Mint','#59dfb2','#08765b'],['Blue','#79b8ff','#1b60c0'],['Violet','#ae97ff','#7243c4'],
  ['Rose','#fc95ae','#bf3560'],['Amber','#ffc768','#995504']
]
export const serviceData=[
  ['Nginx','Web server','1.28'],['PHP-FPM','PHP runtime','8.5'],['MariaDB','Database server','11.8'],
  ['Redis','In-memory storage','8.0'],['Docker','Rootless engine','29.0'],['Fail2ban','Login protection','1.1']
]
