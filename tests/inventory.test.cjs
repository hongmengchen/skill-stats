const test=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const os=require('node:os')
const path=require('node:path')
const {spawn,spawnSync}=require('node:child_process')
const {createInterface}=require('node:readline')
const manifest=require('../v2/plugin.json')
const root=path.resolve(__dirname,'..')
const binary=path.resolve(process.env.SKILL_STATS_WORKER||path.join(root,'native','dist','skill-stats.exe'))
const timestamp='2026-06-01T10:00:00Z'
const remote='https://demo-user:demo-credential@git.example.invalid/demo-team/demo-private.git'

function fixture(t){
  const home=fs.mkdtempSync(path.join(fs.realpathSync.native(os.tmpdir()),'demo-inventory-'))
  const cleanups=[]
  t.after(async()=>{
    for(const fn of cleanups.reverse())await fn()
    fs.rmSync(home,{recursive:true,force:true,maxRetries:5,retryDelay:50})
  })
  const project=path.join(home,'demo-project')
  fs.mkdirSync(project)
  const env={
    HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,TEMP:home,TMP:home,TMPDIR:home,
    CODEX_HOME:path.join(home,'.codex'),CLAUDE_CONFIG_DIR:path.join(home,'.claude'),
    GEMINI_CLI_HOME:home,XDG_CONFIG_HOME:path.join(home,'.config'),XDG_STATE_HOME:path.join(home,'.state')
  }
  if(process.platform==='win32')env.SystemRoot=process.env.SystemRoot
  function write(rel,data){
    const file=path.join(home,rel)
    fs.mkdirSync(path.dirname(file),{recursive:true})
    fs.writeFileSync(file,typeof data==='string'?data:JSON.stringify(data))
    return file
  }
  function snapshot(){
    return fs.readdirSync(home,{recursive:true}).sort().map(rel=>{
      const file=path.join(home,rel),stat=fs.lstatSync(file)
      return [rel,stat.mtimeMs,stat.isFile()?fs.readFileSync(file,'hex'):null]
    })
  }
  function cli(args,code=0,overrides={}){
    assert.ok(fs.existsSync(binary),'Build the native binary first or set SKILL_STATS_WORKER')
    const result=spawnSync(binary,[...args,'--json'],{
      cwd:project,env:{...env,...overrides},encoding:'utf8',windowsHide:true,timeout:15000
    })
    assert.ifError(result.error)
    assert.equal(result.status,code,result.stderr)
    assert.equal(code?result.stdout:result.stderr,'')
    const text=code?result.stderr:result.stdout
    if(args.includes('inventory')){
      assert.doesNotMatch(text,/demo-inventory-|demo-project|demo-private|demo-credential|demo-session|demo-content|git\.example|https?:|[A-Z]:\\|SKILL\.md/i)
    }
    const data=JSON.parse(text)
    if(code)assert.equal(data.code,code)
    return data
  }
  async function plugin(){
    assert.ok(fs.existsSync(binary),'Build the native binary first or set SKILL_STATS_WORKER')
    const child=spawn(binary,[],{
      cwd:project,env:{...env,HMCK_DISABLE_STATS_INDEX:'1'},stdio:['pipe','pipe','ignore'],windowsHide:true
    })
    const pending=new Map()
    let seq=0
    const rl=createInterface({input:child.stdout})
    let closed=false
    const done=new Promise(resolve=>child.once('close',()=>{closed=true;resolve()}))
    const stop=async()=>{
      for(const job of pending.values())job.reject(new Error('worker stopped'))
      pending.clear()
      rl.close()
      child.stdin.end()
      if(!closed){
        child.kill()
        await done
      }
      child.stdin.destroy()
      child.stdout.destroy()
    }
    cleanups.push(stop)
    rl.on('line',line=>{
      const msg=JSON.parse(line)
      if(msg.action==='copy'){
        child.stdin.write(JSON.stringify({protocol:2,id:msg.id,value:true})+'\n')
        return
      }
      const job=pending.get(msg.id)
      if(!job)return
      pending.delete(msg.id)
      if(msg.error)job.reject(new Error(msg.error))
      else job.resolve(msg.value)
    })
    child.on('close',()=>{
      for(const job of pending.values())job.reject(new Error('worker unavailable'))
      pending.clear()
    })
    for(const key of ['Inventory','InventoryPreview','InventoryDiff','CancelInventory','Scan',
      'LoadSettings','SaveSettings','GetStats','GetHistory','Preview','ResolveSession','CopyText']){
      assert.ok(manifest.methods.includes(key),key)
    }
    return (method,...args)=>new Promise((resolve,reject)=>{
      const id=String(++seq)
      pending.set(id,{resolve,reject})
      child.stdin.write(JSON.stringify({protocol:2,id,method,args})+'\n')
    })
  }
  function history(file){
    const rows=[
      {type:'session_meta',payload:{id:'demo-session',cwd:project}},
      {type:'event_msg',payload:{type:'user_message',message:'demo-content'}},
      {type:'response_item',timestamp,payload:{type:'message',role:'user',content:[
        {text:'<skill><name>demo-use</name><path>'+file+'</path></skill>'}
      ]}}
    ]
    write('.codex/sessions/demo-session.jsonl',rows.map(row=>JSON.stringify(row)).join('\n'))
  }
  return {home,project,write,cli,plugin,snapshot,history}
}

