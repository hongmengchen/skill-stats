// Uses a local Playwright installation and synthetic data; no real user data is read.
const assert = require('node:assert/strict')
const path = require('node:path')
const {chromium} = require('playwright')

function host({desk}) {
  const mock = window.mock = {calls:[], mode:'normal', version:1}
  const skill = (Name, Path, Description, Rendered) => ({Name,Path,Description,Rendered,Content:'# '+Name,Metadata:'name: '+Name})
  function snapshot(repository) {
    return {Repository:repository, Revision:'a'.repeat(40), FetchedAt:'2026-12-19T12:00:00Z', SkippedLinks:0,
      Skills:mock.version === 1 ? [
        skill('alpha','skills/alpha/SKILL.md','查看任务','<h1>Alpha</h1><p>第一份内容</p><pre><code>echo demo</code></pre><img src="https://bad.invalid/x" alt="remote"><a href="https://bad.invalid">链接</a><script>window.unsafeRan=true</script>'),
        skill('beta','skills/beta/SKILL.md','维护笔记','<h1>Beta</h1><p>另一份内容</p>')
      ] : [skill('gamma','skills/gamma/SKILL.md','新版本','<h1>Gamma</h1>')]}
  }
  const invoke = async (method,...args) => {
    mock.calls.push([method,...args])
    switch (method) {
      case 'SessionsAvailable': return false
      case 'LoadSettings': return {Theme:'light',Codex:'',Claude:'',Antigravity:'',Projects:'',Repositories:'',Magpie:''}
      case 'Scan': return {Missing:[],Failed:0,Skipped:0,Sessions:0}
      case 'GetStats': return {Total:0,Days:0,Ranks:[]}
      case 'Inventory': return {Items:[],Skills:0,Copies:0,Entrances:0,Historical:0}
      case 'OwnedBinding': return localStorage.getItem('test-binding') || ''
      case 'BindOwnedRepository':
        if (mock.mode==='error') throw Error('仓库不存在或无法公开访问，请检查地址。')
        localStorage.setItem('test-binding',args[0])
        return snapshot(args[0])
      case 'RefreshOwnedRepository':
        if (mock.mode==='error') throw Error('无法连接 GitHub，请检查网络后重试。')
        return snapshot(localStorage.getItem('test-binding'))
      case 'CopyText': mock.copied=args[0]; return
      default: throw Error('Unexpected method '+method)
    }
  }
  if (desk) window.desk={invoke,on:()=>{}}
  else window.byName=(name,...args)=>invoke(name.split('.').at(-1),...args)
}

async function verify(browser,desk) {
  const context=await browser.newContext({viewport:{width:1150,height:780},timezoneId:'Asia/Shanghai'})
  const page=await context.newPage()
  const errors=[]
  page.on('pageerror',err=>errors.push(err.message))
  page.setDefaultTimeout(5000)
  await page.route('**/*',route=>{
    const url=new URL(route.request().url())
    if (url.origin==='https://demo.invalid') {
      if (url.pathname==='/wails/runtime.js' && !desk) return route.fulfill({contentType:'application/javascript',body:'export const Call={ByName:window.byName}'})
      if (/^\/[\w-]+\.(?:html|css|m?js|png|svg)$/.test(url.pathname)) return route.fulfill({path:path.join(__dirname,'../web',url.pathname.slice(1))})
    }
    errors.push('Unexpected network request: '+url.href)
    return route.abort()
  })
  await page.addInitScript(host,{desk})
  try {
    await page.goto('https://demo.invalid/index.html')
    await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已扫描'))
    assert.equal(await page.evaluate(()=>mock.calls.some(c=>c[0]==='OwnedBinding')),false)
    await page.click('#owned-tab')
    assert.equal(await page.getAttribute('#owned-tab','aria-pressed'),'true')
    assert.match(await page.innerText('#owned-empty'),/绑定公开仓库/)
    await page.fill('#owned-repository','alice/demo')
    await page.click('#owned-bind button')
    await page.waitForSelector('#owned-rendered h1')
    assert.equal(await page.innerText('#owned-count'),'2 个')
    assert.match(await page.innerText('#owned-source-info'),/alice\/demo · GitHub 默认分支 · a{12}/)
    assert.match(await page.innerText('#owned-rendered'),/Alpha.*第一份内容/s)
    assert.match(await page.innerText('#owned-rendered'),/〔图片：remote〕/)
    assert.equal(await page.locator('#owned-rendered a, #owned-rendered script, #owned-rendered img').count(),0)
    assert.equal(await page.evaluate(()=>window.unsafeRan),undefined)
    if (desk && process.env.SKILL_STATS_SCREENSHOT) await page.screenshot({path:process.env.SKILL_STATS_SCREENSHOT,animations:'disabled'})
    await page.click('#owned-rendered .md-code-copy')
    assert.equal(await page.evaluate(()=>mock.copied),'echo demo')
    await page.fill('#owned-search','笔记')
    assert.equal(await page.locator('.owned-row').count(),1)
    await page.locator('.owned-row').focus()
    await page.keyboard.press('Enter')
    assert.equal(await page.locator('.owned-row').evaluate(el=>el===document.activeElement),true)
    assert.match(await page.innerText('#owned-rendered'),/Beta/)
    await page.fill('#owned-search','')
    await page.evaluate(()=>{mock.mode='error'})
    await page.fill('#owned-repository','alice/missing')
    await page.click('#owned-bind button')
    assert.match(await page.innerText('#owned-message'),/无法公开访问.*原仓库快照/)
    assert.match(await page.innerText('#owned-source-info'),/alice\/demo/)
    assert.match(await page.innerText('#owned-rendered'),/Beta/)
    await page.click('#refresh')
    assert.match(await page.innerText('#owned-message'),/无法连接 GitHub.*上次读取的快照/)
    assert.match(await page.innerText('#owned-rendered'),/Beta/)
    await page.evaluate(()=>{mock.mode='normal';mock.version=2})
    await page.click('#refresh')
    await page.waitForFunction(()=>document.querySelector('#owned-name').textContent==='gamma')
    assert.match(await page.innerText('#owned-rendered'),/Gamma/)
    for (const width of [850,620]) {
      await page.setViewportSize({width,height:580})
      for (const selector of ['body','#owned','#owned-detail','#owned-list']) {
        assert.ok(await page.locator(selector).evaluate(el=>el.scrollWidth<=el.clientWidth),`${selector} at ${width}`)
      }
    }
    await page.reload()
    await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已扫描'))
    await page.click('#owned-tab')
    await page.waitForSelector('#owned-rendered h1')
    assert.equal(await page.inputValue('#owned-repository'),'alice/demo')
    assert.equal(await page.evaluate(()=>mock.calls.filter(c=>c[0]==='RefreshOwnedRepository').length),1)
    assert.deepEqual(errors,[])
  } finally { await context.close() }
}

