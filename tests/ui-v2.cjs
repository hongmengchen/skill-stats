// node tests/ui-v2.cjs with Playwright and SKILL_STATS_WORKER set.
// Only the Rust transport, clipboard and updater are simulated.
const assert = require('node:assert/strict')
const {spawn, spawnSync} = require('node:child_process')
const {once} = require('node:events')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const {createInterface} = require('node:readline')
const {chromium} = require('playwright')
const manifest = require('../v2/plugin.json')
const root = path.resolve(__dirname, '..')

function connect(home, env) {
  const worker = spawn(path.join(home, manifest.entries.service.file), [], {
    env, cwd:home, windowsHide:true, stdio:['pipe','pipe','pipe']
  })
  const pending = new Map()
  let serial = 0
  const closed = once(worker, 'close')
  worker.on('close', () => {
    for (const {reject} of pending.values()) reject(Error('worker stopped'))
    pending.clear()
  })
  createInterface({input:worker.stdout}).on('line', line => {
    const response = JSON.parse(line)
    const {id, value, error} = response
    assert.deepEqual(Object.keys(response).sort(), error ? ['error','id','value'] : ['id','value'])
    assert.ok(pending.has(id))
    const job = pending.get(id)
    pending.delete(id)
    if (error) job.reject(Error(error))
    else job.resolve(value)
  })
  function invoke(method,...args) {
    return new Promise((resolve,reject) => {
      const id = String(++serial)
      pending.set(id, {resolve,reject})
      worker.stdin.write(JSON.stringify({id,method,args})+'\n')
    })
  }
  async function stop() {
    worker.stdin.end()
    const timer = setTimeout(()=>worker.kill(),3000)
    try { assert.deepEqual(await closed,[0,null]) }
    finally { clearTimeout(timer) }
  }
  return {invoke,stop}
}

