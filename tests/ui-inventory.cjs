// Run with a local Playwright installation: node tests/ui-inventory.cjs [--screenshots]
// Optional --worker uses a temporary profile with the compiled plugin.
const assert = require('node:assert/strict')
const path = require('node:path')
const {chromium} = require('playwright')

function fixtures() {
  const project = 'C:/work/demo-app'
  const use = 'demo-use'
  function item(ID, Name, repo, Manager, agents, date, Issues = null) {
    const Original = Name.replace('-team','')
    const Project = Manager === 'Skills CLI' ? project : ''
    const Scope = Project ? 'project' : Manager === 'Git' ? 'library' : 'global'
    const home = Project || 'C:/demo'
    const Directory = (Manager === 'Git' ? 'C:/work/demo-tools/skills/' :
      Manager === 'Magpie' ? 'C:/demo/.config/magpie/library/skills/' : home + '/.agents/skills/') + Name
    const Repo = 'git.example.invalid/demo/' + repo
    const Path = 'skills/' + Original
    const Origin = Manager === 'Git' ? '.git/config' : Project ? 'skills-lock.json' : 'library.json'
    const Entries = agents.map(Agent => ({Agent, Scope, Project,
      Path:home + '/' + ({'Claude Code':'.claude',Codex:'.codex',Antigravity:'.gemini'})[Agent] + '/skills/' + Name}))
    return {ID, Name, Original, Directory, Project, Scope, Manager, Present:true, Entries, Issues,
      Maintenance:Manager === 'Git' ? Directory : '', Distribution:Repo+' / '+Path, SafeSource:'来源 4bdc123a80 · 9ab48926ac',
      Count:date ? 12 : 0, Last:date ? '2026-12-' + date + 'T09:35:00+08:00' : '', Baseline:'未核验',
      Sources:[{Manager, Repo, Path, Ref:'main', Commit:'f83a1bc29d4a', Kind:'git', Origin}]}
  }
  const Items = [
    item('team', 'demo-use-team', 'team-skills', 'Magpie', ['Codex','Claude Code'], '11', [
      {Code:'reference-cross',Message:'../demo-task/SKILL.md 指向另一来源，请核对旧副本。'},
      {Code:'alias',Message:'安装名与原名不同，请检查套件内的相对引用。'}]),
    item('task','demo-task-team','team-skills','Magpie',['Codex'], '10', [{Code:'alias',Message:'安装名与原名不同，请检查套件内的相对引用。'}]),
    item('notes','demo-notes','team-skills','Magpie',['Claude Code'], ''),
    item('public',use,'open-skills','Skills CLI',['Codex'],'08',[{Code:'multiple-sources',Message:'同名技能存在不同来源，请确认当前入口。'}]),
    item('old','demo-task','open-skills','Skills CLI',['Codex','Antigravity'],'06'),
    item('review','demo-review','open-skills','Skills CLI',['Codex'],''),
    item('git',use,'open-skills','Git',[],''),
    item('test','demo-test','demo-tools','Git',[],''),
    item('local','demo-local','demo-tools','未知',[],'')
  ]
  Object.assign(Items.at(-1), {Sources:null,Entries:null,Distribution:'',Present:false,Issues:[{Code:'missing',Message:'文件不完整，请核对本机文件。'}]})
  Items[3].Ambiguous = true
  Object.assign(Items[0].Sources[0], {Dir:'C:/work/demo-team/skills/demo-use',From:'demo-use',Agents:'Codex, Claude Code, Antigravity'})
  const report = {Skills:7,Copies:8,Entrances:8,Historical:10,Items,Diagnostics:null}
  return {project, report, prefs:{Theme:'light',Codex:'C:/demo/.codex',Claude:'',Antigravity:'',Projects:project,Repositories:'',Magpie:''}}
}