// Optional live integration: isolated profile, real plugin worker and a public repo.
async function verifyWorker(browser) {
  const fs=require('node:fs'), os=require('node:os')
  const tempRoot=fs.realpathSync.native(os.tmpdir())
  const temp=fs.mkdtempSync(path.join(tempRoot,'skill-owned-ui-'))
  const worker=path.resolve(process.env.SKILL_STATS_WORKER || path.join(__dirname,'../stats-worker.exe'))
  const env={USERPROFILE:temp,HOME:temp,LOCALAPPDATA:temp,APPDATA:temp,TEMP:temp,TMP:temp,
    SKILL_STATS_WORKER:worker,SystemRoot:process.env.SystemRoot}
  const handlers=new Map(), errors=[]
  const page=await browser.newPage({viewport:{width:1150,height:780}})
  page.setDefaultTimeout(60000)
  page.on('pageerror',err=>errors.push(err.message))
  let stop
  try {
    const original=process.env
    try {
      process.env=env
      stop=await require('../backend.cjs').start({terminal:true,handle:(name,fn)=>handlers.set(name,fn)})
    } finally { process.env=original }
    await page.exposeFunction('invokePlugin',(name,...args)=>handlers.get(name)(null,...args))
    await page.addInitScript(()=>{window.desk={invoke:window.invokePlugin,on:()=>{}}})
    await page.route('**/*',route=>{
      const url=new URL(route.request().url())
      if (url.origin==='https://demo.invalid' && /^\/[\w-]+\.(?:html|css|m?js|png|svg)$/.test(url.pathname)) {
        return route.fulfill({path:path.join(__dirname,'../web',url.pathname.slice(1))})
      }
      errors.push('Unexpected network request: '+url.href)
      return route.abort()
    })
    await page.goto('https://demo.invalid/index.html')
    await page.waitForFunction(()=>!document.querySelector('#refresh').disabled)
    await page.click('#owned-tab')
    await page.fill('#owned-repository','hongmengchen/skills')
    await page.click('#owned-bind button')
    await page.locator('.owned-row').first().waitFor()
    assert.match(await page.innerText('#owned-source-info'),/hongmengchen\/skills · GitHub 默认分支 · [0-9a-f]{12}/)
    assert.ok(await page.locator('.owned-row').count()>0)
    assert.ok((await page.innerText('#owned-rendered')).length>0)
    const binding=JSON.parse(fs.readFileSync(path.join(temp,'.config','hmck','skill-stats','owned-repository.json'),'utf8'))
    assert.equal(binding.Repository,'hongmengchen/skills')
    assert.deepEqual(errors,[])
    console.log('Owned UI: actual plugin worker and public GitHub passed')
  } finally {
    stop?.()
    await page.close()
    const resolved=fs.realpathSync.native(temp)
    if (path.dirname(resolved)===tempRoot && path.basename(resolved).startsWith('skill-owned-ui-')) fs.rmSync(resolved,{recursive:true,maxRetries:3})
  }
}

async function main() {
  const browser=await chromium.launch({executablePath:process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,headless:true})
  try {
    await verify(browser,true)
    await verify(browser,false)
    console.log('Owned UI: Desk and desktop fixtures passed')
    if (process.argv.includes('--worker')) await verifyWorker(browser)
  }
  finally { await browser.close() }
}
main().catch(err=>{console.error(err);process.exitCode=1})
