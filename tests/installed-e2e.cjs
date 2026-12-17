// Run only on an isolated GitHub-hosted Windows runner after both installers are installed.
const assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path')
const {spawn,execFileSync}=require('node:child_process')
const {setTimeout:delay}=require('node:timers/promises')
if(process.platform!=='win32'||process.env.GITHUB_ACTIONS!=='true'||process.env.RUNNER_ENVIRONMENT!=='github-hosted')throw Error('Isolated hosted Windows runner required')
const home=path.join(process.env.RUNNER_TEMP,'cross-app-home'),root=path.join(home,'.gemini','antigravity','brain')
const stats=path.join(process.env.LOCALAPPDATA,'Programs','Skill Stats','skill-stats.exe')
const sessions=path.join(process.env.LOCALAPPDATA,'Programs','harness-sessions','Harness Sessions.exe')
const records=[['11111111-1111-4111-8111-111111111111','alpha','First synthetic transcript'],['22222222-2222-4222-8222-222222222222','beta','Second synthetic transcript']]
for(const [id,skill,marker] of records){
 const folder=path.join(root,id,'.system_generated','logs');fs.mkdirSync(folder,{recursive:true})
 const at=new Date().toISOString()
 const rows=[{type:'USER_INPUT',step_index:1,created_at:at,content:`<USER_REQUEST>${skill} synthetic session</USER_REQUEST>`},
  {type:'PLANNER_RESPONSE',status:'DONE',created_at:at,tool_calls:[{name:'read_file',args:{Path:`/test/skills/${skill}/SKILL.md`}}]},
  {type:'PLANNER_RESPONSE',status:'DONE',created_at:at,content:marker}]
 fs.writeFileSync(path.join(folder,'transcript_full.jsonl'),rows.map(x=>JSON.stringify(x)).join('\n')+'\n')
}
function powershell(code,extra={}){return execFileSync('powershell.exe',['-NoProfile','-NonInteractive','-Command',code],{encoding:'utf8',timeout:15000,windowsHide:true,env:{...process.env,...extra}}).trim()}
function sessionPid(){return powershell("$p=Get-Process -Name 'Harness Sessions' -ErrorAction SilentlyContinue | Where-Object {$_.MainWindowHandle -ne 0} | Select-Object -First 1; if($p){$p.Id}; exit 0")}
function windowContains(marker){
 const script=`Add-Type -AssemblyName UIAutomationClient; $p=Get-Process -Name 'Harness Sessions' -ErrorAction SilentlyContinue | Where-Object {$_.MainWindowHandle -ne 0} | Select-Object -First 1; if(!$p){exit 0}; $root=[System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle); $all=$root.FindAll([System.Windows.Automation.TreeScope]::Descendants,[System.Windows.Automation.Condition]::TrueCondition); foreach($e in $all){if($e.Current.Name -like '*${marker}*'){Write-Output 'found';break}}; exit 0`
 return powershell(script)==='found'
}
async function waitFor(fn,label,diagnose){for(let i=0;i<45;i++){try{if(await fn())return}catch{} await delay(1000)}if(diagnose)console.error('Diagnostic:',diagnose());throw Error('Timed out: '+label)}
function describeWindow(pid){try{return powershell(`Add-Type -AssemblyName UIAutomationClient; $p=Get-Process -Id ([int]$env:TEST_PID) -ErrorAction SilentlyContinue; if(!$p){'process absent';exit}; 'handle='+$p.MainWindowHandle; if($p.MainWindowHandle -eq [IntPtr]::Zero){exit}; $root=[System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle); if(!$root){'no automation root';exit}; $items=$root.FindAll([System.Windows.Automation.TreeScope]::Descendants,[System.Windows.Automation.Condition]::TrueCondition); 'elements='+$items.Count; foreach($e in $items){if($e.Current.Name){$e.Current.ControlType.ProgrammaticName+': '+$e.Current.Name}}`,{TEST_PID:String(pid)}).slice(0,6000)}catch(e){return String(e)}}
function clickButton(pid, text, exclude=''){
 const script=`Add-Type -AssemblyName UIAutomationClient; Add-Type -AssemblyName UIAutomationTypes; $p=Get-Process -Id ([int]$env:TEST_PID) -ErrorAction SilentlyContinue; if(!$p -or $p.MainWindowHandle -eq [IntPtr]::Zero){exit 0}; $root=[System.Windows.Automation.AutomationElement]::FromHandle($p.MainWindowHandle); if(!$root){exit 0}; $condition=New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::ControlTypeProperty,[System.Windows.Automation.ControlType]::Button); $items=$root.FindAll([System.Windows.Automation.TreeScope]::Descendants,$condition); foreach($e in $items){$name=$e.Current.Name; if($name -like ('*'+$env:TEST_TEXT+'*') -and (!$env:TEST_EXCLUDE -or $name -notlike ('*'+$env:TEST_EXCLUDE+'*'))){try {$pattern=$e.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern); $pattern.Invoke(); Write-Output 'clicked'; break} catch {try {$pattern=$e.GetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern); $pattern.Toggle(); Write-Output 'clicked'; break} catch {}}}}; exit 0`
 return powershell(script,{TEST_PID:String(pid),TEST_TEXT:text,TEST_EXCLUDE:exclude})==='clicked'
}
async function main(){
 assert(fs.existsSync(stats)&&fs.existsSync(sessions),'both installers must be installed')
 assert.equal(sessionPid(),'','test requires no existing session process')
 // The runner is already disposable; keep its real Windows profile so Electron
 // can resolve known folders, and redirect only the synthetic Agent data.
 const env={...process.env,HOME:home,GEMINI_CLI_HOME:home}
 const child=spawn(stats,[],{env,stdio:'ignore'})
 try {
  await waitFor(()=>clickButton(child.pid,'alpha','synthetic'),'Skill Stats alpha ranking',()=>describeWindow(child.pid))
  await waitFor(()=>clickButton(child.pid,'alpha synthetic session'),'Skill Stats alpha session')
  console.log('Requested cold-start session')
  await waitFor(()=>sessionPid(),'cold-start session window')
  const pid=sessionPid()
  await waitFor(()=>windowContains(records[0][2]),'cold-start session content',()=>describeWindow(sessionPid()))
  console.log('Cold-start session content verified')
  await waitFor(()=>clickButton(child.pid,'beta','synthetic'),'Skill Stats beta ranking')
  await waitFor(()=>clickButton(child.pid,'beta synthetic session'),'Skill Stats beta session')
  console.log('Requested running-instance session')
  try {
   await waitFor(()=>windowContains(records[1][2]),'running-instance session content',()=>`Skill Stats: ${describeWindow(child.pid)}\nSessions: ${describeWindow(sessionPid())}`)
  } catch(error) {
   spawn(sessions,['--open-session','antigravity',records[1][0]],{env,stdio:'ignore'}).unref()
   try { await waitFor(()=>windowContains(records[1][2]),'direct running-instance diagnostic'); console.log('Direct second-instance request succeeded') }
   catch { console.log('Direct second-instance request also failed') }
   const trace=path.join(process.env.RUNNER_TEMP,'session-e2e-trace.log')
   if(fs.existsSync(trace))console.log('Session diagnostic trace:',fs.readFileSync(trace,'utf8'))
   throw error
  }
  assert.equal(sessionPid(),pid,'existing session instance should be reused')
  console.log('PASS installed applications: cold start, running-instance reuse and both session contents')
 } finally {
  if(child.pid)try{execFileSync('taskkill',['/PID',String(child.pid),'/T','/F'],{stdio:'ignore',windowsHide:true})}catch{}
  try{powershell("Get-Process -Name 'Harness Sessions' -ErrorAction SilentlyContinue | Stop-Process -Force")}catch{}
 }
}
main().catch(e=>{console.error(e);process.exitCode=1})