// The two transports have the same method payloads. Keep all fixtures inside the isolated context.
function host({data,desk}) {
  const {report,prefs,project} = data
  const now = new Date().toISOString()
  const calls = []
  const state = window.mock = {calls,report,mode:'normal',prefs}
  let cancel
  const invoke = async (method,...args) => {
    calls.push([method,...args])
    switch (method) {
      case 'SessionsAvailable':return false
      case 'Version':return '0.7.0'
      case 'CopyText':state.copied=args[0];return
      case 'LoadSettings':
        if (state.mode==='broken') throw Error('private-settings-error')
        return state.prefs
      case 'SaveSettings':state.prefs=args[0];return
      case 'Scan':return {Missing:null,Failed:0,Skipped:0,Sessions:2}
      case 'GetStats':return state.mode==='fresh' ? {Total:0,Days:0,Ranks:null} : {Total:5,Days:1,Ranks:['demo-use','demo-notes','demo-removed'].map((Skill,i)=>({
        Skill,Last:now,Count:i?1:3,Codex:i?1:3,Claude:0,Antigravity:0,Sessions:1
      }))}
      case 'GetHistory':return [{Agent:'Codex',At:now,Title:'Demo session',Project:project,SessionGroup:1}]
      case 'Preview':return {Directory:'demo',Content:'# demo-use'}
      case 'Inventory':
        if (state.mode==='hold') return new Promise(resolve=>{cancel=resolve})
        if (state.mode==='error') throw Error('private-error')
        if (state.mode==='empty') return {Items:null, Diagnostics:null, Historical:3}
        if (state.mode==='diagnostics') return {...report,Diagnostics:[
          {Code:'permission',Message:'权限不足，请检查目录。'}, {Code:'source-invalid',Message:'来源配置损坏，请检查格式。'}]}
        return report
      case 'CancelInventory':cancel({Cancelled:true});return true
      case 'InventoryPreview': {
        const item = report.Items.find(i=>i.ID===args[0])
        if (!item?.Present) throw Error('unknown id')
        const team = item.ID==='team'
        const Content = [
          '---','name: '+item.Name,'description: '+ (team?'使用团队任务模板创建任务。':'创建并跟踪项目任务。'),
          '---','','# '+item.Name,'','## 创建任务','',
          '1. 读取 [任务指南](../demo-task/SKILL.md)。',
          team?'2. 根据团队约定填写负责人和优先级。':'2. 填写任务标题和说明。',
          '3. 确认任务范围后再保存。','','## 参考资料','',
          team?'[团队规范](references/team.md)':'[示例](references/example.md)'
        ].join('\n')
        return {Directory:item.Directory,Content:item.ID==='notes'?'<img src="https://git.example.invalid/pixel">':Content}
      }
      case 'InventoryDiff':return args[1]==='git' ? {Added:null,Missing:null,Changed:null,Issues:[{Code:'unavailable',Message:'实例不可用，请刷新技能库。'}]} :
        {Added:['references/example.md'],Missing:['references/team.md'],Changed:['SKILL.md','scripts/create.js'],Issues:null}
      default: throw Error('Unexpected method '+method)
    }
  }
  if (desk) window.desk = {invoke,on:(event,fn)=>{state[event]=fn}}
  else window.byName = (name,...args)=>invoke(name.split('.').at(-1),...args)
}

