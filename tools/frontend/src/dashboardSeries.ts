const fields=['cpu_usage','memory_used','disk_used','load_1','load_5','load_15','network_rx_bps','network_tx_bps'] as const
export type Field=typeof fields[number]
type Values=Record<Field,number>
export type Sample=Values & {timestamp:number,cpu_core_usage?:number[],uptime?:string,memory_bytes?:number,memory_total?:number,disk_bytes?:number,disk_free?:number,disk_total?:number}
export type History={points:Sample[],average?:Values,peak?:Values,count:number}
export const windows={Live:300,'1h':3600,'6h':21600,'24h':86400,'7d':604800,'30d':2592000,'90d':7776000}

export function validSample(p:Sample){
 return !!p&&Number.isFinite(p.timestamp)&&p.timestamp>0&&fields.every(k=>Number.isFinite(p[k]))
}

const minute=(t:number)=>Math.floor(t/60)*60
// Both sources arrive in time order. A live minute replaces the corresponding
// stored snapshot so a history refresh cannot count the same reading twice.
function minuteMeans(samples:Sample[]){
 const result:Sample[]=[]
 let count=0
 for(const p of samples){
  const timestamp=minute(p.timestamp)
  const last=result.at(-1)
  if(!last||last.timestamp!==timestamp){
   result.push({...p,timestamp})
   count=1
  }else{
   count++
   for(const k of fields)last[k]+=(p[k]-last[k])/count
  }
 }
 return result
}

export function seriesFor(range:keyof typeof windows,recent:Sample[],history?:History){
 const live=range==='Live'
 const past=live?[]:history?.points??[]
 const end=Math.max(recent.at(-1)?.timestamp??0,past.at(-1)?.timestamp??0)
 const cutoff=end-windows[range]
 const readings=recent.filter(p=>p.timestamp>=cutoff)
 if(live)return {points:readings,readings,end,gap:10}
 const saved=past.filter(p=>p.timestamp>=cutoff)
 // Long windows already contain server-side averages over multiple minutes.
 // Keep that resolution. Cards and peak statistics still update on each event.
 if(saved.length&&history&&history.count>past.length)return {points:saved,readings,end,gap:Infinity}
 const minutes=new Map<number,Sample>()
 for(const p of [...minuteMeans(saved),...minuteMeans(readings)])minutes.set(p.timestamp,p)
 const points=Array.from(minutes.values()).sort((a,b)=>a.timestamp-b.timestamp)
 return {points,readings,end:minute(end),gap:60}
}

export function networkScale(points:Sample[],inbound:boolean,outbound:boolean){
 let max=0
 for(const p of points)max=Math.max(max,inbound?p.network_rx_bps:0,outbound?p.network_tx_bps:0)
 if(max*8>=1e9)return {unit:'Gbps',factor:8/1e9}
 if(max*8>=1e6)return {unit:'Mbps',factor:8/1e6}
 return {unit:'Kbps',factor:8/1e3}
}