test('CLI scans without logs, filters issues, preserves totals and redacts sources',t=>{
  const {write,cli,snapshot}=fixture(t)
  write('demo-project/.agents/skills/demo-use/SKILL.md','[task](../demo-task/SKILL.md)')
  write('demo-project/.agents/skills/demo-task/SKILL.md','demo-content')
  write('demo-project/skills-lock.json',{version:2,skills:{
    'demo-use':{sourceUrl:remote,skillPath:'skills/demo-use',ref:'demo-private'},
    'demo-task':{sourceUrl:'git@git.example.invalid:demo-team/demo-old.git',skillPath:'skills/demo-task'}
  }})
  write('.agents/.skill-lock.json','{"demo-credential":')
  const before=snapshot()
  const empty=cli(['inventory'])
  assert.deepEqual(empty.items,[])
  assert.ok(empty.diagnostics.includes('source-invalid'))
  const report=cli(['inventory','--project','.'])
  assert.equal(report.schemaVersion,1)
  assert.deepEqual([report.skills,report.copies,report.entrances,report.historical],[2,2,2,0])
  const use=report.items.find(i=>i.name==='demo-use')
  assert.equal(use.scope,'project')
  assert.equal(use.manager,'Skills CLI')
  assert.equal(use.status,'present')
  assert.equal(use.last,null)
  assert.equal(use.entries[0].agent,'共享')
  assert.match(use.sourceId,/^source-[a-f0-9]{24}$/)
  assert.ok(use.issues.includes('reference-cross'))
  const filtered=cli(['inventory','--issues','--project','.'])
  assert.deepEqual(filtered.items,[use])
  assert.equal(filtered.copies,report.copies)
  assert.deepEqual(filtered.diagnostics,report.diagnostics)
  assert.deepEqual(snapshot(),before)
})

test('two agent junctions share one copy and retain both managers',t=>{
  const {home,write,cli,snapshot}=fixture(t)
  const target=path.dirname(write('.config/magpie/library/skills/demo-use/SKILL.md','demo-content'))
  for(const agent of ['.codex','.claude']){
    const dir=path.join(home,agent,'skills')
    fs.mkdirSync(dir,{recursive:true})
    fs.symlinkSync(target,path.join(dir,'demo-use'),process.platform==='win32'?'junction':'dir')
  }
  write('.config/magpie/library.json',{skills:[{
    name:'demo-use',source:{kind:'git',repo:'git@git.example.invalid:demo-team/demo-private.git',path:'skills/demo-use'}
  }]})
  write('.agents/.skill-lock.json',{version:3,skills:{
    'demo-use':{sourceUrl:remote,skillPath:'skills/demo-use/SKILL.md',agents:['codex','claude']}
  }})
  const before=snapshot()
  const report=cli(['inventory','--issues'])
  assert.deepEqual([report.skills,report.copies,report.entrances],[1,1,2])
  const item=report.items[0]
  assert.ok(item.issues.includes('managers'),JSON.stringify(report.items))
  assert.deepEqual(item.managers.sort(),['Magpie','Skills CLI'])
  assert.deepEqual(item.entries.map(e=>e.agent).sort(),['Claude Code','Codex'])
  assert.deepEqual(item.entries.map(e=>e.link),process.platform==='win32'?['junction','junction']:['symlink','symlink'])
  assert.deepEqual(item.sourceIds,[item.sourceId])
  assert.deepEqual(snapshot(),before)
})

