#!/usr/bin/env node
if (require('./plugin.json').protocol === 2) {
 process.env.HMCK_V2_ROOT ||= require('node:path').join(require('node:os').homedir(),'.config','hmck','v2')
}
const {run,usage}=require('./runtime/terminal.cjs')
const {createHash}=require('node:crypto')

// Build the export from a closed set of fields. Never forward display text.
const issueCodes=new Set([
 'settings','home','missing_root','invalid_root','linked_root','limit','permission','cancelled',
 'source-invalid','source-read','source-entry','source-limit','invalid_name',
 'missing','pending','broken','outside','loop','unverified','unavailable',
 'managers','conflict','unknown','alias','potential','multiple-sources','duplicate','ambiguous',
 'truncated','reference-unknown','reference-missing','reference-cross',
 'baseline-conflict','baseline-alias','baseline-different','digest-read','digest-limit','digest-link'
])
function codes(issues){
 return [...new Set((issues||[]).map(i=>issueCodes.has(i.Code)?i.Code:'unknown'))]
}
function safeName(s){
 if(typeof s!=='string'||s.length>64||!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(s))return null
 if(['kube-token','argo-token','npm-token'].includes(s))return s
 if(/[a-z0-9]{32,}/.test(s))return null
 if(/^(?:sk-|glpat-|xox[baprs]-|gh[pousr]-|github-pat-|akia|asia)|(?:^|-)(?:token|secret|password|credential|bearer|api-key)(?:-|$)/.test(s))return null
 return s
}
function opaque(kind,value){
 return kind+'-'+createHash('sha256').update(JSON.stringify(value)).digest('hex').slice(0,24)
}
function count(n){return Number.isSafeInteger(n)&&n>=0?n:0}
function scope(s){return ['global','project','library'].includes(s)?s:'unknown'}
function publicItem(item){
 const id=opaque('copy',item.ID)
 const evidence=item.Sources||[]
 const sources=evidence.filter(s=>s.Repo&&s.Path).map(s=>opaque('source',[s.Repo,s.Path]))
 const sourceIds=[...new Set(sources)].sort()
 const names=[...(item.Manager||'').split('、'),...evidence.map(s=>s.Manager)]
 const managers=[...new Set(names.filter(m=>['Skills CLI','Magpie','Git'].includes(m)))]
 const issues=codes(item.Issues)
 if(item.Ambiguous===true&&!issues.includes('ambiguous'))issues.push('ambiguous')
 const last=typeof item.Last==='string'&&/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(item.Last)?item.Last:null
 return {
  id,name:safeName(item.Name),original:safeName(item.Original),
  sourceId:sourceIds.length===1?sourceIds[0]:opaque('local',id),sourceIds,
  scope:scope(item.Scope),projectId:item.Project?opaque('project',item.Project):null,
  manager:managers.join('、')||'未知',managers,
  status:item.Present===true?'present':'unavailable',
  baseline:item.Baseline==='与安装基线一致'?'match':item.Baseline==='与安装基线不同'?'different':'unverified',
  last,count:count(item.Count),ambiguous:item.Ambiguous===true,
  entries:(item.Entries||[]).map(e=>({
   agent:['Codex','Claude Code','Antigravity','共享'].includes(e.Agent)?e.Agent:'unknown',
   scope:scope(e.Scope),projectId:e.Project?opaque('project',e.Project):null,
   link:['direct','symlink','junction'].includes(e.Link)?e.Link:'unknown'
  })),
  issues
 }
}
async function inventory(call,o){
 // A broken settings file must not prevent the scanner from reporting it.
 const p=await call('LoadSettings','','').catch(()=>({}))
 const scan=await call('Scan',p.Codex||'',p.Claude||'',p.Antigravity||'')
 const report=await call('Inventory',o.project||'')
 const diagnostics=codes(report.Diagnostics)
 if(scan?.Failed)diagnostics.push('history-read')
 if(scan?.Skipped)diagnostics.push('history-skipped')
 return {
  schemaVersion:1,cancelled:report.Cancelled===true,
  skills:count(report.Skills),copies:count(report.Copies),entrances:count(report.Entrances),
  historical:count(report.Historical),diagnostics,
  items:(report.Items||[]).map(publicItem).filter(i=>!o.issues||i.issues.length)
 }
}

async function audit(call,o){
 return call('SecurityAudit',o.project||'')
}

const adapter={
 home:'rank',commands:['rank','history','preview','inventory','audit'],help:'rank | history --skill NAME | preview --skill NAME [--agent codex|claude|antigravity] [--start YYYY-MM-DD] [--end YYYY-MM-DD] | inventory --json [--project DIR] [--issues] | audit --json [--project DIR]',
 hints:'a 全部   c Codex   d Claude Code   g Antigravity   Enter 使用历史   / 搜索',
 keys:{a:'all',c:'codex',d:'claude',g:'antigravity'},
 async connect(){
 const methods=new Map()
 const close=await require('./backend.cjs').start({terminal:true,handle:(k,f)=>methods.set(k,f)})
 return {call:(method,...args)=>methods.get(method)(null,...args),close}
 },
 async query(call,name,o){
 if(name==='inventory')return inventory(call,o)
 if(name==='audit')return audit(call,o)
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