async function verify(browser,desk) {
  const page = await browser.newPage({viewport:{width:1392,height:1112},deviceScaleFactor:1.5,timezoneId:'Asia/Shanghai',colorScheme:'light'})
  const errors = []
  page.on('pageerror',e=>errors.push(e.message))
  page.setDefaultTimeout(4500)
  await page.route('**/*',route=>{
    const url = new URL(route.request().url())
    if (url.origin==='https://demo.invalid') {
      if (url.pathname==='/wails/runtime.js' && !desk) return route.fulfill({
        contentType:'application/javascript',body:'export const Call={ByName:window.byName}'})
      if (/^\/[\w-]+\.(?:html|css|m?js|png|svg)$/.test(url.pathname)) return route.fulfill({
        path:path.join(__dirname,'../web',url.pathname.slice(1))})
    }
    errors.push('Unexpected URL: '+url.href)
    return route.abort()
  })
  await page.addInitScript(host,{data:fixtures(),desk})
  await page.goto('https://demo.invalid/index.html')
  const click = selector=>page.locator(selector).click()
  const text = selector=>page.locator(selector).innerText()
  const calls = name=>page.evaluate(n=>mock.calls.filter(c=>c[0]===n),name)
  const rows = page.locator('.installation-row')
  const count = async n=>assert.equal(await rows.count(),n)
  const shot = async name=>{
    if (!process.argv.includes('--screenshots')) return
    await page.mouse.move(0,0)
    await page.screenshot({path:path.join(__dirname,'../docs/inventory'+name+'.png'),animations:'disabled'})
  }
  await page.waitForSelector('#history .entry')
  assert.equal(await page.isVisible('#inventory'),false)
  assert.equal((await calls('Inventory')).length,0)
  await click('#preview')
  assert.equal(await text('#markdown'),'# demo-use')
  await click('#close-preview')
  await page.fill('#project','demo-relative')
  await click('#inventory-tab')
  await rows.first().waitFor()
  assert.deepEqual(await calls('Inventory'),[['Inventory','']])
  assert.equal(await text('#inv-copies'),'8')
  assert.equal(await text('#inv-entrances'),'8')
  assert.equal(await text('#inv-historical'),'10')
  await count(9)
  assert.match(await text('#facts'),/跨来源|指向另一来源/)
  assert.match(await text('#facts'),/library\.json/)
  assert.match(await text('#facts'),/Claude Code/)
  assert.match(await text('#facts'),/09:35 · 远端未检查/)
  assert.match(await text('#facts'),/实际入口 · 2/)
  assert.match(await text('.record'),/声明目录.*demo-team.*From.*demo-use（仅作线索）.*声明的 Agent.*Codex, Claude Code, Antigravity/s)
  assert.equal((await calls('InventoryPreview')).length,0)
  assert.equal((await calls('InventoryDiff')).length,0)
  await click('#usage-tab')
  await page.fill('#project','')
  await click('#inventory-tab')
  if (desk) await shot('')
  if (!desk) {
    await click('#settings')
    assert.ok(await page.isVisible('#theme'))
    await page.selectOption('#theme','dark')
    await click('#paths .primary')
    await rows.first().waitFor()
    assert.equal(await page.getAttribute('html','data-theme'),'dark')
    await page.setViewportSize({width:1150,height:800})
    await page.fill('#lookup','demo-use')
    await rows.last().click()
    await shot('-dark')
    assert.deepEqual(errors,[])
    await page.close()
    return
  }

  const action = name=>page.locator('#facts').getByRole('button',{name}).click()
  await page.setViewportSize({width:1240,height:900})
  await action('对比副本')
  await page.waitForSelector('#differences .Changed')
  assert.deepEqual(await calls('InventoryDiff'),[['InventoryDiff','team','public']])
  assert.match(await text('#differences'),/新增.*references\/example.md/s)
  assert.match(await text('#differences'),/缺失.*references\/team.md/s)
  assert.match(await text('#left-doc'),/demo-use-team/)
  assert.match(await text('#right-doc'),/demo-use\n/)
  await shot('-compare')
  await page.selectOption('#other-copy','git')
  assert.match(await text('#differences'),/实例不可用/)
  await click('#close-compare')
  await action('复制脱敏来源')
  assert.equal(await page.evaluate(()=>mock.copied),fixtures().report.Items[0].SafeSource)

  await page.fill('#lookup','TEAM-SKILLS')
  await count(3)
  await page.selectOption('#agent-filter','Claude Code')
  await count(2)
  await page.selectOption('#agent-filter','Antigravity')
  await count(0)
  await page.selectOption('#agent-filter','Claude Code')
  await click('#issues-only')
  await count(1)
  await page.selectOption('#manager-filter','Git')
  await count(0)
  await click('#reset-filters')
  await page.selectOption('#scope-filter','C:/work/demo-app')
  await count(3)
  await page.selectOption('#scope-filter','global')
  await count(4)
  await page.selectOption('#scope-filter','library')
  await count(2)
  assert.match(await text('#facts'),/C:\/work\/demo-tools/)
  await click('#reset-filters')
  await page.fill('#lookup','demo-use')
  await count(3)
  await page.fill('#lookup','demo-use-team')
  await count(1)
  await page.fill('#lookup','demo-local')
  assert.doesNotMatch(await text('.record'),/声明目录|From|声明的 Agent/)
  assert.equal(await page.locator('#facts button').count(),1)
  assert.match(await text('#facts'),/文件不完整/)
  await click('#usage-tab')
  await page.fill('#project','C:/work/demo-app')
  await click('#locate')
  await count(3)
  assert.match(await text('#inv-empty'),/选择/)
  assert.deepEqual((await calls('Inventory')).at(-1),['Inventory','C:/work/demo-app'])
  await rows.nth(1).click()
  assert.match(await text('#facts'),/归属不确定/)
  await click('#usage-tab')
  await page.locator('#ranking .row').filter({hasText:'demo-notes'}).click()
  await click('#locate')
  await count(1)
  assert.match(await text('#facts'),/暂无可识别记录/)
  await action('预览 SKILL.md')
  assert.match(await text('#markdown'),/<img src/)
  assert.equal(await page.locator('#reader img').count(),0)
  assert.deepEqual((await calls('InventoryPreview')).at(-1),['InventoryPreview','notes'])
  await page.keyboard.press('Escape')
  await click('#usage-tab')
  await page.locator('#ranking .row').filter({hasText:'demo-removed'}).click()
  await click('#locate')
  assert.match(await text('#inv-empty'),/未匹配/)
  await click('#reset-filters')

  const scan = async mode=>{
    await page.evaluate(mode=>{mock.mode=mode},mode)
    await click('#refresh')
  }
  await scan('hold')
  assert.ok(await page.isDisabled('#settings'))
  await click('#cancel-scan')
  await page.waitForSelector('#cancel-scan',{state:'hidden'})
  assert.match(await text('#scan-message'),/取消/)
  await count(9)
  await scan('error')
  assert.match(await text('#scan-message'),/权限/)
  assert.doesNotMatch(await text('body'),/private-error/)
  await scan('diagnostics')
  assert.match(await text('#diagnostics'),/权限不足.*配置损坏/s)
  await count(9)
  await scan('empty')
  assert.match(await text('#inv-empty'),/未发现技能/)
  await scan('normal')
  await page.evaluate(()=>{mock.mode='broken'})
  await click('#settings')
  assert.match(await text('#scan-message'),/设置损坏/)
  assert.doesNotMatch(await text('body'),/private-settings-error/)
  await page.evaluate(()=>{mock.mode='normal'})
  await page.evaluate(()=>mock.project({project:'C:/work/demo-other'}))
  assert.deepEqual((await calls('Inventory')).at(-1),['Inventory','C:/work/demo-other'])
  await click('#settings')
  assert.equal(await page.isVisible('#theme'),false)
  await page.fill('#projects','C:/work/demo-app\n../bad')
  await click('#paths .primary')
  assert.match(await text('#settings-error'),/绝对路径/)
  assert.deepEqual(await calls('SaveSettings'),[])
  await page.fill('#projects',' C:/work/demo-app\n\nC:/work/demo-other ')
  await page.fill('#repositories','C:/work/demo-skills')
  await page.fill('#magpie','C:/demo/.config/magpie')
  await click('#paths .primary')
  await rows.first().waitFor()
  assert.deepEqual(await calls('SaveSettings'),[['SaveSettings',{...fixtures().prefs,Projects:'C:/work/demo-app\nC:/work/demo-other',Repositories:'C:/work/demo-skills',Magpie:'C:/demo/.config/magpie'}]])
  await click('#settings')
  assert.equal(await page.inputValue('#magpie'),'C:/demo/.config/magpie')
  await click('#cancel')
  await page.setViewportSize({width:850,height:580})
  for (const selector of ['body','#inventory','#facts','#installations']) {
    assert.ok(await page.locator(selector).evaluate(el=>el.scrollWidth<=el.clientWidth),selector)
  }
  await click('#usage-tab')
  await page.evaluate(()=>{mock.mode='fresh';mock.report.Historical=0})
  await click('#refresh')
  await page.waitForSelector('#blank')
  assert.equal(await text('#total'),'0')
  await click('#inventory-tab')
  await rows.first().waitFor()
  assert.equal(await text('#inv-historical'),'0')
  await action('预览 SKILL.md')
  assert.match(await text('#markdown'),/demo-use-team/)
  await click('#close-preview')
  assert.deepEqual(errors,[])
  await page.close()
}

