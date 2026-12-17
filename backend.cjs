const {spawn}=require('node:child_process')
const {randomUUID}=require('node:crypto')
const {createInterface}=require('node:readline')
const path=require('node:path')

exports.start=async ({handle,terminal})=>{
  const worker=spawn(path.join(__dirname,'stats-worker.exe'),[],{windowsHide:true,stdio:['pipe','pipe','ignore']})
  const calls=new Map()
  let closing=false
  worker.on('exit',()=>{if(!closing)process.exit(1)})
  createInterface({input:worker.stdout}).on('line',line=>{
    const {ID,Value,Error:message}=JSON.parse(line)
    const job=calls.get(ID)
    calls.delete(ID)
    if(message) job.reject(new Error(message))
    else job.resolve(Value)
  })
  handle('CopyText',(native,text)=>{
    if(typeof text!=='string'||Buffer.byteLength(text,'utf8')>1024*1024)throw Error('复制内容无效或过大')
    return native('copy',text)
  })
  for(const method of require('./plugin.json').methods.filter(method=>method!=='CopyText')){
    handle(method,(_, ...args)=>new Promise((resolve,reject)=>{
      const id=randomUUID()
      calls.set(id,{resolve,reject})
      worker.stdin.write(JSON.stringify({id,method,args})+'\n')
    }))
  }
  if(terminal)return ()=>{closing=true;worker.stdin.end()}
}