test('CLI history and native plugin methods refer to the same session',async t=>{
  const {write,history,cli,plugin,snapshot}=fixture(t)
  const file=write('.codex/skills/demo-use/SKILL.md','demo-content')
  history(file)
  const before=snapshot()
  const report=cli(['inventory'])
  assert.equal(report.historical,1)
  assert.equal(report.items[0].count,1)
  assert.equal(Date.parse(report.items[0].last),Date.parse(timestamp))
  assert.equal(report.items[0].entries[0].agent,'Codex')
  assert.equal(cli(['rank']).Total,1)
  assert.equal(cli(['history','--skill','demo-use']).length,1)
  assert.equal(cli(['preview','--skill','demo-use']).Content,'demo-content')
  const call=await plugin()
  assert.equal((await call('Scan','','')).Sessions,1)
  assert.equal((await call('GetStats',{})).Total,1)
  assert.equal((await call('GetHistory',{},'demo-use')).length,1)
  assert.equal((await call('Preview',{},'demo-use')).Content,'demo-content')
  assert.equal(await call('ResolveSession',{},'demo-use',0),'demo-session')
  assert.equal((await call('Inventory','')).Items[0].Count,1)
  assert.equal(await call('CopyText','demo-content'),true)
  assert.deepEqual(snapshot(),before)
})

test('name-only history stays ambiguous and is never counted twice',t=>{
  const {write,history,cli}=fixture(t)
  write('.codex/skills/demo-use/SKILL.md','demo-content')
  write('demo-project/.codex/skills/demo-use/SKILL.md','demo-content')
  history('demo-hint')
  const report=cli(['inventory','--project','.','--issues'])
  assert.equal(report.historical,1)
  assert.equal(report.items.length,2)
  for(const item of report.items){
    assert.equal(item.ambiguous,true)
    assert.ok(item.issues.includes('ambiguous'))
    assert.equal(item.count,0)
    assert.equal(item.last,null)
  }
})

test('plugin previews by ID without history and compares right against left',async t=>{
  const {project,write,plugin,snapshot}=fixture(t)
  const file=write('.codex/skills/demo-use/SKILL.md','demo-content')
  write('.codex/skills/demo-use/references/demo.txt','left')
  write('.codex/skills/demo-use/demo-old.txt','left')
  write('demo-project/.claude/skills/demo-use/SKILL.md','demo-content')
  write('demo-project/.claude/skills/demo-use/references/demo.txt','right')
  write('demo-project/.claude/skills/demo-use/demo-new.txt','right')
  const before=snapshot()
  const call=await plugin()
  const report=await call('Inventory',project)
  assert.equal(report.Copies,2)
  const left=report.Items.find(i=>i.Scope==='global'),right=report.Items.find(i=>i.Scope==='project')
  assert.equal((await call('InventoryPreview',left.ID)).Content,'demo-content')
  assert.equal((await call('InventoryPreview',file)).Content,'')
  const diff=await call('InventoryDiff',left.ID,right.ID)
  assert.deepEqual(diff.Added,['demo-new.txt'])
  assert.deepEqual(diff.Missing,['demo-old.txt'])
  assert.deepEqual(diff.Changed,['references/demo.txt'])
  assert.equal((await call('InventoryDiff',file,right.ID)).Issues[0].Code,'unavailable')
  await assert.rejects(call('InventoryDiff',left.ID),/invalid request/)
  assert.deepEqual(snapshot(),before)
})

test('a pipelined cancel overtakes ordinary calls and leaves the plugin usable',{timeout:15000},async t=>{
  const {write,plugin}=fixture(t)
  for(let i=0;i<80;i++)write('.codex/skills/demo-'+i+'/SKILL.md','demo-content')
  const call=await plugin()
  assert.equal(await call('CancelInventory'),false)
  const scan=call('Inventory','')
  const queued=call('GetStats',{})
  const cancel=call('CancelInventory')
  assert.equal(await cancel,true)
  assert.equal((await scan).Cancelled,true)
  assert.equal((await queued).Total,0)
  assert.equal((await call('Inventory','')).Copies,80)
  assert.equal(await call('CancelInventory'),false)
})

test('malformed settings and invalid options do not leak input',t=>{
  const {home,write,cli,snapshot}=fixture(t)
  write('.config/hmck/skill-stats/settings.json','{"demo-credential":')
  write('.codex/skills/demo-use/SKILL.md','demo-content')
  const before=snapshot()
  const report=cli(['inventory'])
  assert.ok(report.diagnostics.includes('settings'))
  assert.equal(report.copies,1)
  cli(['inventory','--demo-credential='+remote],2)
  cli(['inventory','--project',home+'\n'+remote],2)
  assert.deepEqual(snapshot(),before)
})
