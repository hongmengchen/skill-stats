#!/usr/bin/env node
const {run,usage}=require('./runtime/terminal.cjs')
const adapter={
 home:'rank',commands:['rank','history','preview'],help:'rank | history --skill NAME | preview --skill NAME [--agent codex|claude|antigravity] [--start YYYY-MM-DD] [--end YYYY-MM-DD]',
 hints:'a 全部   c Codex   d Claude Code   g Antigravity   Enter 使用历史   / 搜索',
 keys:{a:'all',c:'codex',d:'claude',g:'antigravity'},
 async connect(){
 const methods=new Map()
 const close=await require('./backend.cjs').start({terminal:true,handle:(k,f)=>methods.set(k,f)})
 return {call:(method,...args)=>methods.get(method)(null,...args),close}
 },
 async query(call,name,o){
 const agents={antigravity:'Antigravity',codex:'Codex',claude:'Claude Code','claude code':'Claude Code',all:'','':''}
 const id=(name in agents?name:o.agent||'').toLowerCase()
 if(!Object.hasOwn(agents,id))usage('agent: codex | claude | antigravity')
 for(const d of [o.start,o.end])if(d&&(!/^\d{4}-\d\d-\d\d$/.test(d)||isNaN(Date.parse(d))||new Date(d).toISOString().slice(0,10)!==d))usage('invalid date')
 if(o.start>o.end)usage('invalid range')
 if((name==='history'||name==='preview')&&!o.skill)usage('--skill required')
 const p=await call('LoadSettings','','')
 const report=await call('Scan',p.Codex,p.Claude,p.Antigravity||'')
 if(report?.Failed)console.error('读取失败 '+report.Failed+' 项，请检查日志或压缩文件后重新扫描。')
 const f={Project:o.project||'',Agent:agents[id],Start:o.start||'',End:o.end||''}
 if(name==='preview')return call('Preview',f,o.skill)
 if(name==='history')return call('GetHistory',f,o.skill)
 const data=await call('GetStats',f)
 if(o.search)data.Ranks=data.Ranks.filter(x=>x.Skill.toLowerCase().includes(o.search.toLowerCase()))
 return data
 },
 rows(name,data,o){
 if(name==='preview')return (data.Directory?[data.ByName?'按名称匹配 · '+data.Directory:data.Directory,...data.Content.split('\n'),...(data.Truncated?['… 仅显示前 256 KiB']:[])]:['未找到可读取的 SKILL.md']).map(label=>({label,value:label}))
 if(name==='history')return [{label:'查看 SKILL.md · '+o.skill,next:'preview',opts:o},...data.map(value=>({value,label:[value.Title,value.Project,value.At,value.Agent,value.Source].join('  ')}))]
 return data.Ranks.map(x=>({label:String(x.Count).padStart(5)+'   '+x.Skill.padEnd(28)+'  '+x.Last,next:'history',opts:{skill:x.Skill,agent:name==='rank'?o.agent:name}}))
 }
}
if(require.main===module)run(__dirname,adapter)
module.exports=adapter
