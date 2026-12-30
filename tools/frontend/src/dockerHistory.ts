import {init} from './charts'
import {timeZone} from './timezone'

type Sample={At:string,CPU:number,Memory:number}
export function renderHistory(container:HTMLElement, samples:Sample[]){
 const clock=new Intl.DateTimeFormat(undefined,{timeZone,hour:'2-digit',minute:'2-digit',hourCycle:'h23'})
 const charts:ReturnType<typeof init>[]=[]
 const resize=new ResizeObserver(()=>charts.forEach(chart=>{if(chart.getDom().clientWidth)chart.resize()}))
 for(const key of ['CPU','Memory'] as const){
   if(!samples.length)break
   const unit=key==='CPU'?'%':' MiB'
   const label=document.createElement('p'),el=document.createElement('div')
   const values=samples.map(s=>s[key])
   label.textContent=key+' · '+values.at(-1)!.toFixed(1)+unit+' last · peak '+Math.max(...values).toFixed(1)+unit
   el.className='pm-chart'
   container.append(label,el)
   const chart=init(el)
   charts.push(chart)
   const css=getComputedStyle(el)
   chart.setOption({
    animation:false,textStyle:{fontFamily:css.fontFamily},color:[css.getPropertyValue('--accent').trim()],
    grid:{top:10,left:6,right:14,bottom:4,containLabel:true},
    tooltip:{trigger:'axis',confine:true,renderMode:'richText',valueFormatter:(v:number)=>v.toFixed(1)+unit},
    xAxis:{type:'time',splitLine:{show:false},
      axisPointer:{label:{formatter:(p:{value:number})=>new Date(p.value).toLocaleString(undefined,{timeZone})}},
      axisLabel:{color:css.getPropertyValue('--muted'),hideOverlap:true,formatter:(v:number)=>clock.format(v)}},
    yAxis:{type:'value',axisLabel:{color:css.getPropertyValue('--muted')},splitLine:{lineStyle:{color:css.getPropertyValue('--line')}}},
    series:[{name:key,type:'line',showSymbol:values.length===1,areaStyle:{opacity:.09},data:samples.map(s=>[Date.parse(s.At),s[key]])}]
   })
   resize.observe(el)
 }
 return ()=>{resize.disconnect();charts.forEach(chart=>chart.dispose())}
}
