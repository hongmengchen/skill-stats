const test=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const os=require('node:os')
const path=require('node:path')
const {spawnSync}=require('node:child_process')
const adapter=require('../cli.cjs')
const manifest=require('../plugin.json')
const root=path.resolve(__dirname,'..')
const worker=path.resolve(process.env.SKILL_STATS_WORKER||path.join(root,'stats-worker.exe'))
const timestamp='2026-06-01T10:00:00Z'
const remote='https://demo-user:demo-credential@git.example.invalid/demo-team/demo-private.git'

function fixture(t){
  const home=fs.mkdtempSync(path.join(fs.realpathSync.native(os.tmpdir()),'demo-inventory-'))
  t.after(()=>fs.rmSync(home,{recursive:true,force:true,maxRetries:3}))
  const project=path.join(home,'demo-project')
  fs.mkdirSync(project)
  // Do not inherit any real agent, XDG, Node preload or profile settings.
  const env={
    HOME:home,USERPROFILE:home,APPDATA:home,LOCALAPPDATA:home,TEMP:home,TMP:home,TMPDIR:home,
    CODEX_HOME:path.join(home,'.codex'),CLAUDE_CONFIG_DIR:path.join(home,'.claude'),
    GEMINI_CLI_HOME:home,XDG_CONFIG_HOME:path.join(home,'.config'),XDG_STATE_HOME:path.join(home,'.state'),
    SKILL_STATS_WORKER:worker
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
    const result=spawnSync(process.execPath,[path.join(root,'cli.cjs'),...args,'--json'],{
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
    assert.ok(fs.existsSync(worker),'Build the plugin worker first or set SKILL_STATS_WORKER')
    const methods=new Map()
    // Only the worker launched here receives this disposable profile.
    const original=process.env
    try{
      process.env=env
      const close=await require('../backend.cjs').start({terminal:true,handle:(key,fn)=>methods.set(key,fn)})
      t.after(close)
    }finally{process.env=original}
    for(const key of ['Inventory','InventoryPreview','InventoryDiff','CancelInventory','Scan',
      'LoadSettings','SaveSettings','GetStats','GetHistory','Preview','ResolveSession']){
      assert.ok(manifest.methods.includes(key)&&methods.has(key),key)
    }
    return (key,...args)=>methods.get(key)(null,...args)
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

test('CLI history and legacy plugin methods still refer to the same session',async t=>{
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

test('malformed settings, invalid options and worker failures do not leak input',t=>{
  const {home,write,cli,snapshot}=fixture(t)
  write('.config/hmck/skill-stats/settings.json','{"demo-credential":')
  write('.codex/skills/demo-use/SKILL.md','demo-content')
  const before=snapshot()
  const report=cli(['inventory'])
  assert.ok(report.diagnostics.includes('settings'))
  assert.equal(report.copies,1)
  cli(['inventory','--demo-credential='+remote],2)
  cli(['inventory','--project',home+'\n'+remote],2)
  cli(['inventory'],1,{SKILL_STATS_WORKER:path.join(home,'demo-credential.exe')})
  assert.deepEqual(snapshot(),before)
})

test('allowlist handles null arrays, untrusted fields, ambiguous history and multiple managers',async()=>{
  const fake={
    ID:remote,Project:remote,Directory:remote,Name:'git.example.invalid',Original:'sk-demo-credential',
    SafeSource:remote,Scope:remote,Last:remote,Baseline:remote,Count:remote,Manager:'Skills CLI、Magpie、demo-private',
    Entries:[{Agent:remote,Scope:remote,Path:remote}],Sources:[{Repo:remote,Path:remote,Manager:remote}],
    Issues:[{Code:'managers',Message:remote},{Code:'reference-cross',Message:remote},{Code:remote}]
  }
  const call=async key=>key==='Inventory'?{
    Items:[fake,{ID:'demo-2',Name:'demo-use',Ambiguous:true,Entries:null,Sources:null,Issues:null}],
    Diagnostics:null
  }:{}
  const report=await adapter.query(call,'inventory',{issues:true})
  assert.doesNotMatch(JSON.stringify(report),/git\.example|demo-private|demo-credential|https:/)
  assert.deepEqual(report.items[0].managers,['Skills CLI','Magpie'])
  assert.equal(report.items[0].manager,'Skills CLI、Magpie')
  assert.deepEqual(report.items[0].issues,['managers','reference-cross','unknown'])
  assert.deepEqual(report.items[1].issues,['ambiguous'])
  assert.deepEqual(report.items[1].entries,[])
})
