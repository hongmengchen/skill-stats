#!/usr/bin/env node
const {run,usage}=require('./runtime/terminal.cjs')
const adapter={
 home:'rank',commands:['rank','history'],help:'rank | history --skill NAME [--agent codex|claude] [--start YYYY-MM-DD] [--end YYYY-MM-DD]',
 hints:'a 全部   c Codex   d Claude Code   Enter 使用历史   / 搜索',
 keys:{a:'all',c:'codex',d:'claude'},
 async connect(){
 const methods=new Map()
 const close=await require('./backend.cjs').start({terminal:true,handle:(k,f)=>methods.set(k,f)})
 return {call:(method,...args)=>methods.get(method)(null,...args),close}
 },
 async query(call,name,o){
 const agents={codex:'Codex',claude:'Claude Code','claude code':'Claude Code',all:'','':''}
 const id=(name in agents?name:o.agent||'').toLowerCase()
 if(!Object.hasOwn(agents,id))usage('agent: codex | claude')
 for(const d of [o.start,o.end])if(d&&(!/^\d{4}-\d\d-\d\d$/.test(d)||isNaN(Date.parse(d))||new Date(d).toISOString().slice(0,10)!==d))usage('invalid date')
 if(o.start>o.end)usage('invalid range')
 if(name==='history'&&!o.skill)usage('--skill required')
 const p=await call('LoadSettings','','')
 await call('Scan',p.Codex,p.Claude)
 const f={Project:o.project||'',Agent:agents[id],Start:o.start||'',End:o.end||''}
 if(name==='history')return call('GetHistory',f,o.skill)
 const data=await call('GetStats',f)
 if(o.search)data.Ranks=data.Ranks.filter(x=>x.Skill.toLowerCase().includes(o.search.toLowerCase()))
 return data
 },
 rows(name,data,o){
 if(name==='history')return data.map(value=>({value,label:[value.At,value.Agent,value.Project,value.Source].join('  ')}))
 return data.Ranks.map(x=>({label:String(x.Count).padStart(5)+'   '+x.Skill.padEnd(28)+'  '+x.Last,next:'history',opts:{skill:x.Skill,agent:name==='rank'?o.agent:name}}))
 }
}
if(require.main===module)run(__dirname,adapter)
module.exports=adapter