async function verify(home) {
  const profile = path.join(home,'profile')
  const project = path.join(home,'项目 demo')
  const source = path.join(home,'.codex')
  const file = path.join(source,'skills','example','SKILL.md')
  const env = {
    HOME:home, USERPROFILE:home, LOCALAPPDATA:home, APPDATA:home, TEMP:home, TMP:home, TMPDIR:home,
    CODEX_HOME:source, CLAUDE_CONFIG_DIR:path.join(home,'.claude'), GEMINI_CLI_HOME:home,
    XDG_CONFIG_HOME:home, XDG_STATE_HOME:home, HMCK_V2_ROOT:profile, SystemRoot:process.env.SystemRoot
  }
  fs.mkdirSync(project)
  fs.mkdirSync(path.dirname(file),{recursive:true})
  fs.writeFileSync(file,'# 示例技能\n只读预览')
  fs.mkdirSync(path.join(source,'sessions'))
  const record = {timestamp:new Date().toISOString(), type:'response_item',payload:{
    type:'message', role:'user', content:[{text:'<skill><name>example</name><path>'+file+'</path></skill>'}]}}
  const data = [{type:'session_meta',payload:{id:'demo-session',cwd:project}},record,record]
  fs.writeFileSync(path.join(source,'sessions','sample.jsonl'),data.map(row=>JSON.stringify(row)).join('\n'))
  const worker = process.env.SKILL_STATS_WORKER || path.join(root,'stats-worker.exe')
  fs.copyFileSync(worker,path.join(home,'stats-worker.exe'))
  for (const rel of ['cli.cjs','backend.cjs','runtime/terminal.cjs']) {
    fs.mkdirSync(path.dirname(path.join(home,rel)),{recursive:true})
    fs.copyFileSync(path.join(root,rel),path.join(home,rel))
  }
  fs.copyFileSync(path.join(root,'v2/plugin.json'),path.join(home,'plugin.json'))
  fs.cpSync(path.join(root,'web'),path.join(home,'ui'),{recursive:true})
  function cli(...args) {
    const result = spawnSync(process.execPath,['cli.cjs',...args,'--json'],{
      cwd:home, env, windowsHide:true, encoding:'utf8', timeout:15000
    })
    assert.ifError(result.error)
    assert.equal(result.status,0,result.stderr)
    return JSON.parse(result.stdout)
  }
  assert.deepEqual(cli('--version'),{id:manifest.id,version:manifest.version})
  assert.equal(cli('rank','--project',project).Total,1)
  assert.equal(cli('history','--skill','example').length,1)
  assert.ok(!fs.existsSync(profile),'CLI must not create the profile')
  const {invoke,stop} = connect(home,env)
  let browser
  try {
    assert.deepEqual(await invoke('$hello'),{protocol:2,id:'skill-stats'})
    await assert.rejects(invoke('$update'),/invalid request/)
    await assert.rejects(invoke('SaveSettings',null),/invalid request/)
    assert.equal(await invoke('CancelInventory'),false)
    assert.equal(await invoke('CancelScan'),false)
    browser = await chromium.launch({headless:true,executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH})
    const page = await browser.newPage({viewport:{width:1150,height:780}})
    page.setDefaultTimeout(12000)
    const errors = [], updates = [], calls = []
    page.on('pageerror',err=>errors.push(err.message))
    await page.route('**/*',route=>{
      const url = new URL(route.request().url())
      if (url.origin==='https://demo.invalid' && /^\/ui\/[\w-]+\.(?:html|css|m?js|png|svg)$/.test(url.pathname)) {
        return route.fulfill({path:path.join(home,url.pathname)})
      }
      errors.push('Unexpected request: '+url.href)
      return route.abort()
    })
    let holdScan = false, held
    await page.exposeFunction('invokeNative',async(method,...args)=>{
      calls.push(method)
      if (method==='$update') {
        updates.push(args)
        return '测试宿主已检查'
      }
      assert.ok(manifest.methods.includes(method),method)
      if (method==='LoadSettings') assert.deepEqual(args,['',''])
      // Deliver Scan and CancelScan together, independently of browser timing.
      if (method==='Scan' && holdScan) {
        holdScan=false
        return new Promise((resolve,reject)=>{ held={args,resolve,reject} })
      }
      if (method==='CancelScan' && held) {
        invoke('Scan',...held.args).then(held.resolve,held.reject)
        held=null
      }
      return invoke(method,...args)
    })
    await page.addInitScript(()=>{
      window.__TAURI_INTERNALS__={}
      const handlers = {}
      window.desk = {invoke:window.invokeNative,on:(key,callback)=>{handlers[key]=callback}}
      window.emitProject = project=>handlers.project({project})
      Object.defineProperty(navigator,'clipboard',{value:{writeText:async value=>{window.copied=value}}})
      localStorage.setItem('cx','legacy')
      localStorage.setItem('cc','legacy')
    })
    await page.goto('https://demo.invalid/'+manifest.entries.gui)
    await page.locator('#history .entry').waitFor()
    assert.equal(await page.innerText('#total'),'1')
    assert.equal(await invoke('ResolveSession',{},'example',0),'demo-session')
    await page.click('#preview')
    await page.locator('#rendered h1').waitFor()
    assert.equal(await page.innerText('#rendered h1'),'示例技能')
    await page.click('#copy-markdown')
    assert.equal(await page.evaluate(()=>window.copied),'# 示例技能\n只读预览')
    await page.click('#close-preview')
    await page.evaluate(p=>window.emitProject(p),home)
    await page.waitForFunction(()=>document.querySelector('#total').textContent==='0')
    await page.evaluate(p=>window.emitProject(p),project)
    await page.locator('#history .entry').waitFor()
    await page.click('#settings')
    await page.fill('#cx',source)
    await page.selectOption('#theme','dark')
    await page.click('#check')
    assert.match(await page.innerText('#updateStatus'),/未保存/)
    assert.equal(updates.length,0)
    await page.click('#paths .primary')
    await page.waitForFunction(()=>document.documentElement.dataset.theme==='dark' && !document.querySelector('#refresh').disabled)
    assert.equal(JSON.parse(fs.readFileSync(path.join(profile,'skill-stats/settings.json'),'utf8')).Codex,source)
    await page.click('#settings')
    await page.click('#check')
    await page.waitForFunction(()=>document.querySelector('#updateStatus').textContent==='测试宿主已检查')
    assert.deepEqual(updates,[[]])
    await page.click('#cancel')
    const extra = path.join(source,'sessions','extra.jsonl')
    fs.writeFileSync(extra,'{}\n'.repeat(250000))
    holdScan=true
    await page.click('#refresh')
    await page.click('#cancel-scan')
    await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已取消'))
    assert.equal(await page.innerText('#total'),'1')
    fs.unlinkSync(extra)
    await page.click('#refresh')
    await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已扫描'))
    await page.click('#inventory-tab')
    await page.locator('.installation-row').first().waitFor()
    assert.equal(await page.innerText('#inv-copies'),'1')
    assert.ok(calls.includes('CancelScan') && calls.includes('Preview') && calls.includes('GetHistory'))
    assert.deepEqual(errors,[])
    assert.ok(!fs.existsSync(path.join(home,'.config','hmck')))
  } finally {
    try { if(browser) await browser.close() }
    finally { await stop() }
  }
}

const home = fs.mkdtempSync(path.join(fs.realpathSync.native(os.tmpdir()),'skill-v2-'))
verify(home).then(()=>console.log('Skill Stats v2 UI, native worker, plugin manifest and CLI passed'))
  .catch(err=>{console.error(err);process.exitCode=1})
  .finally(()=>fs.rmSync(home,{recursive:true,force:true,maxRetries:3}))
