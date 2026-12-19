const {spawn}=require('node:child_process')
const {randomUUID}=require('node:crypto')
const {createInterface}=require('node:readline')
const path=require('node:path')

exports.start=async ({handle,terminal})=>{
  const binary=process.env.SKILL_STATS_WORKER||path.join(__dirname,'stats-worker.exe')
  const worker=spawn(binary,[],{windowsHide:true,env:terminal?{...process.env,HMCK_DISABLE_STATS_INDEX:"1"}:process.env,stdio:['pipe','pipe','ignore']})
  const calls=new Map()
  let stopped=false
  function stop(){
    if(stopped)return
    stopped=true
    // A terminal owns its worker. On Ctrl+C the scan may still be
    // reading logs, before CancelInventory is available.
    if(terminal&&calls.size&&worker.pid&&worker.exitCode===null)worker.kill()
    for(const job of calls.values())job.reject(new Error('worker unavailable'))
    calls.clear()
    worker.stdin.end()
  }
  worker.on('error',stop)
  worker.stdin.on('error',stop)
  worker.stdout.on('error',stop)
  worker.on('close',stop)
  createInterface({input:worker.stdout}).on('error',stop).on('line',line=>{
    let reply
    try{reply=JSON.parse(line)}catch{return stop()}
    // Keep the v1 Node adapter usable with either worker generation.
    const {id=reply?.ID,value=reply?.Value,error=reply?.Error}=reply||{}
    const job=calls.get(id)
    if(!job)return
    calls.delete(id)
    if(error) job.reject(new Error(error))
    else job.resolve(value)
  })
  handle('CopyText',(native,text)=>{
    if(typeof text!=='string'||Buffer.byteLength(text,'utf8')>1024*1024)throw Error('复制内容无效或过大')
    return native('copy',text)
  })
  for(const method of require('./plugin.json').methods.filter(method=>method!=='CopyText')){
    handle(method,(_, ...args)=>new Promise((resolve,reject)=>{
      if(stopped)return reject(new Error('worker unavailable'))
      const id=randomUUID()
      const request=JSON.stringify({id,method,args})
      calls.set(id,{resolve,reject})
      worker.stdin.write(request+'\n')
    }))
  }
  if(terminal)return stop
}