async function verifyWorker(browser) {
  const fs = require('node:fs')
  const temp = fs.mkdtempSync(path.join(fs.realpathSync.native(require('node:os').tmpdir()),'demo-ui-'))
  const worker = path.resolve(process.env.SKILL_STATS_WORKER || path.join(__dirname,'../stats-worker.exe'))
  const env = {USERPROFILE:temp, HOME:temp, LOCALAPPDATA:temp, APPDATA:temp, TEMP:temp, TMP:temp,
    SKILL_STATS_WORKER:worker, SystemRoot:process.env.SystemRoot}
  const handlers = new Map()
  const page = await browser.newPage()
  const errors = []
  page.setDefaultTimeout(8000)
  page.on('pageerror',e=>errors.push(e.message))
  let close
  try {
    for (const agent of ['.codex','.claude']) {
      const dir = path.join(temp,agent,'skills','demo-use')
      fs.mkdirSync(dir,{recursive:true})
      fs.writeFileSync(path.join(dir,'SKILL.md'),'# demo-use '+agent+'\n[task](../demo-task/SKILL.md)')
    }
    const original = process.env
    try {
      process.env = env
      close = await require('../backend.cjs').start({terminal:true,handle:(k,f)=>handlers.set(k,f)})
    } finally { process.env = original }
    await page.exposeFunction('invokePlugin',(name,...args)=>handlers.get(name)(null,...args))
    await page.addInitScript(()=>{ window.desk={invoke:window.invokePlugin} })
    await page.route('**/*',route=>{
      const u = new URL(route.request().url())
      if (u.origin==='https://demo.invalid' && /^\/[\w-]+\.(?:html|css|m?js|png|svg)$/.test(u.pathname)) {
        return route.fulfill({path:path.join(__dirname,'../web',u.pathname.slice(1))})
      }
      errors.push('Unexpected request')
      return route.abort()
    })
    await page.goto('https://demo.invalid/index.html')
    await page.click('#inventory-tab')
    await page.locator('.installation-row').first().waitFor()
    assert.equal(await page.innerText('#inv-copies'),'2')
    assert.match(await page.innerText('#facts'),/目标缺失/)
    await page.getByRole('button',{name:'预览 SKILL.md'}).click()
    await page.locator('#rendered h1').waitFor()
    assert.match(await page.innerText('#rendered h1'),/demo-use/)
    await page.click('#reader-source')
    assert.match(await page.innerText('#markdown'),/demo-task/)
    await page.click('#close-preview')
    await page.getByRole('button',{name:'对比副本'}).click()
    await page.locator('#differences .Changed').waitFor()
    assert.match(await page.innerText('#differences'),/SKILL.md/)
    await page.waitForFunction(()=>document.querySelector('#right-doc').textContent.includes('demo-use'))
    assert.notEqual(await page.innerText('#left-doc'),await page.innerText('#right-doc'))
    assert.deepEqual(errors,[])
    console.log('Inventory UI: plugin worker passed')
  } finally {
    close?.()
    await page.close()
    fs.rmSync(temp,{recursive:true,maxRetries:3})
  }
}

async function main() {
  const {isRoot} = await import('../web/inventory.mjs')
  for (const value of ['','.', 'C:', 'C:/','/','C:/work/..','demo-root','\\demo-root','//demo/share','~/demo','C:/work/*']) {
    assert.equal(isRoot(value),false,value)
  }
  for (const value of ['C:/demo/project','D:\\work\\demo skills','/work/demo']) assert.ok(isRoot(value),value)
  const browser = await chromium.launch({executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH})
  try {
    await verify(browser,true)
    await verify(browser,false)
    if (process.argv.includes('--worker')) await verifyWorker(browser)
    console.log('Inventory UI: Desk and desktop fixtures passed')
  } finally {
    await browser.close()
  }
}
main().catch(err=>{console.error(err);process.exitCode=1})
